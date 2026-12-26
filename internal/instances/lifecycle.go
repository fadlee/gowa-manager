package instances

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/fadlee/gowa-manager/internal/instancelogs"
	"github.com/fadlee/gowa-manager/internal/monitoring"
	"github.com/fadlee/gowa-manager/internal/supervisor"
)

type PortChecker interface {
	IsPortAvailable(port int) bool
}

type VersionResolver interface {
	ResolveVersionPath(context.Context, string) (string, error)
}

type ProcessSupervisor interface {
	Start(context.Context, supervisor.StartConfig) (supervisor.ProcessSnapshot, error)
	Stop(context.Context, int64) (supervisor.ProcessSnapshot, error)
	Kill(context.Context, int64) (supervisor.ProcessSnapshot, error)
	Status(int64) (supervisor.ProcessSnapshot, bool)
}

type ProcessMonitor interface {
	Resources(context.Context, int64, int, string) (monitoring.Resources, bool)
	Clear(int64)
}

type InstanceDirResolver interface {
	InstanceDir(int64) (string, error)
}

type LifecycleOptions struct {
	Repository      Repository
	Filesystem      InstanceFilesystem
	PortAllocator   PortAllocator
	PortChecker     PortChecker
	VersionResolver VersionResolver
	Supervisor      ProcessSupervisor
	DeviceCache     DeviceCacheCleaner
	Monitor         ProcessMonitor
	Logs            *instancelogs.Store
	// OnCrash is told about each crash, and whether an automatic restart
	// follows. It must not block. Optional.
	OnCrash        func(id int64, restarting bool)
	Logger         *slog.Logger
	MonitorTimeout time.Duration
	Now            func() time.Time
	Sleep          func(context.Context, time.Duration) error
}

type LifecycleStatus struct {
	ID           int64                 `json:"id"`
	Name         string                `json:"name"`
	Status       string                `json:"status"`
	Port         *int                  `json:"port"`
	PID          *int                  `json:"pid"`
	Uptime       int64                 `json:"uptime,omitempty"`
	ErrorMessage *string               `json:"error_message,omitempty"`
	Resources    *monitoring.Resources `json:"resources,omitempty"`
	// RunningVersion is the GOWA version the process was started with. It
	// differs from the instance's gowa_version when that is "latest".
	RunningVersion string `json:"running_version,omitempty"`
}

type LifecycleService struct {
	repo           Repository
	fs             InstanceFilesystem
	ports          PortAllocator
	checker        PortChecker
	versions       VersionResolver
	supervisor     ProcessSupervisor
	cache          DeviceCacheCleaner
	monitor        ProcessMonitor
	logs           *instancelogs.Store
	onCrash        func(id int64, restarting bool)
	logger         *slog.Logger
	monitorTimeout time.Duration
	now            func() time.Time
	sleep          func(context.Context, time.Duration) error

	mu      sync.Mutex
	startMu map[int64]*startLock

	logsMu     sync.Mutex
	logWriters map[int64]logWriterPair

	versionsMu      sync.Mutex
	runningVersions map[int64]string

	gate    *shutdownGate
	crashes *crashTracker
}

type logWriterPair struct {
	stdout *instancelogs.LineWriter
	stderr *instancelogs.LineWriter
}

type startLock struct {
	mu   sync.Mutex
	refs int
}

