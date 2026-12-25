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
		var req maintenance.Settings
		if !decodeRequest(w, r, &req) {
			return
		}
		settings, err := store.UpdateSettings(r.Context(), req)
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
