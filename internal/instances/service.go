package instances

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const latestVersion = "latest"

var ErrRuntimeNotReady = errors.New("instance runtime not ready")

type PortAllocator interface {
	// Next returns a free port and reserves it, so that no other caller gets
	// it before it is saved.
	Next(context.Context) (int, error)
	// Release ends the reservation. Call it once the port is saved, or is not
	// going to be used.
	Release(port int)
}

type Lifecycle interface {
	// Hold stops the instance and keeps it from starting until release is
	// called.
	Hold(context.Context, int64) (release func(), err error)
	// Status is reserved for runtime reconciliation paths that need to observe
	// process state without mutating it.
	Status(context.Context, int64) (Status, error)
}

type InstanceFilesystem interface {
	Ensure(context.Context, int64) (string, error)
	StageDelete(context.Context, int64) (Trash, error)
	Restore(context.Context, Trash) error
	Purge(context.Context, Trash) error
}

type DeviceCacheCleaner interface {
	ClearCache(int64)
}

type MonitorCacheCleaner interface {
	Clear(int64)
}

type LogsCleaner interface {
	Clear(int64)
}

type ServiceOption func(*Service)

func WithDeviceCacheCleaner(cleaner DeviceCacheCleaner) ServiceOption {
	return func(s *Service) {
		s.deviceCache = cleaner
	}
}

func WithMonitorCacheCleaner(cleaner MonitorCacheCleaner) ServiceOption {
	return func(s *Service) {
		s.monitorCache = cleaner
	}
}

func WithLogsCleaner(cleaner LogsCleaner) ServiceOption {
	return func(s *Service) {
		s.logsCleaner = cleaner
	}
}

type noopDeviceCacheCleaner struct{}

func (noopDeviceCacheCleaner) ClearCache(int64) {}

type Status struct {
	State string
}

type Service struct {
	repo         Repository
	fs           InstanceFilesystem
	ports        PortAllocator
	lifecycle    Lifecycle
	deviceCache  DeviceCacheCleaner
	monitorCache MonitorCacheCleaner
	logsCleaner  LogsCleaner
	generateKey  func() (string, error)
	generateName func() string
	locksMu      sync.Mutex
	locks        map[int64]*instanceLock
}

type instanceLock struct {
	mu   sync.Mutex
	refs int
}

type CreateRequest struct {
	Name        string
	Config      *string
	GOWAVersion string
}

type UpdateRequest struct {
	Name        *string
	Config      *string
	GOWAVersion *string
}

func NewService(repo Repository, fs InstanceFilesystem, ports PortAllocator, lifecycle Lifecycle, opts ...ServiceOption) *Service {
	service := &Service{
		repo:         repo,
		fs:           fs,
		ports:        ports,
		lifecycle:    lifecycle,
		deviceCache:  noopDeviceCacheCleaner{},
		generateKey:  GenerateKey,
		generateName: func() string { return RandomName(nil) },
		locks:        map[int64]*instanceLock{},
	}
	for _, opt := range opts {
		opt(service)
	}
	return service
}

func (s *Service) List(ctx context.Context) ([]Instance, error) {
	return s.repo.List(ctx)
}

func (s *Service) Get(ctx context.Context, id int64) (Instance, error) {
	return s.repo.FindByID(ctx, id)
}

func (s *Service) Create(ctx context.Context, request CreateRequest) (Instance, error) {
	// A blank config means the defaults here. In an update it would wipe the
	// saved config, so there it is invalid.
	if request.Config != nil && strings.TrimSpace(*request.Config) != "" {
		if err := ValidateConfig(*request.Config); err != nil {
			return Instance{}, err
		}
	}
	key, err := s.generateKey()
	if err != nil {
		return Instance{}, err
	}
	name := request.Name
	if name == "" {
		name = s.generateName()
	}
	port, err := s.ports.Next(ctx)
	if err != nil {
		return Instance{}, err
	}
	defer s.ports.Release(port)
	version := request.GOWAVersion
	if version == "" {
		version = latestVersion
	}
	instance, err := s.repo.Create(ctx, CreateInput{
		Key:         key,
		Name:        name,
		Port:        &port,
		Config:      BuildCreateConfig(request.Config, key),
		GOWAVersion: version,
	})
	if err != nil {
		return Instance{}, err
	}
	if _, err := s.fs.Ensure(ctx, instance.ID); err != nil {
		if deleteErr := s.repo.Delete(context.Background(), instance.ID); deleteErr != nil {
			return Instance{}, errors.Join(err, deleteErr)
		}
		return Instance{}, err
	}
	return instance, nil
}