func NewLifecycleService(opts LifecycleOptions) *LifecycleService {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = func(ctx context.Context, d time.Duration) error {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-timer.C:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	monitorTimeout := opts.MonitorTimeout
	if monitorTimeout <= 0 {
		monitorTimeout = 200 * time.Millisecond
	}
	return &LifecycleService{repo: opts.Repository, fs: opts.Filesystem, ports: opts.PortAllocator, checker: opts.PortChecker, versions: opts.VersionResolver, supervisor: opts.Supervisor, cache: opts.DeviceCache, monitor: opts.Monitor, logs: opts.Logs, onCrash: opts.OnCrash, logger: opts.Logger, monitorTimeout: monitorTimeout, now: now, sleep: sleep, startMu: make(map[int64]*startLock), logWriters: make(map[int64]logWriterPair), runningVersions: make(map[int64]string), gate: newShutdownGate(), crashes: newCrashTracker()}
}

// Start, Stop, Kill and Restart run to completion even when the caller goes
// away: a closed browser tab must not leave an instance half stopped, or its
// saved status out of step with the process.

func (s *LifecycleService) Start(ctx context.Context, id int64) (LifecycleStatus, error) {
	return s.start(context.WithoutCancel(ctx), id, false)
}

func (s *LifecycleService) start(ctx context.Context, id int64, automatic bool) (LifecycleStatus, error) {
	if !s.gate.enter() {
		return LifecycleStatus{}, ErrShuttingDown
	}
	defer s.gate.leave()
	return s.startLocked(ctx, id, automatic)
}

func (s *LifecycleService) startLocked(ctx context.Context, id int64, automatic bool) (LifecycleStatus, error) {
	startMu := s.acquireStartLock(id)
	startMu.mu.Lock()
	defer s.releaseStartLock(id, startMu)

	// A stop cancels the restart before it waits for the start lock, so
	// this cannot bring back an instance the user stopped.
	if automatic && !s.crashes.pending(id) {
		return LifecycleStatus{}, errRestartCancelled
	}
	instance, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return LifecycleStatus{}, err
	}
	if snapshot, ok := s.supervisor.Status(id); ok && (snapshot.State == supervisor.StateStarting || snapshot.State == supervisor.StateRunning) {
		return s.statusFrom(ctx, instance, snapshot, true), nil
	}
	path, err := s.versions.ResolveVersionPath(ctx, instance.GOWAVersion)
	if err != nil {
		return LifecycleStatus{}, s.persistFailed(ctx, id, err)
	}
	port, err := s.ensurePort(ctx, instance)
	if err != nil {
		return LifecycleStatus{}, s.persistFailed(ctx, id, err)
	}
	instance.Port = &port
	dir, err := s.fs.Ensure(ctx, id)
	if err != nil {
		return LifecycleStatus{}, s.persistFailed(ctx, id, err)
	}
	config := ParseConfig(instance.Config)
	startConfig := supervisor.StartConfig{InstanceID: id, Path: path, Args: ProcessArgs(config, port), Env: ParseEnvironmentVars(config, port, map[string]string{"GOWA_DATA_DIR": dir}), Dir: dir, StartedAt: s.now(), Ready: s.waitUntilListening(port)}
	if s.logs != nil {
		stdout := instancelogs.NewLineWriter(s.logs, id, instancelogs.StreamStdout, s.now)
		stderr := instancelogs.NewLineWriter(s.logs, id, instancelogs.StreamStderr, s.now)
		s.setLogWriters(id, stdout, stderr)
		startConfig.Stdout = stdout
		startConfig.Stderr = stderr
	}
	launched, ok := s.gate.beginLaunch()
	if !ok {
		s.flushLogWriters(id)
		return LifecycleStatus{}, ErrShuttingDown
	}
	defer launched()
	ready := startConfig.Ready
	startConfig.Ready = func(ctx context.Context, snapshot supervisor.ProcessSnapshot) error {
		launched() // the process is registered now
		return ready(ctx, snapshot)
	}
	// Recorded before the launch: the version is in use from then on.
	s.setRunningVersion(id, versionFromBinaryPath(path))
	snapshot, err := s.supervisor.Start(ctx, startConfig)
	launched()
	if err != nil {
		s.flushLogWriters(id)
		if errors.Is(err, supervisor.ErrProcessExited) {
			return LifecycleStatus{}, s.exitedWhileStarting(ctx, id)
		}
		return LifecycleStatus{}, s.persistFailed(ctx, id, err)
	}
	s.crashes.started(id, snapshot, automatic)
	if current, ok := s.supervisor.Status(id); !ok || current.PID != snapshot.PID || current.State != supervisor.StateRunning {
		// Stopped or crashed again already; that outcome is saved.
		return s.Status(ctx, id)
	}
	if _, err := s.repo.UpdateStatus(ctx, id, "running", nil); err != nil {
		return LifecycleStatus{}, err
	}
	instance.Status = "running"
	instance.ErrorMessage = nil
	return s.statusFrom(ctx, instance, snapshot, true), nil
}

