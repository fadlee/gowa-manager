package notify

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/fadlee/gowa-manager/internal/instances"
)

const (
	defaultInterval    = time.Minute
	defaultTelegramURL = "https://api.telegram.org"

	// checkTimeout bounds one round of checks.
	checkTimeout = 45 * time.Second
)

// Repository reads instances. instances.Repository satisfies it.
type Repository interface {
	List(ctx context.Context) ([]instances.Instance, error)
	FindByID(ctx context.Context, id int64) (instances.Instance, error)
}

// DeviceClient reads the WhatsApp devices of a running instance.
type DeviceClient interface {
	Fetch(ctx context.Context, instance instances.Instance) (instances.DevicesResponse, error)
}

// Options configures a Service. DB, Instances, Devices and RunningPID are
// required.
type Options struct {
	DB        *sql.DB
	Instances Repository
	Devices   DeviceClient
	// RunningPID returns the process ID of an instance that is running.
	RunningPID func(ctx context.Context, id int64) (pid int, ok bool)
	Logger     *slog.Logger

	// For tests.
	Now         func() time.Time
	Interval    time.Duration
	TelegramURL string
	RetryDelays []time.Duration
}

// Service watches the instances and sends notifications.
type Service struct {
	db          *sql.DB
	repo        Repository
	devices     DeviceClient
	runningPID  func(context.Context, int64) (int, bool)
	logger      *slog.Logger
	now         func() time.Time
	interval    time.Duration
	telegramURL string
	retryDelays []time.Duration
	client      *http.Client
	queues      map[string]chan Message

	saveMu sync.Mutex // serializes Update

	mu       sync.Mutex
	settings Settings
	last     map[string]Delivery

	watchMu   sync.Mutex
	incidents map[int64]*incident
	known     map[string][]*device // by instance key

	runMu  sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New loads the saved settings. Nothing is sent before Start; messages that
// come up earlier wait for it.
func New(ctx context.Context, opts Options) (*Service, error) {
	s := &Service{
		db: opts.DB, repo: opts.Instances, devices: opts.Devices, runningPID: opts.RunningPID,
		logger: opts.Logger, now: opts.Now, interval: opts.Interval, telegramURL: opts.TelegramURL, retryDelays: opts.RetryDelays,
		// Following a redirect would turn the POST into a GET and look like
		// a success.
		client:    &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		queues:    make(map[string]chan Message, len(channels)),
		settings:  DefaultSettings(),
		last:      make(map[string]Delivery),
		incidents: make(map[int64]*incident),
		known:     make(map[string][]*device),
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.interval <= 0 {
		s.interval = defaultInterval
	}
	if s.telegramURL == "" {
		s.telegramURL = defaultTelegramURL
	}
	if s.retryDelays == nil {
		s.retryDelays = defaultRetryDelays
	}
	for _, channel := range channels {
		s.queues[channel] = make(chan Message, queueSize)
	}

	settings := DefaultSettings()
	found, err := loadJSON(ctx, s.db, settingsKey, &settings)
	if err != nil {
		return nil, err
	}
	if found && settings.Validate() == nil {
		s.settings = settings
	}
	known := make(map[string][]*device)
	if found, err = loadJSON(ctx, s.db, devicesKey, &known); err != nil {
		return nil, err
	}
	if found {
		s.known = known
	}
	return s, nil
}

// Start begins watching and sending until Stop.
func (s *Service) Start(ctx context.Context) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, s.cancel = context.WithCancel(ctx)
	for _, channel := range channels {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.deliver(ctx, channel)
		}()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			s.check(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Stop ends watching and sending. Messages not sent yet are dropped.
func (s *Service) Stop() {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.cancel == nil {
		return
	}
	s.cancel()
	s.wg.Wait()
	s.cancel = nil
}

func (s *Service) check(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	items, err := s.repo.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("notifications: failed to list instances", "error", err)
		}
		return
	}
	s.checkRecovery(ctx, items)
	s.checkDevices(ctx, items)
}
