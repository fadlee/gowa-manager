package instances

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/fadlee/gowa-manager/internal/supervisor"
)

// defaultRestartDelays is the backoff before each automatic restart of a
// crashed instance. When all of them are used up the instance stays failed.
var defaultRestartDelays = []time.Duration{5 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute}

// stableUptime is how long an instance must run before a later crash counts
// as a new problem instead of a repeat of the previous one.
const stableUptime = 10 * time.Minute

// crashTracker decides when a crashed instance is restarted automatically.
// Only an instance that started successfully is restarted; a start that fails
// outright is reported to the caller and left failed.
type crashTracker struct {
	delays []time.Duration

	mu     sync.Mutex
	closed bool
	runs   map[int64]*crashRun
}

type crashRun struct {
	pid       int
	startedAt time.Time
	attempts  int
	timer     *time.Timer // non-nil from a crash until the restart succeeded
}

func newCrashTracker() *crashTracker {
	return &crashTracker{delays: defaultRestartDelays, runs: make(map[int64]*crashRun)}
}

// started records a successful start. A start requested by a user (or by the
// manager itself at boot) resets the attempt count, an automatic one keeps it.
func (t *crashTracker) started(id int64, snapshot supervisor.ProcessSnapshot, automatic bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	run := t.runs[id]
	if run == nil {
		run = &crashRun{}
		t.runs[id] = run
	}
	if run.timer != nil {
		run.timer.Stop()
		run.timer = nil
	}
	if !automatic {
		run.attempts = 0
	}
	run.pid = snapshot.PID
	run.startedAt = snapshot.StartedAt
}

// forget cancels a pending restart, e.g. because the user stopped the
// instance.
func (t *crashTracker) forget(id int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if run := t.runs[id]; run != nil && run.timer != nil {
		run.timer.Stop()
	}
	delete(t.runs, id)
}

// crashed schedules restart after a crash of process pid. It returns the
// delay and attempt number, or ok=false when no restart will follow.
func (t *crashTracker) crashed(id int64, pid int, now time.Time, restart func()) (delay time.Duration, attempt int, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	run := t.runs[id]
	if run == nil || run.pid != pid {
		return 0, 0, false
	}
	if now.Sub(run.startedAt) >= stableUptime {
		run.attempts = 0
	}
	return t.scheduleLocked(run, restart)
}

// retry schedules another attempt after an automatic restart itself failed.
func (t *crashTracker) retry(id int64, restart func()) (delay time.Duration, attempt int, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	run := t.runs[id]
	if run == nil {
		return 0, 0, false
	}
	return t.scheduleLocked(run, restart)
}

func (t *crashTracker) scheduleLocked(run *crashRun, restart func()) (time.Duration, int, bool) {
	if t.closed {
		return 0, run.attempts, false // still pending, for the next manager start
	}
	if run.attempts >= len(t.delays) {
		run.timer = nil
		return 0, run.attempts, false
	}
	delay := t.delays[run.attempts]
	run.attempts++
	run.timer = time.AfterFunc(delay, restart)
	return delay, run.attempts, true
}

// pending reports whether the instance crashed and still waits for its
// automatic restart. A start or stop by a user ends that.
func (t *crashTracker) pending(id int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	run := t.runs[id]
	return run != nil && run.timer != nil
}

// close stops the timers and refuses new restarts. Pending restarts stay
// pending.
func (t *crashTracker) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	for _, run := range t.runs {
		if run.timer != nil {
			run.timer.Stop()
		}
	}
}

// errRestartCancelled ends an automatic restart that is no longer wanted.
var errRestartCancelled = errors.New("automatic restart was cancelled")

// restartAfterCrash is the crash tracker's timer callback.
func (s *LifecycleService) restartAfterCrash(id int64) {
	_, err := s.start(context.Background(), id, true)
	if err == nil || errors.Is(err, errRestartCancelled) || errors.Is(err, ErrShuttingDown) {
		return
	}
	delay, attempt, ok := s.crashes.retry(id, func() { s.restartAfterCrash(id) })
	s.announceRestartPlan(id, delay, attempt, ok)
}

func (s *LifecycleService) announceRestartPlan(id int64, delay time.Duration, attempt int, ok bool) {
	if s.gate.closing() {
		return // the next manager start continues
	}
	if s.onCrash != nil {
		s.onCrash(id, ok)
	}
	if s.logger == nil {
		return
	}
	if ok {
		s.logger.Warn("instance will be restarted", "instance", id, "delay", delay, "attempt", attempt, "max_attempts", len(s.crashes.delays))
		return
	}
	s.logger.Error("instance stays down after a crash; start it again after fixing the cause", "instance", id, "restart_attempts", attempt)
}

func (s *LifecycleService) logInfo(msg string, args ...any) {
	if s.logger != nil {
		s.logger.Info(msg, args...)
	}
}