func (s *LifecycleService) Stop(ctx context.Context, id int64) (LifecycleStatus, error) {
	return s.stop(context.WithoutCancel(ctx), id, false)
}

func (s *LifecycleService) Kill(ctx context.Context, id int64) (LifecycleStatus, error) {
	return s.stop(context.WithoutCancel(ctx), id, true)
}

func (s *LifecycleService) stop(ctx context.Context, id int64, force bool) (LifecycleStatus, error) {
	if !s.gate.enter() {
		return LifecycleStatus{}, ErrShuttingDown
	}
	defer s.gate.leave()
	return s.stopWith(ctx, id, force)
}

func (s *LifecycleService) Restart(ctx context.Context, id int64) (LifecycleStatus, error) {
	ctx = context.WithoutCancel(ctx)
	if !s.gate.enter() {
		return LifecycleStatus{}, ErrShuttingDown
	}
	defer s.gate.leave()
	if _, err := s.stopWith(ctx, id, false); err != nil {
		return LifecycleStatus{}, err
	}
	if err := s.sleep(ctx, time.Second); err != nil {
		return LifecycleStatus{}, err
	}
	if s.gate.closing() {
		// The next manager start finishes the restart.
		if _, err := s.repo.UpdateStatus(ctx, id, string(supervisor.StateRunning), nil); err != nil {
			return LifecycleStatus{}, err
		}
		return LifecycleStatus{}, ErrShuttingDown
	}
	return s.startLocked(ctx, id, false)
}

func (s *LifecycleService) Status(ctx context.Context, id int64) (LifecycleStatus, error) {
	instance, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return LifecycleStatus{}, err
	}
	if snapshot, ok := s.supervisor.Status(id); ok && (snapshot.State == supervisor.StateStarting || snapshot.State == supervisor.StateRunning || snapshot.State == supervisor.StateStopping) {
		return s.statusFrom(ctx, instance, snapshot, true), nil
	}
	return s.statusFrom(ctx, instance, supervisor.ProcessSnapshot{}, false), nil
}

func (s *LifecycleService) PersistSupervisorStatus(ctx context.Context, snapshot supervisor.ProcessSnapshot) error {
	if s.gate.isDrained() {
		return nil // Shutdown is stopping the process; see there.
	}
	status := string(snapshot.State)
	var message *string
	if snapshot.State == supervisor.StateFailed {
		safeMessage := safeSupervisorExitMessage(snapshot.ExitError)
		message = &safeMessage
	}
	_, err := s.repo.UpdateStatus(ctx, snapshot.InstanceID, status, message)
	if err == nil && (snapshot.State == supervisor.StateStopped || snapshot.State == supervisor.StateFailed) {
		s.clearRuntimeCaches(snapshot.InstanceID)
	}
	return err
}

// PersistSupervisorExit records an exit the manager did not ask for. The
// instance's last error output is attached to the exit reason so the cause
// shows up in the UI and in the manager log instead of only in the
// instance's own log.
func (s *LifecycleService) PersistSupervisorExit(snapshot supervisor.ProcessSnapshot) {
	s.flushLogWriters(snapshot.InstanceID)
	if s.gate.closing() {
		return
	}
	pid, crashed := snapshot.PID, snapshot.ExitError != ""
	reason := snapshot.ExitError
	if snapshot.ExitError != "" {
		snapshot.State = supervisor.StateFailed
		if output := s.lastErrorOutput(snapshot.InstanceID); output != "" {
			snapshot.ExitError += ": " + output
		}
		reason = safeSupervisorExitMessage(snapshot.ExitError)
	} else {
		snapshot.State = supervisor.StateStopped
		reason = "exit status 0"
	}
	if s.logger != nil {
		s.logger.Warn("instance exited unexpectedly", "instance", snapshot.InstanceID, "pid", snapshot.PID, "reason", reason)
	}
	_ = s.PersistSupervisorStatus(context.Background(), snapshot)
	if !crashed {
		return
	}
	id := snapshot.InstanceID
	if delay, attempt, ok := s.crashes.crashed(id, pid, s.now(), func() { s.restartAfterCrash(id) }); ok || attempt > 0 {
		s.announceRestartPlan(id, delay, attempt, ok)
	}
}

