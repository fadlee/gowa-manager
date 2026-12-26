package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fadlee/gowa-manager/internal/instances"
	"github.com/fadlee/gowa-manager/internal/testutil"
)

const testToken = "123456:SECRET-token"

type fakeInstances struct {
	mu      sync.Mutex
	items   []instances.Instance
	devices []map[string]any
	err     error
	pid     int
	onList  func() // runs once, after the list was read
}

func (f *fakeInstances) List(context.Context) ([]instances.Instance, error) {
	f.mu.Lock()
	items, onList := append([]instances.Instance(nil), f.items...), f.onList
	f.onList = nil
	f.mu.Unlock()
	if onList != nil {
		onList()
	}
	return items, nil
}

func (f *fakeInstances) FindByID(_ context.Context, id int64) (instances.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range f.items {
		if item.ID == id {
			return item, nil
		}
	}
	return instances.Instance{}, errors.New("not found")
}

func (f *fakeInstances) Fetch(context.Context, instances.Instance) (instances.DevicesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return instances.DevicesResponse{Devices: f.devices, Source: "live"}, f.err
}

func (f *fakeInstances) runningPID(context.Context, int64) (int, bool) { return f.pid, f.pid != 0 }

type fixture struct {
	*Service
	fake *fakeInstances
	opts Options
	now  time.Time
	logs *strings.Builder
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, _ := testutil.TempDB(t)
	reason := "exit status 1: bad flag"
	f := &fixture{
		fake: &fakeInstances{items: []instances.Instance{{ID: 1, Key: "K1", Name: "sales", Status: "running", ErrorMessage: &reason}}, pid: 100},
		now:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		logs: &strings.Builder{},
	}
	f.opts = Options{DB: db.SQL, Instances: f.fake, Devices: f.fake, RunningPID: f.fake.runningPID, Now: func() time.Time { return f.now }, Logger: slog.New(slog.NewTextHandler(f.logs, nil))}
	f.reload(t)
	return f
}

// reload acts like a restart of the manager.
func (f *fixture) reload(t *testing.T) {
	t.Helper()
	service, err := New(context.Background(), f.opts)
	if err != nil {
		t.Fatal(err)
	}
	f.Service = service
}

func (f *fixture) enableWebhook(t *testing.T, url string) {
	t.Helper()
	settings := DefaultSettings()
	settings.Webhook.Enabled = true
	if err := f.Update(context.Background(), settings, nil, &url); err != nil {
		t.Fatal(err)
	}
}

// events returns the kinds of the messages waiting for the webhook.
func (f *fixture) messages() []Message {
	var messages []Message
	for {
		select {
		case message := <-f.queues[channelWebhook]:
			messages = append(messages, message)
		default:
			return messages
		}
	}
}

func (f *fixture) expect(t *testing.T, events ...string) []Message {
	t.Helper()
	messages := f.messages()
	var got []string
	for _, message := range messages {
		got = append(got, message.Event)
	}
	if !reflect.DeepEqual(got, events) {
		t.Fatalf("events = %v, want %v", got, events)
	}
	return messages
}

