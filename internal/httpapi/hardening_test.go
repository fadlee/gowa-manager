package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/fadlee/gowa-manager/internal/maintenance"
	"github.com/fadlee/gowa-manager/internal/notify"
	"github.com/fadlee/gowa-manager/internal/observability"
	"github.com/fadlee/gowa-manager/internal/testutil"
	"github.com/fadlee/gowa-manager/internal/users"
	"github.com/fadlee/gowa-manager/internal/versions"
)

func TestCORSDeniesOtherOriginsByDefault(t *testing.T) {
	for name, allowed := range map[string][]string{"default": nil, "other origin allowed": {"http://localhost:5173"}} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
			req.Header.Set("Origin", "https://evil.example")
			New(Dependencies{AllowedOrigins: allowed}).ServeHTTP(rec, req)
			for _, header := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials"} {
				if got := rec.Header().Get(header); got != "" {
					t.Errorf("%s = %q, want none", header, got)
				}
			}
		})
	}
}

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("10.0.0.0/8")}
	for name, tc := range map[string]struct {
		remote  string
		forward []string
		trusted []netip.Prefix
		want    string
	}{
		"no trusted proxies ignores header":  {"127.0.0.1:1", []string{"203.0.113.9"}, nil, "127.0.0.1"},
		"untrusted peer ignores header":      {"198.51.100.7:1", []string{"203.0.113.9"}, trusted, "198.51.100.7"},
		"trusted peer":                       {"127.0.0.1:1", []string{"203.0.113.9"}, trusted, "203.0.113.9"},
		"faked entry on the left is ignored": {"127.0.0.1:1", []string{"1.2.3.4, 203.0.113.9"}, trusted, "203.0.113.9"},
		"chain of proxies":                   {"127.0.0.1:1", []string{"1.2.3.4, 203.0.113.9", "10.1.1.1"}, trusted, "203.0.113.9"},
		"garbage stops the walk":             {"127.0.0.1:1", []string{"203.0.113.9, nonsense"}, trusted, "127.0.0.1"},
		"no header":                          {"127.0.0.1:1", nil, trusted, "127.0.0.1"},
		"ipv4-mapped peer":                   {"[::ffff:127.0.0.1]:1", []string{"203.0.113.9"}, trusted, "203.0.113.9"},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remote
			for _, value := range tc.forward {
				req.Header.Add("X-Forwarded-For", value)
			}
			if got := clientIP(req, tc.trusted); got != tc.want {
				t.Fatalf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoginLimitCountsClientsBehindTrustedProxySeparately(t *testing.T) {
	handler := New(Dependencies{Users: newTestUsers(t, "admin", "password123"), TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}})
	from := func(ip string) func(*http.Request) { return withHeader("X-Forwarded-For", ip) }
	for i := 0; i < 10; i++ {
		assertStatus(t, doJSON(t, handler, http.MethodPost, "/api/auth/login", `{"username":"admin","password":"wrong"}`, from("203.0.113.1")), http.StatusUnauthorized)
	}
	good := `{"username":"admin","password":"password123"}`
	assertStatus(t, doJSON(t, handler, http.MethodPost, "/api/auth/login", good, from("203.0.113.1")), http.StatusUnauthorized)
	assertStatus(t, doJSON(t, handler, http.MethodPost, "/api/auth/login", good, from("203.0.113.2")), http.StatusOK)
}

func TestMetricsRequiresLoginAndLoopback(t *testing.T) {
	handler := New(Dependencies{Users: newTestUsers(t, "admin", "password123"), Metrics: observability.NewMetrics(true)})
	admin := withHeader("Authorization", authHeader("admin", "password123"))
	loopback := func(r *http.Request) { r.RemoteAddr = "127.0.0.1:1234" }

	assertStatus(t, doJSON(t, handler, http.MethodGet, "/metrics", "", loopback), http.StatusUnauthorized)
	assertStatus(t, doJSON(t, handler, http.MethodGet, "/metrics", "", admin), http.StatusForbidden)
	rec := doJSON(t, handler, http.MethodGet, "/metrics", "", loopback, admin)
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "gowa_goroutines") {
		t.Fatalf("body = %q, want metrics", rec.Body.String())
	}
}

