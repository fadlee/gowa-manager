package instances

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/fadlee/gowa-manager/internal/supervisor"
)

func (r *fakeLifecycleRepo) status(id int64) string {
	item, _ := r.FindByID(context.Background(), id)
	return item.Status
}

// crash makes the fake supervisor report that the instance's process died,
// the way the real one does.
func (d *testLifecycleDeps) crash(lc *LifecycleService, id int64) {
	d.supervisor.mu.Lock()
	snapshot := d.supervisor.status[id]
	delete(d.supervisor.status, id)
	d.supervisor.mu.Unlock()
	snapshot.ExitError = "exit status 1"
	lc.PersistSupervisorExit(snapshot)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting until %s", what)
}

func TestLifecycleRestartFinishesAfterCallerIsGone(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	deps.repo.instances[1] = testInstance(1, "running", 3000)
	deps.supervisor.status[1] = supervisor.ProcessSnapshot{InstanceID: 1, State: supervisor.StateRunning, PID: 10}
	ctx, cancel := context.WithCancel(context.Background())
	lc.sleep = func(ctx context.Context, _ time.Duration) error {
		cancel() // the browser disconnects between stop and start
		return ctx.Err()
	}

	if _, err := lc.Restart(ctx, 1); err != nil {
		t.Fatalf("Restart error = %v", err)
	}
	if got := deps.repo.status(1); got != "running" {
		t.Fatalf("status = %q, want running", got)
	}
}