func TestCrashMessages(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.InstanceCrashed(1, true)
	f.expect(t) // no channel is on
	f.enableWebhook(t, "http://localhost/hook")

	f.InstanceCrashed(1, true)
	message := f.expect(t, "instance.crashed")[0]
	if message.Reason != "exit status 1: bad flag" || message.Instance.Name != "sales" || !strings.Contains(message.Text, `"sales"`) {
		t.Fatalf("message = %+v", message)
	}
	// More crashes of the same incident are quiet until it stays down.
	f.InstanceCrashed(1, true)
	f.InstanceCrashed(1, false)
	f.InstanceCrashed(1, false)
	f.expect(t, "instance.down")

	// A user starts it; it must run for 10 minutes in one process.
	f.check(ctx)
	f.now = f.now.Add(9 * time.Minute)
	f.check(ctx)
	f.fake.pid = 200
	f.check(ctx)
	f.now = f.now.Add(9 * time.Minute)
	f.check(ctx)
	f.expect(t)
	f.now = f.now.Add(time.Minute)
	f.check(ctx)
	f.check(ctx)
	f.expect(t, "instance.recovered")

	// The next crash within the hour is not reported, and so neither is its
	// recovery.
	f.InstanceCrashed(1, true)
	f.check(ctx)
	f.now = f.now.Add(10 * time.Minute)
	f.check(ctx)
	f.expect(t)
	f.now = f.now.Add(time.Hour)
	f.InstanceCrashed(1, true)
	f.expect(t, "instance.crashed")

	// A stop by the user ends the incident silently.
	f.fake.items[0].Status = "stopped"
	f.check(ctx)
	f.fake.items[0].Status = "running"
	f.check(ctx)
	f.now = f.now.Add(time.Hour)
	f.check(ctx)
	f.expect(t)

	// Staying down is always reported, also after an earlier incident.
	f.InstanceCrashed(1, false)
	f.InstanceCrashed(99, false) // deleted
	f.expect(t, "instance.down")
}

// A crash while the check runs must stay open, although the check read the
// instance as stopped.
func TestCheckKeepsNewerIncident(t *testing.T) {
	f := newFixture(t)
	f.enableWebhook(t, "http://localhost/hook")
	f.InstanceCrashed(1, true)
	f.expect(t, "instance.crashed")
	f.fake.items[0].Status = "stopped"
	f.now = f.now.Add(2 * time.Hour)

	done := make(chan struct{})
	f.fake.onList = func() {
		go func() {
			defer close(done)
			f.InstanceCrashed(1, true)
		}()
		// With the list read outside the lock, the crash gets in first.
		time.Sleep(50 * time.Millisecond)
	}
	f.check(context.Background())
	<-done
	f.watchMu.Lock()
	open := f.incidents[1].open
	f.watchMu.Unlock()
	if !open {
		t.Fatal("the check closed a newer incident")
	}
}

func record(id, jid, state string) map[string]any {
	return map[string]any{"id": id, "jid": jid, "state": state, "display_name": "Shop"}
}

func TestDeviceMessages(t *testing.T) {
	const jid = "628123456789:12@s.whatsapp.net"
	f := newFixture(t)
	ctx := context.Background()
	f.enableWebhook(t, "http://localhost/hook")
	see := func(times int, devices ...map[string]any) {
		f.fake.devices = append([]map[string]any{}, devices...)
		for range times {
			f.check(ctx)
		}
	}

	see(5, record("new", "", "connected")) // never logged in
	see(1, record("d1", jid, "logged_in"))
	see(2, record("d1", "", "disconnected"))
	see(1, record("d1", jid, "logged_in")) // back before the third check
	see(2, record("d1", "", "disconnected"))
	f.expect(t)
	see(3, record("d1", "", "disconnected"))
	message := f.expect(t, "device.logged_out")[0]
	if want := []DeviceRef{{ID: "d1", Phone: "628123456789", Name: "Shop"}}; !reflect.DeepEqual(message.Devices, want) || !strings.Contains(message.Text, "Shop (+628123456789)") {
		t.Fatalf("message = %+v", message)
	}
	see(2, record("d1", jid, "logged_in"))
	f.expect(t, "device.connected")

	// The account is kept, so only the connection is gone.
	see(8, record("d1", jid, "disconnected"))
	f.expect(t, "device.disconnected")
	// It is logged out later: now it must be linked again.
	see(2, record("d1", "", "disconnected"))
	f.expect(t)
	f.reload(t)
	see(8, record("d1", "", "disconnected"))
	f.expect(t, "device.logged_out")
	see(1, record("d1", jid, "logged_in"))
	f.expect(t, "device.connected")

	// An instance that does not answer says nothing about its devices.
	f.fake.err = errors.New("timeout")
	see(5)
	f.fake.err = nil
	f.fake.items[0].Status = "stopped"
	see(5)
	f.fake.items[0].Status = "running"
	f.expect(t)

	// A logout while the manager was off is noticed, once.
	f.reload(t)
	see(5, record("d1", "", "disconnected"))
	f.expect(t, "device.logged_out")
	f.reload(t)
	see(5, record("d1", "", "disconnected"))
	f.expect(t)

	// Older GOWA only lists devices that are logged in.
	old := map[string]any{"name": "Old", "device": "62811:3@s.whatsapp.net"}
	see(1, old)
	see(1, map[string]any{"name": "Old", "device": "62811:4@s.whatsapp.net"})
	f.expect(t)
	see(3)
	f.expect(t, "device.logged_out")

	// Nothing that happens while it is off is reported later.
	see(1, record("d2", jid, "logged_in"))
	f.messages()
	settings := f.current()
	settings.Events.Logout = false
	if err := f.Update(ctx, settings, nil, nil); err != nil {
		t.Fatal(err)
	}
	see(1)
	settings.Events.Logout = true
	if err := f.Update(ctx, settings, nil, nil); err != nil {
		t.Fatal(err)
	}
	see(5)
	f.expect(t)

	// The devices of a deleted instance are forgotten.
	see(1, record("d2", jid, "logged_in"))
	f.fake.items = nil
	see(1)
	if len(f.known) != 0 {
		t.Fatalf("known = %v", f.known)
	}
}

