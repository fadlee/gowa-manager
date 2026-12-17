package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/fadlee/gowa-manager/internal/analytics"
	"github.com/fadlee/gowa-manager/internal/instances"
	"github.com/fadlee/gowa-manager/internal/users"
)

type fakeAnalytics struct {
	settings  analytics.Settings
	rangeKey  string
	historyID int64
}

func (f *fakeAnalytics) Settings() analytics.Settings { return f.settings }

func (f *fakeAnalytics) UpdateSettings(_ context.Context, s analytics.Settings) (analytics.Settings, error) {
	if err := s.Validate(); err != nil {
		return analytics.Settings{}, err
	}
	f.settings = s
	return s, nil
}

func (f *fakeAnalytics) History(_ context.Context, id int64, rangeKey string) (analytics.History, error) {
	if rangeKey != "1h" && rangeKey != "24h" {
		return analytics.History{}, analytics.ErrInvalidRange
	}
	f.historyID, f.rangeKey = id, rangeKey
	return analytics.History{Range: rangeKey, Resolution: "raw", Points: []analytics.Point{}}, nil
}

func TestAnalyticsSettingsRoutes(t *testing.T) {
	svc := newTestUsers(t, "admin", "password123")
	if _, err := svc.Create(context.Background(), "bob", "password123", users.RoleUser); err != nil {
		t.Fatal(err)
	}
	fake := &fakeAnalytics{settings: analytics.DefaultSettings()}
	handler := New(Dependencies{Users: svc, Instances: &fakeInstanceService{}, Analytics: fake})
	admin := withHeader("Authorization", authHeader("admin", "password123"))
	bob := withHeader("Authorization", authHeader("bob", "password123"))

	assertStatus(t, doJSON(t, handler, http.MethodGet, "/api/system/analytics/settings", ""), http.StatusUnauthorized)
	assertBodyFields(t, doJSON(t, handler, http.MethodGet, "/api/system/analytics/settings", "", bob), map[string]any{"enabled": true, "sampleIntervalSeconds": float64(30)})

	body := `{"enabled":false,"sampleIntervalSeconds":60,"rawRetentionHours":12,"rollupRetentionDays":7}`
	assertStatus(t, doJSON(t, handler, http.MethodPut, "/api/system/analytics/settings", body, bob), http.StatusForbidden)
	assertBodyFields(t, doJSON(t, handler, http.MethodPut, "/api/system/analytics/settings", body, admin), map[string]any{"enabled": false, "sampleIntervalSeconds": float64(60)})
	if fake.settings.RawRetentionHours != 12 {
		t.Fatalf("settings not saved: %+v", fake.settings)
	}

	bad := `{"enabled":true,"sampleIntervalSeconds":1,"rawRetentionHours":12,"rollupRetentionDays":7}`
	assertStatus(t, doJSON(t, handler, http.MethodPut, "/api/system/analytics/settings", bad, admin), http.StatusBadRequest)
}

func TestInstanceResourceHistoryRoute(t *testing.T) {
	fake := &fakeAnalytics{settings: analytics.DefaultSettings()}
	handler := New(Dependencies{Instances: newFakeInstanceService(instances.Instance{ID: 7}), Analytics: fake})

	rec := doJSON(t, handler, http.MethodGet, "/api/instances/7/resource-history", "")
	assertBodyFields(t, rec, map[string]any{"range": "24h", "resolution": "raw"})
	if fake.historyID != 7 {
		t.Fatalf("history id = %d, want 7", fake.historyID)
	}
	assertStatus(t, doJSON(t, handler, http.MethodGet, "/api/instances/7/resource-history?range=1y", ""), http.StatusBadRequest)
	assertStatus(t, doJSON(t, handler, http.MethodPost, "/api/instances/7/resource-history", ""), http.StatusMethodNotAllowed)

	missing := New(Dependencies{Instances: &fakeInstanceService{err: instances.ErrNotFound}, Analytics: fake})
	assertStatus(t, doJSON(t, missing, http.MethodGet, "/api/instances/9/resource-history", ""), http.StatusNotFound)
}