func TestMaintenanceSettingsRoutes(t *testing.T) {
	svc := newTestUsers(t, "admin", "password123")
	if _, err := svc.Create(context.Background(), "bob", "password123", users.RoleUser); err != nil {
		t.Fatal(err)
	}
	db, _ := testutil.TempDB(t)
	store, err := maintenance.NewStore(context.Background(), db.SQL, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Dependencies{Users: svc, Maintenance: store})
	const path = "/api/system/maintenance/settings"
	admin := withHeader("Authorization", authHeader("admin", "password123"))
	bob := withHeader("Authorization", authHeader("bob", "password123"))

	assertStatus(t, doJSON(t, handler, http.MethodGet, path, ""), http.StatusUnauthorized)
	assertBodyFields(t, doJSON(t, handler, http.MethodGet, path, "", bob), map[string]any{"autoUpdateEnabled": true, "mediaCleanupEnabled": true, "mediaRetentionDays": float64(0)})
	body := `{"autoUpdateEnabled":false,"mediaCleanupEnabled":true,"mediaRetentionDays":7}`
	assertStatus(t, doJSON(t, handler, http.MethodPut, path, body, bob), http.StatusForbidden)
	assertBodyFields(t, doJSON(t, handler, http.MethodPut, path, body, admin), map[string]any{"autoUpdateEnabled": false, "mediaRetentionDays": float64(7)})
	assertStatus(t, doJSON(t, handler, http.MethodPut, path, `{"autoUpdateEnabled":false,"mediaCleanupEnabled":true,"mediaRetentionDays":-1}`, admin), http.StatusBadRequest)
	for _, body := range []string{`{"autoUpdateEnabled":false,"mediaCleanupEnabled":true,"mediaRetentionDays":null}`, `{"mediaRetentionDays":3}`, `null`} {
		assertStatus(t, doJSON(t, handler, http.MethodPut, path, body, admin), http.StatusBadRequest)
	}
	if got := store.Settings(); got.AutoUpdateEnabled || got.MediaRetentionDays != 7 {
		t.Fatalf("settings = %+v", got)
	}
}

func TestRemoveVersionInUseIsConflict(t *testing.T) {
	service := &fakeVersionService{err: fmt.Errorf("%w: v1.0.0", versions.ErrVersionInUse)}
	rec := serveVersionRequest(service, nil, http.MethodDelete, "/api/system/versions/v1.0.0", nil)
	assertStatus(t, rec, http.StatusConflict)
}

func TestJSONBodyIsLimited(t *testing.T) {
	body := strings.NewReader(`{"name":"` + strings.Repeat("a", maxJSONBody) + `"}`)
	var dest struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(httptest.NewRequest(http.MethodPost, "/", body), &dest); err == nil {
		t.Fatal("decodeJSON accepted an oversized body")
	}
}

func TestNotificationSettingsRoutes(t *testing.T) {
	svc := newTestUsers(t, "admin", "password123")
	if _, err := svc.Create(context.Background(), "bob", "password123", users.RoleUser); err != nil {
		t.Fatal(err)
	}
	received := make(chan string, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received <- r.URL.Path }))
	t.Cleanup(hook.Close)
	db, _ := testutil.TempDB(t)
	service, err := notify.New(context.Background(), notify.Options{DB: db.SQL})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Dependencies{Users: svc, Notifications: service})
	const path, testPath = "/api/system/notifications/settings", "/api/system/notifications/test"
	admin := withHeader("Authorization", authHeader("admin", "password123"))
	bob := withHeader("Authorization", authHeader("bob", "password123"))

	const events = `"events":{"crash":true,"down":true,"logout":false,"recovery":true}`
	body := `{"telegram":{"enabled":false,"chatId":""},"webhook":{"enabled":true,"url":"` + hook.URL + `/SECRET"},` + events + `}`
	for _, route := range [][2]string{{http.MethodGet, path}, {http.MethodPut, path}, {http.MethodPost, testPath}} {
		assertStatus(t, doJSON(t, handler, route[0], route[1], body), http.StatusUnauthorized)
		assertStatus(t, doJSON(t, handler, route[0], route[1], body, bob), http.StatusForbidden)
	}
	assertStatus(t, doJSON(t, handler, http.MethodPost, testPath, "", admin), http.StatusBadRequest) // no channel is on
	for _, bad := range []string{`{}`, `null`, `{"telegram":{"enabled":true,"chatId":""},"webhook":{"enabled":false},` + events + `}`, strings.Replace(body, `"crash":true`, `"crash":null`, 1)} {
		assertStatus(t, doJSON(t, handler, http.MethodPut, path, bad, admin), http.StatusBadRequest)
	}
	for _, rec := range []*httptest.ResponseRecorder{doJSON(t, handler, http.MethodPut, path, body, admin), doJSON(t, handler, http.MethodGet, path, "", admin)} {
		assertStatus(t, rec, http.StatusOK)
		if got := rec.Body.String(); strings.Contains(got, "SECRET") || !strings.Contains(got, `"logout":false`) || !strings.Contains(got, hook.URL+"/…") {
			t.Fatalf("body = %s", got)
		}
	}
	rec := doJSON(t, handler, http.MethodPost, testPath, "", admin)
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"webhook":{`) || !strings.Contains(rec.Body.String(), `"ok":true`) || <-received != "/SECRET" {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
