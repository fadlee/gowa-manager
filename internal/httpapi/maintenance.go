package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/fadlee/gowa-manager/internal/maintenance"
)

// MaintenanceSettings backs the settings of the scheduled jobs.
// *maintenance.Store satisfies it.
type MaintenanceSettings interface {
	Settings() maintenance.Settings
	UpdateSettings(context.Context, maintenance.Settings) (maintenance.Settings, error)
}

func registerMaintenanceRoutes(mux *http.ServeMux, store MaintenanceSettings) {
	mux.HandleFunc("GET /api/system/maintenance/settings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, store.Settings())
	})
	mux.HandleFunc("PUT /api/system/maintenance/settings", requireSuperadminUser(func(w http.ResponseWriter, r *http.Request) {
		// Pointers tell a missing or null field from false and 0. Taking it
		// for 0 would delete all media at the next cleanup.
		var req struct {
			AutoUpdateEnabled   *bool `json:"autoUpdateEnabled"`
			MediaCleanupEnabled *bool `json:"mediaCleanupEnabled"`
			MediaRetentionDays  *int  `json:"mediaRetentionDays"`
		}
		if !decodeRequest(w, r, &req) {
			return
		}
		if req.AutoUpdateEnabled == nil || req.MediaCleanupEnabled == nil || req.MediaRetentionDays == nil {
			writeValidation(w, "autoUpdateEnabled, mediaCleanupEnabled and mediaRetentionDays are required")
			return
		}
		settings, err := store.UpdateSettings(r.Context(), maintenance.Settings{AutoUpdateEnabled: *req.AutoUpdateEnabled, MediaCleanupEnabled: *req.MediaCleanupEnabled, MediaRetentionDays: *req.MediaRetentionDays})
		if errors.Is(err, maintenance.ErrInvalidSettings) {
			writeValidation(w, err.Error())
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "Failed to save maintenance settings"})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	}))
}