var logMessagePattern = regexp.MustCompile(`\bmsg=("(?:[^"\\]|\\.)*"|\S+)`)

// lastErrorOutput returns the most relevant recent output line of an
// instance: the last fatal/panic/error line, else the last line. For
// logfmt lines (GOWA uses logrus) only the msg value is kept.
func (s *LifecycleService) lastErrorOutput(id int64) string {
	if s.logs == nil {
		return ""
	}
	entries := s.logs.Tail(id, 50)
	line := ""
	for i := len(entries) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(entries[i].Line)
		if !strings.ContainsFunc(candidate, isLetterOrDigit) {
			continue // empty, or a border of GOWA's startup banner
		}
		if line == "" {
			line = candidate
		}
		lower := strings.ToLower(candidate)
		if strings.Contains(lower, "fatal") || strings.Contains(lower, "panic") || strings.Contains(lower, "error") {
			line = candidate
			break
		}
	}
	if match := logMessagePattern.FindStringSubmatch(line); match != nil {
		if unquoted, err := strconv.Unquote(match[1]); err == nil {
			return unquoted
		}
		return match[1]
	}
	return line
}

func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func safeSupervisorExitMessage(message string) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return "process exited unexpectedly"
	}
	message = redactSecretValues(message)
	if len(message) > 500 {
		message = message[:500]
	}
	return message
}

var secretNamePattern = regexp.MustCompile(`(?i)(token|secret|password|key|basic-auth)`)

func redactSecretValues(message string) string {
	fields := strings.Fields(message)
	redactNext := false
	for i, field := range fields {
		trimmed := strings.Trim(field, `"'`)
		lower := strings.ToLower(trimmed)
		if redactNext {
			fields[i] = "[redacted]"
			redactNext = false
			continue
		}
		if secretNamePattern.MatchString(lower) {
			if !strings.ContainsAny(trimmed, "=:") && strings.ContainsAny(trimmed[len(trimmed)-1:], ",.;)") {
				// A secret's name in prose ("username or password, and"),
				// not a name/value pair.
				continue
			}
			fields[i] = redactSecretField(field)
			if !strings.ContainsAny(trimmed, "=:") || strings.HasSuffix(trimmed, "=") || strings.HasSuffix(trimmed, ":") {
				redactNext = true
			}
		}
	}
	return strings.Join(fields, " ")
}

func redactSecretField(field string) string {
	for _, sep := range []string{"=", ":"} {
		if idx := strings.Index(field, sep); idx >= 0 {
			return field[:idx+1] + "[redacted]"
		}
	}
	return "[redacted]"
}

// readyTimeout is how long a start waits for the instance's HTTP port. GOWA
// usually listens within a second or two.
const readyTimeout = 15 * time.Second

// waitUntilListening waits for the instance to accept connections on port, so
// that "running" means it can serve requests and an early crash fails the
// start. An instance that is slow to listen is not treated as failed.
func (s *LifecycleService) waitUntilListening(port int) supervisor.ReadinessProbe {
	return func(ctx context.Context, snapshot supervisor.ProcessSnapshot) error {
		ctx, cancel := context.WithTimeout(ctx, readyTimeout)
		defer cancel()
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		dialer := net.Dialer{Timeout: time.Second}
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			if conn, err := dialer.DialContext(ctx, "tcp", address); err == nil {
				_ = conn.Close()
				return nil
			}
			select {
			case <-ticker.C:
			case <-s.gate.closed:
				return nil
			case <-ctx.Done():
				if s.logger != nil {
					s.logger.Warn("instance is not listening on its port yet", "instance", snapshot.InstanceID, "port", port, "waited", readyTimeout)
				}
				return nil
			}
		}
	}
}

