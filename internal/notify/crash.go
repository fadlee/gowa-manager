package notify

import (
	"context"
	"fmt"
	"time"

	"github.com/fadlee/gowa-manager/internal/instances"
)

const (
	// crashNoticeInterval limits crash messages per instance.
	crashNoticeInterval = time.Hour
	// recoveredAfter is how long an instance must run without a crash.
	recoveredAfter = 10 * time.Minute
)

// incident is the crash history of one instance. It is open from a crash until
// the instance has recovered or was stopped.
type incident struct {
	open     bool
	reported bool // a message was sent, so the recovery is worth one too
	down     bool // the "stays down" message was sent
	noticeAt time.Time

	pid   int // process seen by the last check, and since when
	since time.Time
}

// InstanceCrashed reports that an instance crashed, or could not be started
// when the manager started. restarting tells whether another automatic start
// follows.
func (s *Service) InstanceCrashed(id int64, restarting bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	item, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return // deleted meanwhile
	}
	settings := s.current()

	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	inc := s.incidents[id]
	if inc == nil {
		inc = &incident{}
		s.incidents[id] = inc
	}
	inc.open, inc.pid = true, 0
	if !settings.anyChannel() {
		return
	}
	message := Message{Instance: ref(item)}
	if item.ErrorMessage != nil {
		message.Reason = *item.ErrorMessage
	}
	if restarting {
		inc.down = false
		if !settings.Events.Crash || inc.reported || (!inc.noticeAt.IsZero() && s.now().Sub(inc.noticeAt) < crashNoticeInterval) {
			return
		}
		inc.noticeAt = s.now()
		message.Event = "instance.crashed"
		message.Text = fmt.Sprintf("⚠️ Instance %q crashed. The manager is restarting it.", item.Name)
	} else {
		if !settings.Events.Down || inc.down {
			return
		}
		inc.down = true
		message.Event = "instance.down"
		message.Text = fmt.Sprintf("🔴 Instance %q is down and will not be restarted automatically. Fix the cause, then start it again.", item.Name)
	}
	inc.reported = true
	s.enqueue(settings, message)
}

// checkRecovery closes the incidents of instances that run stably again or
// were stopped. It returns the instances.
func (s *Service) checkRecovery(ctx context.Context) ([]instances.Instance, error) {
	settings := s.current()

	// Read under the lock: an older list could close an incident that was
	// opened after it was read.
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	items, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]instances.Instance, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	for id, inc := range s.incidents {
		item, exists := byID[id]
		if !exists {
			delete(s.incidents, id)
			continue
		}
		if !inc.open {
			continue
		}
		if item.Status == "stopped" {
			*inc = incident{noticeAt: inc.noticeAt}
			continue
		}
		pid, running := s.runningPID(ctx, id)
		if !running {
			inc.pid = 0
			continue
		}
		if pid != inc.pid {
			inc.pid, inc.since = pid, s.now()
			continue
		}
		if s.now().Sub(inc.since) < recoveredAfter {
			continue
		}
		reported := inc.reported
		*inc = incident{noticeAt: inc.noticeAt}
		if reported && settings.Events.Recovery {
			s.enqueue(settings, Message{Event: "instance.recovered", Instance: ref(item), Text: fmt.Sprintf("✅ Instance %q has been running for 10 minutes without a crash.", item.Name)})
		}
	}
	return items, nil
}

func ref(item instances.Instance) *InstanceRef {
	return &InstanceRef{ID: item.ID, Key: item.Key, Name: item.Name}
}
