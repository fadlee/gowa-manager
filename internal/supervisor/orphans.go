package supervisor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// ErrOrphanRunning means that a leftover process could not be stopped.
var ErrOrphanRunning = errors.New("leftover instance process is still running")

// StopOrphans stops every process whose executable lives under binDir and
// returns how many it stopped. The caller must own the data directory binDir
// belongs to (the manager's ownership lock) and must not have started any
// process yet: then every match was left behind by a previous manager that
// crashed, was killed, or predates stopping instances on shutdown. Left
// running, it would share a WhatsApp session database with its replacement.
func StopOrphans(ctx context.Context, binDir string) (int, error) {
	root, err := canonicalPath(binDir)
	if err != nil {
		return 0, err
	}
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("list processes: %w", err)
	}
	var orphans []*process.Process
	for _, p := range procs {
		exe, err := p.ExeWithContext(ctx)
		if err != nil || exe == "" {
			continue // exited meanwhile, or owned by another user
		}
		path, err := canonicalPath(strings.TrimSuffix(exe, " (deleted)"))
		if err == nil && strings.HasPrefix(path, root+string(filepath.Separator)) {
			orphans = append(orphans, p)
		}
	}
	for _, p := range orphans {
		_ = p.TerminateWithContext(ctx)
	}
	waitForExit(ctx, orphans)
	var killErr error
	for _, p := range orphans {
		if isRunning(ctx, p) {
			killErr = errors.Join(killErr, p.KillWithContext(ctx))
		}
	}
	waitForExit(ctx, orphans)
	for _, p := range orphans {
		if isRunning(ctx, p) {
			return len(orphans), errors.Join(fmt.Errorf("%w: pid %d", ErrOrphanRunning, p.Pid), killErr)
		}
	}
	return len(orphans), nil
}

func waitForExit(ctx context.Context, procs []*process.Process) {
	deadline := time.Now().Add(stopGracePeriod)
	for anyRunning(ctx, procs) && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(50 * time.Millisecond)
	}
}

func anyRunning(ctx context.Context, procs []*process.Process) bool {
	for _, p := range procs {
		if isRunning(ctx, p) {
			return true
		}
	}
	return false
}

// isRunning also compares the start time, so a reused PID is not a match. A
// zombie (exited, not yet reaped by its parent) no longer holds any files.
func isRunning(ctx context.Context, p *process.Process) bool {
	running, err := p.IsRunningWithContext(ctx)
	if err != nil || !running {
		return false
	}
	status, err := p.StatusWithContext(ctx)
	return err != nil || len(status) == 0 || status[0] != process.Zombie
}

func canonicalPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path, nil
}