func TestSettingsKeepAndHideSecrets(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	settings := DefaultSettings()
	settings.Telegram = Telegram{Enabled: true, ChatID: "-100123"}
	settings.Webhook.Enabled = true
	token, hook := testToken, "https://hooks.example.com/T0/SECRET?key=SECRET"
	if err := f.Update(ctx, settings, &token, &hook); err != nil {
		t.Fatal(err)
	}
	f.reload(t)
	settings.Events.Crash = false
	if err := f.Update(ctx, settings, nil, nil); err != nil { // secrets are kept
		t.Fatal(err)
	}
	if got := f.current(); got.Telegram.BotToken != testToken || got.Webhook.URL != hook || got.Events.Crash {
		t.Fatalf("settings = %+v", got)
	}
	raw, _ := json.Marshal(f.View())
	if strings.Contains(string(raw), "SECRET") || !strings.Contains(string(raw), "123456:…") || !strings.Contains(string(raw), "https://hooks.example.com/…") {
		t.Fatalf("view = %s", raw)
	}

	empty := ""
	for name, update := range map[string]func(*Settings) (token, url *string){
		"token removed while on": func(*Settings) (*string, *string) { return &empty, nil },
		"URL removed while on":   func(*Settings) (*string, *string) { return nil, &empty },
		"token with a path":      func(*Settings) (*string, *string) { bad := "1:a/../b"; return &bad, nil },
		"URL without http":       func(*Settings) (*string, *string) { bad := "file:///SECRET"; return nil, &bad },
		"no chat ID":             func(s *Settings) (*string, *string) { s.Telegram.ChatID = ""; return nil, nil },
		"chat ID with spaces":    func(s *Settings) (*string, *string) { s.Telegram.ChatID = "a b"; return nil, nil },
	} {
		changed := settings
		token, url := update(&changed)
		if err := f.Update(ctx, changed, token, url); !errors.Is(err, ErrInvalidSettings) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	if err := f.Update(ctx, DefaultSettings(), &empty, &empty); err != nil {
		t.Fatal(err)
	}
	if got := f.current(); got != DefaultSettings() {
		t.Fatalf("settings = %+v, want the defaults", got)
	}
	if _, err := f.Test(ctx); !errors.Is(err, ErrNoChannel) {
		t.Fatalf("Test() error = %v, want ErrNoChannel", err)
	}
}

func TestDeliveryRetriesAndHidesSecrets(t *testing.T) {
	var mu sync.Mutex
	answers, location := []int{500, 429, 200}, "/elsewhere"
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		bodies = append(bodies, r.Method+" "+r.URL.Path+" "+string(body))
		code := 200
		if len(answers) > 0 {
			code, answers = answers[0], answers[1:]
		}
		if code == 302 {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
	}))
	t.Cleanup(server.Close)
	received := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), bodies...) }
	reset := func(codes ...int) { mu.Lock(); defer mu.Unlock(); answers, bodies = codes, nil }

	f := newFixture(t)
	f.opts.RetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	f.opts.TelegramURL = server.URL
	f.reload(t)
	ctx := context.Background()
	settings := DefaultSettings()
	settings.Telegram = Telegram{Enabled: true, ChatID: "42"}
	token := testToken
	if err := f.Update(ctx, settings, &token, nil); err != nil {
		t.Fatal(err)
	}
	message := Message{Text: "hello <b>", Reason: "why"}

	f.deliverOne(ctx, channelTelegram, message)
	got := received()
	if len(got) != 3 || !strings.HasPrefix(got[2], "POST /bot"+testToken+"/sendMessage ") || !strings.Contains(got[2], `"chat_id":"42"`) || !strings.Contains(got[2], `Reason: why`) {
		t.Fatalf("requests = %q", got)
	}
	if last := f.View().LastDelivery[channelTelegram]; !last.OK {
		t.Fatalf("last delivery = %+v", last)
	}

	reset(400) // wrong settings: trying again does not help
	f.deliverOne(ctx, channelTelegram, message)
	if last := f.View().LastDelivery[channelTelegram]; len(received()) != 1 || last.OK || last.Error != "status 400: Bad Request: chat not found" {
		t.Fatalf("requests = %d, last delivery = %+v", len(received()), last)
	}

	settings.Webhook.Enabled = true
	hook := server.URL + "/SECRET"
	if err := f.Update(ctx, settings, nil, &hook); err != nil {
		t.Fatal(err)
	}
	reset(302)
	f.deliverOne(ctx, channelWebhook, message)
	if last := f.View().LastDelivery[channelWebhook]; len(received()) != 1 || last.OK || !strings.Contains(last.Error, "redirects") {
		t.Fatalf("requests = %q, last delivery = %+v", received(), last)
	}
	// Go rejects this address with an error that includes it.
	mu.Lock()
	location = "https://hooks.example.com/SECRET/%zz"
	mu.Unlock()
	reset(302, 302, 302, 302)
	f.deliverOne(ctx, channelWebhook, message)
	if last := f.View().LastDelivery[channelWebhook]; last.Error != "the server sent no valid answer" {
		t.Fatalf("last delivery = %+v", last)
	}
	reset()
	results, err := f.Test(ctx)
	if err != nil || !results[channelTelegram].OK || !results[channelWebhook].OK {
		t.Fatalf("Test() = %+v, %v", results, err)
	}

	server.Close()
	f.deliverOne(ctx, channelTelegram, message)
	f.deliverOne(ctx, channelWebhook, message)
	raw, _ := json.Marshal(f.View())
	for _, text := range []string{string(raw), f.logs.String()} {
		if strings.Contains(text, "SECRET") {
			t.Fatalf("a secret leaked: %s", text)
		}
	}
	if last := f.View().LastDelivery[channelWebhook]; last.OK || last.Error == "" {
		t.Fatalf("last delivery = %+v", last)
	}
}

func TestStartDeliversEarlierMessagesAndStops(t *testing.T) {
	got := make(chan Message, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message Message
		_ = json.NewDecoder(r.Body).Decode(&message)
		got <- message
	}))
	t.Cleanup(server.Close)
	f := newFixture(t)
	f.opts.Now = nil
	f.reload(t)
	f.enableWebhook(t, server.URL)
	f.InstanceCrashed(1, false) // while the instances are started, before Start
	f.Start(context.Background())
	select {
	case message := <-got:
		if message.Event != "instance.down" || message.Instance.Key != "K1" || message.Time.IsZero() {
			t.Fatalf("message = %+v", message)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message arrived")
	}
	f.Stop()
	f.Stop()
}