// exitedWhileStarting returns the reason an instance process ended before it
// was ready. PersistSupervisorExit, or the user's stop, already saved it.
func (s *LifecycleService) exitedWhileStarting(ctx context.Context, id int64) error {
	instance, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case instance.ErrorMessage != nil:
		return errors.New(*instance.ErrorMessage)
	case s.gate.closing():
		return ErrShuttingDown
	default:
		return errors.New("instance exited before it was ready")
	}
}

func (s *LifecycleService) ensurePort(ctx context.Context, instance Instance) (int, error) {
	if instance.Port != nil && (s.checker == nil || s.checker.IsPortAvailable(*instance.Port)) {
		return *instance.Port, nil
	}
	if s.ports == nil {
		return 0, fmt.Errorf("instance port unavailable")
	}
	port, err := s.ports.Next(ctx)
	if err != nil {
		return 0, err
	}
	defer s.ports.Release(port)
	if err := s.repo.UpdatePort(ctx, instance.ID, &port); err != nil {
		return 0, err
	}
	return port, nil
}

func (s *LifecycleService) stopWith(ctx context.Context, id int64, force bool) (LifecycleStatus, error) {
	s.crashes.forget(id)
	if !s.processActive(id) {
		// A start may be about to launch the process: let it, then stop it.
		startMu := s.acquireStartLock(id)
		startMu.mu.Lock()
		defer s.releaseStartLock(id, startMu)
	}
	return s.stopProcess(ctx, id, force)
}

// Hold stops the instance, cancels a pending automatic restart, and keeps the
// instance from starting until release is called. Use it to change files the
// process works with.
func (s *LifecycleService) Hold(ctx context.Context, id int64) (release func(), err error) {
	ctx = context.WithoutCancel(ctx)
	if !s.gate.enter() {
		return nil, ErrShuttingDown
	}
	s.crashes.forget(id)
	if s.processActive(id) {
		// Also ends a start that still waits for the port.
		if _, err := s.stopProcess(ctx, id, false); err != nil && !errors.Is(err, supervisor.ErrNotRunning) {
			s.gate.leave()
			return nil, err
		}
	}
	startMu := s.acquireStartLock(id)
	startMu.mu.Lock()
	release = func() {
		s.releaseStartLock(id, startMu)
		s.gate.leave()
	}
	// Another start may have come first.
	if _, err := s.stopProcess(ctx, id, false); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (s *LifecycleService) processActive(id int64) bool {
	snapshot, ok := s.supervisor.Status(id)
	return ok && snapshot.State != supervisor.StateStopped && snapshot.State != supervisor.StateFailed
}

func (s *LifecycleService) stopProcess(ctx context.Context, id int64, force bool) (LifecycleStatus, error) {
	s.crashes.forget(id)
	instance, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return LifecycleStatus{}, err
	}
	var snapshot supervisor.ProcessSnapshot
	if current, ok := s.supervisor.Status(id); ok && current.State != supervisor.StateStopped && current.State != supervisor.StateFailed {
		if force {
			snapshot, err = s.supervisor.Kill(ctx, id)
		} else {
			snapshot, err = s.supervisor.Stop(ctx, id)
		}
		if err != nil {
			return LifecycleStatus{}, err
		}
	} else {
		snapshot = current
		snapshot.State = supervisor.StateStopped
	}
	if _, err := s.repo.UpdateStatus(ctx, id, "stopped", nil); err != nil {
		return LifecycleStatus{}, err
	}
	s.clearRuntimeCaches(id)
	instance.Status = "stopped"
	instance.ErrorMessage = nil
	return s.statusFrom(ctx, instance, snapshot, false), nil
}

func (s *LifecycleService) persistFailed(ctx context.Context, id int64, err error) error {
	message := safeSupervisorExitMessage(err.Error())
	_, updateErr := s.repo.UpdateStatus(ctx, id, "failed", &message)
	if updateErr != nil {
		return fmt.Errorf("%w: %v", err, updateErr)
	}
	return errors.New(message)
}