func (s *Service) Update(ctx context.Context, id int64, request UpdateRequest) (Instance, error) {
	if request.Config != nil {
		if err := ValidateConfig(*request.Config); err != nil {
			return Instance{}, err
		}
	}
	unlock := s.lockInstance(id)
	defer unlock()

	existing, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return Instance{}, err
	}
	name := existing.Name
	if request.Name != nil && *request.Name != "" {
		name = *request.Name
	}
	version := existing.GOWAVersion
	if version == "" {
		version = latestVersion
	}
	if request.GOWAVersion != nil && *request.GOWAVersion != "" {
		version = *request.GOWAVersion
	}
	return s.repo.Update(ctx, UpdateInput{
		ID:          id,
		Name:        name,
		Config:      NormalizeUpdateConfig(existing.Config, request.Config, existing.Key),
		GOWAVersion: version,
	})
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	// Finish even when the caller goes away: stopping halfway would leave the
	// session files in the trash folder.
	ctx = context.WithoutCancel(ctx)
	unlock := s.lockInstance(id)
	defer unlock()

	instance, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	release, err := s.hold(ctx, instance)
	if err != nil {
		return err
	}
	defer release()
	trash, err := s.fs.StageDelete(ctx, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		if errors.Is(err, ErrNotFound) || trash == (Trash{}) {
			return err
		}
		return errors.Join(err, s.fs.Restore(context.Background(), trash))
	}
	s.clearDeviceCache(id)
	s.clearMonitorCache(id)
	s.clearLogs(id)
	if trash == (Trash{}) {
		return nil
	}
	return s.fs.Purge(ctx, trash)
}

func (s *Service) ResetData(ctx context.Context, id int64) error {
	// Finish even when the caller goes away: stopping halfway would leave the
	// session files in the trash folder.
	ctx = context.WithoutCancel(ctx)
	unlock := s.lockInstance(id)
	defer unlock()

	instance, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	release, err := s.hold(ctx, instance)
	if err != nil {
		return err
	}
	defer release()
	trash, err := s.fs.StageDelete(ctx, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if _, err := s.fs.Ensure(ctx, id); err != nil {
		if trash == (Trash{}) {
			return err
		}
		return errors.Join(err, s.fs.Restore(context.Background(), trash))
	}
	if _, err := s.repo.UpdateStatus(ctx, id, "stopped", nil); err != nil {
		if trash == (Trash{}) {
			return err
		}
		cleanupErr := s.removeReplacementAndRestore(ctx, id, trash)
		return errors.Join(err, cleanupErr)
	}
	s.clearDeviceCache(id)
	s.clearMonitorCache(id)
	s.clearLogs(id)
	if trash == (Trash{}) {
		return nil
	}
	if err := s.fs.Purge(ctx, trash); err != nil {
		return err
	}
	return nil
}

func (s *Service) lockInstance(id int64) func() {
	s.locksMu.Lock()
	lock := s.locks[id]
	if lock == nil {
		lock = &instanceLock{}
		s.locks[id] = lock
	}
	lock.refs++
	s.locksMu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		s.locksMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(s.locks, id)
		}
		s.locksMu.Unlock()
	}
}

func (s *Service) removeReplacementAndRestore(ctx context.Context, id int64, trash Trash) error {
	replacementTrash, err := s.fs.StageDelete(ctx, id)
	if err != nil {
		return errors.Join(fmt.Errorf("remove replacement failed: %w", err), s.fs.Restore(context.Background(), trash))
	}
	if err := s.fs.Purge(ctx, replacementTrash); err != nil {
		return errors.Join(fmt.Errorf("purge replacement failed: %w", err), s.fs.Restore(context.Background(), trash))
	}
	return s.fs.Restore(context.Background(), trash)
}

// hold stops the instance and keeps it stopped until release is called.
func (s *Service) hold(ctx context.Context, instance Instance) (release func(), err error) {
	if s.lifecycle == nil {
		switch instance.Status {
		case "running", "starting", "stopping":
			return nil, ErrRuntimeNotReady
		}
		return func() {}, nil
	}
	release, err = s.lifecycle.Hold(ctx, instance.ID)
	if err != nil {
		return nil, err
	}
	s.clearDeviceCache(instance.ID)
	s.clearMonitorCache(instance.ID)
	return release, nil
}

func (s *Service) clearDeviceCache(id int64) {
	if s.deviceCache == nil {
		return
	}
	s.deviceCache.ClearCache(id)
}

func (s *Service) clearMonitorCache(id int64) {
	if s.monitorCache == nil {
		return
	}
	s.monitorCache.Clear(id)
}

func (s *Service) clearLogs(id int64) {
	if s.logsCleaner == nil {
		return
	}
	s.logsCleaner.Clear(id)
}
