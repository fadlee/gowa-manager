package notify

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/fadlee/gowa-manager/internal/instances"
)

const (
	// lostAfter is the number of checks in a row that must find a device not
	// logged in. It rides out reconnects and the login after a restart.
	lostAfter = 3

	maxDeviceRequests = 4
)

// device is a WhatsApp device that was logged in when last seen. The list is
// saved, so a logout while the manager was off is noticed too.
type device struct {
	ID    string `json:"id"`
	Phone string `json:"phone,omitempty"`
	Name  string `json:"name,omitempty"`
	// What was reported: Lost for any loss, LoggedOut if it must be linked
	// again.
	Lost      bool `json:"lost,omitempty"`
	LoggedOut bool `json:"loggedOut,omitempty"`

	misses int
}

func (d *device) ref() DeviceRef { return DeviceRef{ID: d.ID, Phone: d.Phone, Name: d.Name} }

func (d *device) same(other device) bool {
	return d.ID == other.ID || d.Phone != "" && d.Phone == other.Phone
}

func (s *Service) checkDevices(ctx context.Context, items []instances.Instance) {
	settings := s.current()
	if !settings.anyChannel() || !settings.Events.Logout {
		// Start afresh when it is turned on again, instead of reporting
		// everything that happened in between.
		s.watchMu.Lock()
		defer s.watchMu.Unlock()
		if len(s.known) > 0 {
			s.known = make(map[string][]*device)
			s.saveDevices(ctx)
		}
		return
	}

	records := make([][]map[string]any, len(items)) // nil: could not be read
	limit := make(chan struct{}, maxDeviceRequests)
	var wg sync.WaitGroup
	for i, item := range items {
		if item.Status != "running" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			if response, err := s.devices.Fetch(ctx, item); err == nil && response.Devices != nil && response.Source != "not-running" {
				records[i] = response.Devices
			}
		}()
	}
	wg.Wait()

	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	changed := false
	exists := make(map[string]bool, len(items))
	for i, item := range items {
		exists[item.Key] = true
		if records[i] != nil && s.compareDevices(settings, item, records[i]) {
			changed = true
		}
	}
	for key := range s.known {
		if !exists[key] {
			delete(s.known, key)
			changed = true
		}
	}
	if changed {
		s.saveDevices(ctx)
	}
}

// compareDevices updates the known devices of an instance from the records
// GOWA returned and reports the differences. It returns whether the saved list
// changed.
func (s *Service) compareDevices(settings Settings, item instances.Instance, records []map[string]any) (changed bool) {
	known := s.known[item.Key]
	linked := make(map[*device]bool)
	paired := make([]device, 0, len(records)) // not logged in, but still has its WhatsApp account
	var back, loggedOut, disconnected []DeviceRef
	for _, record := range records {
		found := parseDevice(record)
		if found.ID == "" {
			continue
		}
		if !instances.IsLinkedDevice(record) {
			// GOWA removes the JID when WhatsApp logs a device out, and
			// keeps it when only the connection is lost.
			if text(record, "jid") != "" {
				paired = append(paired, found)
			}
			continue
		}
		var match *device
		for _, d := range known {
			if d.same(found) {
				match = d
				break
			}
		}
		if match == nil {
			match = &found
			known = append(known, match)
			changed = true
		}
		linked[match] = true
		match.misses = 0
		if match.Phone != found.Phone && found.Phone != "" || match.Name != found.Name && found.Name != "" || match.Lost {
			if match.Lost {
				back = append(back, found.ref())
			}
			found.Phone, found.Name = cmp.Or(found.Phone, match.Phone), cmp.Or(found.Name, match.Name)
			*match = found
			changed = true
		}
	}
	for _, d := range known {
		if linked[d] || d.LoggedOut {
			continue
		}
		stillPaired := false
		for _, other := range paired {
			stillPaired = stillPaired || d.same(other)
		}
		if d.Lost && stillPaired {
			d.misses = 0 // still only disconnected
			continue
		}
		if d.misses++; d.misses < lostAfter {
			continue
		}
		d.Lost, d.LoggedOut, d.misses, changed = true, !stillPaired, 0, true
		if stillPaired {
			disconnected = append(disconnected, d.ref())
		} else {
			loggedOut = append(loggedOut, d.ref())
		}
	}
	if len(known) > 0 {
		s.known[item.Key] = known
	}

	report := func(event, format string, devices []DeviceRef) {
		if len(devices) > 0 {
			s.enqueue(settings, Message{Event: event, Instance: ref(item), Devices: devices, Text: fmt.Sprintf(format, item.Name, labels(devices))})
		}
	}
	report("device.logged_out", "🔴 WhatsApp is logged out on instance %q: %s. Open the instance and link the device again.", loggedOut)
	report("device.disconnected", "🟠 WhatsApp lost its connection on instance %q: %s.", disconnected)
	if settings.Events.Recovery {
		report("device.connected", "✅ WhatsApp is connected again on instance %q: %s.", back)
	}
	return changed
}

func (s *Service) saveDevices(ctx context.Context) {
	if err := saveJSON(ctx, s.db, devicesKey, s.known); err != nil && ctx.Err() == nil {
		s.logger.Warn("notifications: failed to save the known devices", "error", err)
	}
}

// parseDevice reads a device record. Multi-device GOWA sends "id", "jid" and
// "phone_number"; older versions send "device" or "jid" with the account.
func parseDevice(record map[string]any) device {
	account := text(record, "jid")
	if account == "" {
		account = text(record, "device")
	}
	d := device{ID: text(record, "id"), Phone: text(record, "phone_number"), Name: text(record, "display_name")}
	if d.Name == "" {
		d.Name = text(record, "name")
	}
	if d.Phone == "" {
		// 628123456789:12@s.whatsapp.net
		if user, _, ok := strings.Cut(account, "@"); ok {
			d.Phone = user[:len(user)-len(strings.TrimLeft(user, "0123456789"))]
		}
	}
	if d.ID == "" {
		if d.ID = d.Phone; d.ID == "" {
			d.ID = account
		}
	}
	return d
}

func text(record map[string]any, key string) string {
	value, _ := record[key].(string)
	return strings.TrimSpace(value)
}

func labels(devices []DeviceRef) string {
	names := make([]string, len(devices))
	for i, d := range devices {
		switch {
		case d.Phone != "" && d.Name != "":
			names[i] = fmt.Sprintf("%s (+%s)", d.Name, strings.TrimPrefix(d.Phone, "+"))
		case d.Phone != "":
			names[i] = "+" + strings.TrimPrefix(d.Phone, "+")
		case d.Name != "":
			names[i] = d.Name
		default:
			names[i] = d.ID
		}
	}
	return strings.Join(names, ", ")
}
