package instances

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/fadlee/gowa-manager/internal/supervisor"
)

// ErrShuttingDown is returned for lifecycle operations requested after the
// manager began to shut down.
var ErrShuttingDown = errors.New("manager is shutting down")

// shutdownGate tracks running lifecycle operations so that shutdown can
// refuse new ones and wait for the rest.
type shutdownGate struct {
	mu      sync.Mutex
	closed  chan struct{} // closed when shutdown begins
	ops     sync.WaitGroup
	drained bool // no process can be launched any more; children are being stopped

	// launches is held for reading while a process is launched and
	// registered, so that drain cannot miss one.
	launches sync.RWMutex
}

func newShutdownGate() *shutdownGate { return &shutdownGate{closed: make(chan struct{})} }

func (g *shutdownGate) enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closing() {
		return false
	}
	g.ops.Add(1)
	return true
}

func (g *shutdownGate) leave() { g.ops.Done() }

func (g *shutdownGate) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closing() {
		close(g.closed)
	}
}

func (g *shutdownGate) closing() bool {
	select {
	case <-g.closed:
		return true
	default:
		return false
	}
}

// beginLaunch must succeed before a process is launched. Call done once the
// process is registered with the supervisor; calling it again is harmless.
func (g *shutdownGate) beginLaunch() (done func(), ok bool) {
	g.launches.RLock()
	if g.isDrained() {
		g.launches.RUnlock()
		return nil, false
	}
	return sync.OnceFunc(g.launches.RUnlock), true
}

// drain waits for running operations, at most until ctx is done, and then
// refuses to launch further processes.
func (g *shutdownGate) drain(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		g.ops.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	g.launches.Lock()
	defer g.launches.Unlock()
	g.mu.Lock()
	g.drained = true
	g.mu.Unlock()
}

func (g *shutdownGate) isDrained() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.drained
}

// BeginShutdown refuses new lifecycle operations and stops recording process
// exits. Call it as soon as shutdown is requested: a service manager may
// signal the instances together with the manager, and those exits must not
// be saved as crashes or stops.
func (s *LifecycleService) BeginShutdown() {
	s.gate.close()
}

// Shutdown stops every instance process. The saved status stays "running", so
// the next manager start brings the same instances back. Cancelling ctx kills
// the processes instead of waiting for them to exit.
func (s *LifecycleService) Shutdown(ctx context.Context) error {
	s.BeginShutdown()
	s.crashes.close()
	s.gate.drain(ctx)

	// Bookkeeping must finish even when ctx asks for a forced stop.
	dbCtx := context.WithoutCancel(ctx)
	var errs []error
	items, err := s.repo.List(dbCtx)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	var errMu sync.Mutex
	for _, item := range items {
		if s.crashes.pending(item.ID) {
			// Crashed and about to be restarted: let the next start do that.
			if _, err := s.repo.UpdateStatus(dbCtx, item.ID, string(supervisor.StateRunning), nil); err != nil && !errors.Is(err, ErrNotFound) {
				errMu.Lock()
				errs = append(errs, err)
				errMu.Unlock()
			}
		}
		snapshot, ok := s.supervisor.Status(item.ID)
		if !ok || snapshot.State == supervisor.StateStopped || snapshot.State == supervisor.StateFailed {
			continue
		}
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			_, err := s.supervisor.Stop(ctx, id)
			// A forced stop reports the cancelled ctx after killing the
			// process, and one that exited by itself is not running.
			if err != nil && ctx.Err() == nil && !errors.Is(err, supervisor.ErrNotRunning) {
				errMu.Lock()
				errs = append(errs, fmt.Errorf("stop instance %d: %w", id, err))
				errMu.Unlock()
			}
		}(item.ID)
	}
	wg.Wait()
	return errors.Join(errs...)
}
