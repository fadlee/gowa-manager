package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/fadlee/gowa-manager/internal/analytics"
)

// AnalyticsService backs resource analytics: its settings and per-instance
// usage history. *analytics.Service satisfies it.
type AnalyticsService interface {
	Settings() analytics.Settings
	UpdateSettings(context.Context, analytics.Settings) (analytics.Settings, error)
	History(ctx context.Context, instanceID int64, rangeKey string) (analytics.History, error)
}

type analyticsHandler struct{ service AnalyticsService }

func registerAnalyticsRoutes(mux *http.ServeMux, service AnalyticsService) {
	h := &analyticsHandler{service: service}
	mux.HandleFunc("GET /api/system/analytics/settings", h.getSettings)
	mux.HandleFunc("PUT /api/system/analytics/settings", requireSuperadminUser(h.updateSettings))
}

func (h *analyticsHandler) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.service.Settings())
}

func (h *analyticsHandler) updateSettings(w http.ResponseWriter, r *http.Request) {
	var req analytics.Settings
	if !decodeRequest(w, r, &req) {
		return
	}
	settings, err := h.service.UpdateSettings(r.Context(), req)
	if err != nil {
		if errors.Is(err, analytics.ErrInvalidSettings) {
			writeValidation(w, err.Error())
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "Failed to save analytics settings"})
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

// requireSuperadminUser allows superadmins whether they authenticated with
// a session or an API key.
func requireSuperadminUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if p, ok := currentPrincipal(r); !ok || !p.User.IsSuperadmin() {
			writeJSON(w, http.StatusForbidden, map[string]any{"success": false, "error": "Superadmin access required"})
			return
		}
		next(w, r)
	}
}

// resourceHistory serves GET /api/instances/{id}/resource-history?range=24h.
func (h *instanceHandler) resourceHistory(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if _, err := h.service.Get(r.Context(), id); err != nil {
		h.writeError(w, err, "Failed to get instance", false)
		return
	}
	if h.analytics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"success": false, "error": "Resource analytics not available"})
		return
	}
	rangeKey := r.URL.Query().Get("range")
	if rangeKey == "" {
		rangeKey = "24h"
	}
	history, err := h.analytics.History(r.Context(), id, rangeKey)
	if err != nil {
		if errors.Is(err, analytics.ErrInvalidRange) {
			writeValidation(w, err.Error())
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "Failed to load resource history"})
		return
	}
	writeJSON(w, http.StatusOK, history)
}