func (s *LifecycleService) acquireStartLock(instanceID int64) *startLock {
	s.mu.Lock()
	defer s.mu.Unlock()
	startMu := s.startMu[instanceID]
	if startMu == nil {
		startMu = &startLock{}
		s.startMu[instanceID] = startMu
	}
	startMu.refs++
	return startMu
}

func (s *LifecycleService) releaseStartLock(instanceID int64, startMu *startLock) {
	startMu.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.startMu[instanceID] != startMu {
		return
	}
	startMu.refs--
	if startMu.refs == 0 {
		delete(s.startMu, instanceID)
	}
}

func (s *LifecycleService) statusFrom(ctx context.Context, instance Instance, snapshot supervisor.ProcessSnapshot, managed bool) LifecycleStatus {
	status := LifecycleStatus{ID: instance.ID, Name: instance.Name, Status: instance.Status, Port: instance.Port, ErrorMessage: instance.ErrorMessage}
	if !managed {
		return status
	}
	status.Status = string(snapshot.State)
	if snapshot.State == supervisor.StateRunning || snapshot.State == supervisor.StateStarting || snapshot.State == supervisor.StateStopping {
		pid := snapshot.PID
		status.PID = &pid
		status.RunningVersion = s.runningVersion(instance.ID)
	}
	if !snapshot.StartedAt.IsZero() {
		status.Uptime = int64(s.now().Sub(snapshot.StartedAt).Seconds())
		if status.Uptime < 0 {
			status.Uptime = 0
		}
	}
	if snapshot.State == supervisor.StateRunning && snapshot.PID > 0 && s.monitor != nil {
		dataDir := ""
		if resolver, ok := s.fs.(InstanceDirResolver); ok {
			if dir, err := resolver.InstanceDir(instance.ID); err == nil {
				dataDir = dir
			}
		}
		monitorCtx, cancel := context.WithTimeout(ctx, s.monitorTimeout)
		defer cancel()
		if resources, ok := s.monitor.Resources(monitorCtx, instance.ID, snapshot.PID, dataDir); ok {
			status.Resources = &resources
		}
	}
	return status
}

func (s *LifecycleService) clearRuntimeCaches(id int64) {
	if s.cache != nil {
		s.cache.ClearCache(id)
	}
	if s.monitor != nil {
		s.monitor.Clear(id)
	}
	s.flushLogWriters(id)
}

func (s *LifecycleService) setLogWriters(id int64, stdout, stderr *instancelogs.LineWriter) {
	s.logsMu.Lock()
	defer s.logsMu.Unlock()
	s.logWriters[id] = logWriterPair{stdout: stdout, stderr: stderr}
}

func (s *LifecycleService) flushLogWriters(id int64) {
	s.logsMu.Lock()
	pair, ok := s.logWriters[id]
	if ok {
		delete(s.logWriters, id)
	}
	s.logsMu.Unlock()
	if !ok {
		return
	}
	pair.stdout.Flush()
	pair.stderr.Flush()
}

func (s *LifecycleService) setRunningVersion(id int64, version string) {
	s.versionsMu.Lock()
	defer s.versionsMu.Unlock()
	if version == "" {
		delete(s.runningVersions, id)
		return
	}
	s.runningVersions[id] = version
}

// RunningVersions returns the GOWA versions that instance processes run.
func (s *LifecycleService) RunningVersions() []string {
	s.versionsMu.Lock()
	defer s.versionsMu.Unlock()
	versions := make([]string, 0, len(s.runningVersions))
	for id, version := range s.runningVersions {
		if s.processActive(id) {
			versions = append(versions, version)
		}
	}
	return versions
}

func (s *LifecycleService) runningVersion(id int64) string {
	s.versionsMu.Lock()
	defer s.versionsMu.Unlock()
	return s.runningVersions[id]
}

// versionFromBinaryPath returns the version of an installed GOWA binary,
// which lives at <data>/bin/versions/<version>/<binary>. It returns ""
// for any other path, such as the legacy <data>/bin/<binary> fallback.
func versionFromBinaryPath(path string) string {
	versionDir := filepath.Dir(path)
	if filepath.Base(filepath.Dir(versionDir)) != "versions" {
		return ""
	}
	return filepath.Base(versionDir)
}