func TestLifecycleRestartsCrashedInstanceUntilLimit(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	lc.crashes.delays = []time.Duration{time.Millisecond, time.Millisecond}
	deps.repo.instances[1] = testInstance(1, "stopped", 3000)
	if _, err := lc.Start(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	for want := 2; want <= 3; want++ {
		deps.crash(lc, 1)
		eventually(t, "the instance is restarted", func() bool {
			return deps.supervisor.StartCalls() == want && deps.repo.status(1) == "running"
		})
		// The restart is only registered once Start returned.
		eventually(t, "the restart is registered", func() bool {
			lc.crashes.mu.Lock()
			defer lc.crashes.mu.Unlock()
			return lc.crashes.runs[1].timer == nil
		})
	}
	deps.crash(lc, 1)
	time.Sleep(30 * time.Millisecond)
	if got := deps.supervisor.StartCalls(); got != 3 {
		t.Fatalf("start calls = %d, want 3 (limit reached)", got)
	}
	if got := deps.repo.status(1); got != "failed" {
		t.Fatalf("status = %q, want failed", got)
	}

	// A start by the user allows the full number of restarts again.
	if _, err := lc.Start(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	deps.crash(lc, 1)
	eventually(t, "the instance is restarted again", func() bool { return deps.supervisor.StartCalls() == 5 })
}

func TestCrashTrackerForgetsAttemptsAfterStableRun(t *testing.T) {
	tracker := newCrashTracker()
	tracker.delays = []time.Duration{time.Hour}
	start := time.Now()
	tracker.started(1, supervisor.ProcessSnapshot{PID: 5, StartedAt: start}, false)
	if _, _, ok := tracker.crashed(1, 5, start.Add(time.Second), func() {}); !ok {
		t.Fatal("first crash: want a restart")
	}
	tracker.started(1, supervisor.ProcessSnapshot{PID: 6, StartedAt: start}, true)
	if _, _, ok := tracker.crashed(1, 6, start.Add(time.Second), func() {}); ok {
		t.Fatal("second quick crash: want no restart")
	}
	if _, _, ok := tracker.crashed(1, 6, start.Add(stableUptime), func() {}); !ok {
		t.Fatal("crash after a stable run: want a restart")
	}
	tracker.close()
	if !tracker.pending(1) {
		t.Fatal("restart is no longer pending after close")
	}
}

func TestLifecycleStopCancelsPendingRestart(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	lc.crashes.delays = []time.Duration{20 * time.Millisecond}
	deps.repo.instances[1] = testInstance(1, "stopped", 3000)
	if _, err := lc.Start(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	deps.crash(lc, 1)
	if _, err := lc.Stop(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if got := deps.supervisor.StartCalls(); got != 1 {
		t.Fatalf("start calls = %d, want 1", got)
	}
	if got := deps.repo.status(1); got != "stopped" {
		t.Fatalf("status = %q, want stopped", got)
	}
}

func TestLifecycleShutdownStopsProcessesAndKeepsStatus(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	for id := int64(1); id <= 3; id++ {
		deps.repo.instances[id] = testInstance(id, "stopped", 2999+int(id))
		if _, err := lc.Start(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	deps.crash(lc, 2) // waits for its automatic restart
	lc.BeginShutdown()
	deps.crash(lc, 3) // signalled together with the manager

	if err := lc.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown error = %v", err)
	}
	if deps.supervisor.stopCalls != 1 {
		t.Fatalf("stop calls = %d, want 1", deps.supervisor.stopCalls)
	}
	// The real supervisor reports every state change of a stop.
	if err := lc.PersistSupervisorStatus(context.Background(), supervisor.ProcessSnapshot{InstanceID: 1, State: supervisor.StateStopped}); err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 3; id++ {
		if got := deps.repo.status(id); got != "running" {
			t.Errorf("instance %d status = %q, want running", id, got)
		}
	}
	if _, err := lc.Start(context.Background(), 1); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("Start after shutdown error = %v, want ErrShuttingDown", err)
	}
}

func TestLifecycleRestartInterruptedByShutdownStaysRunning(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	deps.repo.instances[1] = testInstance(1, "running", 3000)
	lc.sleep = func(context.Context, time.Duration) error {
		lc.BeginShutdown()
		return nil
	}
	if _, err := lc.Restart(context.Background(), 1); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("Restart error = %v, want ErrShuttingDown", err)
	}
	if got := deps.repo.status(1); got != "running" {
		t.Fatalf("status = %q, want running", got)
	}
}

func TestLifecycleStartReportsExitReason(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	reason := "exit status 1: basic auth is required"
	instance := testInstance(1, "failed", 3000)
	instance.ErrorMessage = &reason // saved by PersistSupervisorExit
	deps.repo.instances[1] = instance
	deps.supervisor.err = supervisor.ErrProcessExited

	_, err := lc.Start(context.Background(), 1)
	if err == nil || err.Error() != reason {
		t.Fatalf("Start error = %v, want %q", err, reason)
	}
	if got := deps.repo.instances[1].ErrorMessage; got == nil || *got != reason {
		t.Fatalf("saved error = %v, want it unchanged", got)
	}
}

func TestWaitUntilListening(t *testing.T) {
	lc, _ := newTestLifecycle(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := lc.waitUntilListening(port)(context.Background(), supervisor.ProcessSnapshot{}); err != nil {
		t.Fatalf("listening port: %v", err)
	}
	ln.Close()

	// Nothing listens any more: only shutdown ends the wait early.
	done := make(chan error, 1)
	go func() { done <- lc.waitUntilListening(port)(context.Background(), supervisor.ProcessSnapshot{}) }()
	select {
	case <-done:
		t.Fatal("returned although nothing listens")
	case <-time.After(150 * time.Millisecond):
	}
	lc.BeginShutdown()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not return on shutdown")
	}
}

// crashedInstance returns a lifecycle whose instance 1 waits for its automatic
// restart, which the test triggers itself.
func crashedInstance(t *testing.T) (*LifecycleService, *testLifecycleDeps) {
	t.Helper()
	lc, deps := newTestLifecycle(t)
	lc.crashes.delays = []time.Duration{time.Hour}
	deps.repo.instances[1] = testInstance(1, "stopped", 3000)
	if _, err := lc.Start(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	deps.crash(lc, 1)
	return lc, deps
}

func TestLifecycleHoldKeepsCrashedInstanceDown(t *testing.T) {
	lc, deps := crashedInstance(t)
	release, err := lc.Hold(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	// The timer had already fired when the hold cancelled the restart.
	restarted := make(chan struct{})
	go func() { lc.restartAfterCrash(1); close(restarted) }()
	started := make(chan error, 1)
	go func() { _, err := lc.Start(context.Background(), 1); started <- err }()
	time.Sleep(30 * time.Millisecond)
	if got := deps.supervisor.StartCalls(); got != 1 {
		t.Fatalf("start calls while held = %d, want 1", got)
	}
	release()
	<-restarted
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if got := deps.supervisor.StartCalls(); got != 2 {
		t.Fatalf("start calls = %d, want only the user's start", got)
	}
}

func TestLifecycleStopWinsOverFiredRestart(t *testing.T) {
	lc, deps := crashedInstance(t)
	if _, err := lc.Stop(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	lc.restartAfterCrash(1)
	if got := deps.supervisor.StartCalls(); got != 1 {
		t.Fatalf("start calls = %d, want 1", got)
	}
	if got := deps.repo.status(1); got != "stopped" {
		t.Fatalf("status = %q, want stopped", got)
	}
}

func TestLifecycleShutdownKeepsAdmittedStop(t *testing.T) {
	lc, deps := crashedInstance(t)
	// A stop that was admitted before shutdown finishes while it drains.
	if !lc.gate.enter() {
		t.Fatal("gate closed")
	}
	done := make(chan error, 1)
	go func() { done <- lc.Shutdown(context.Background()) }()
	eventually(t, "shutdown begins", lc.gate.closing)
	if _, err := lc.stopWith(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	lc.gate.leave()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := deps.repo.status(1); got != "stopped" {
		t.Fatalf("status = %q, want stopped", got)
	}
}

func TestLifecycleLaunchesNothingAfterForcedShutdown(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	deps.repo.instances[1] = testInstance(1, "stopped", 3000)
	if !lc.gate.enter() { // a start admitted before shutdown, still preparing
		t.Fatal("gate closed")
	}
	defer lc.gate.leave()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := lc.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := lc.startLocked(context.Background(), 1, false); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("start error = %v, want ErrShuttingDown", err)
	}
	if got := deps.supervisor.StartCalls(); got != 0 {
		t.Fatalf("start calls = %d, want 0", got)
	}
}

func TestShutdownGateWaitsForLaunchInProgress(t *testing.T) {
	gate := newShutdownGate()
	launched, ok := gate.beginLaunch()
	if !ok {
		t.Fatal("launch refused")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	drained := make(chan struct{})
	go func() { gate.drain(ctx); close(drained) }()
	select {
	case <-drained:
		t.Fatal("drained while a process is being launched")
	case <-time.After(30 * time.Millisecond):
	}
	launched()
	launched()
	<-drained
}

func TestLifecycleReportsCrashes(t *testing.T) {
	lc, deps := newTestLifecycle(t)
	lc.crashes.delays = []time.Duration{time.Millisecond}
	calls := make(chan bool, 10)
	lc.onCrash = func(id int64, restarting bool) {
		if id != 1 || deps.repo.status(1) != "failed" {
			t.Errorf("instance %d has status %q", id, deps.repo.status(1))
		}
		calls <- restarting
	}
	expect := func(want bool) {
		t.Helper()
		select {
		case got := <-calls:
			if got != want {
				t.Fatalf("restarting = %v, want %v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the crash was not reported")
		}
	}
	deps.repo.instances[1] = testInstance(1, "stopped", 3000)
	if _, err := lc.Start(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	deps.crash(lc, 1)
	expect(true)
	eventually(t, "the restart is registered", func() bool {
		lc.crashes.mu.Lock()
		defer lc.crashes.mu.Unlock()
		return deps.repo.status(1) == "running" && lc.crashes.runs[1].timer == nil
	})
	deps.crash(lc, 1)
	expect(false)

	if _, err := lc.Start(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := lc.Stop(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatal("a start and stop by the user was reported as a crash")
	}
}
