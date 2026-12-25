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
	timer     *time.Timer // non-nil while a restart is pending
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
	if t.closed || run.attempts >= len(t.delays) {
		return 0, run.attempts, false
	}
	delay := t.delays[run.attempts]
	run.attempts++
	run.timer = time.AfterFunc(delay, restart)
	return delay, run.attempts, true
}

// close cancels every pending restart, refuses new ones, and returns the
// instances that were waiting for one.
func (t *crashTracker) close() []int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	var pending []int64
	for id, run := range t.runs {
		if run.timer != nil && run.timer.Stop() {
			pending = append(pending, id)
		}
	}
	return pending
}

// restartAfterCrash is the crash tracker's timer callback.
func (s *LifecycleService) restartAfterCrash(id int64) {
	ctx := context.Background()
	// The instance may have been stopped, reset, or deleted meanwhile.
	instance, err := s.repo.FindByID(ctx, id)
	if err != nil || instance.Status != string(supervisor.StateFailed) {
		s.crashes.forget(id)
		return
	}
	s.logInfo("restarting crashed instance", "instance", id)
	_, err = s.start(ctx, id, true)
	if errors.Is(err, ErrShuttingDown) {
		// Leave the restart to the next manager start.
		_, _ = s.repo.UpdateStatus(ctx, id, string(supervisor.StateRunning), nil)
		return
	}
	if err != nil {
		delay, attempt, ok := s.crashes.retry(id, func() { s.restartAfterCrash(id) })
		s.logRestartPlan(id, delay, attempt, ok)
	}
}

func (s *LifecycleService) logRestartPlan(id int64, delay time.Duration, attempt int, ok bool) {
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
