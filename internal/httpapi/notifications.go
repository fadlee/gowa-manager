package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/fadlee/gowa-manager/internal/notify"
)

// Notifications backs the notification settings. *notify.Service satisfies it.
type Notifications interface {
	View() notify.View
	Update(ctx context.Context, settings notify.Settings, botToken, webhookURL *string) error
	Test(ctx context.Context) (map[string]notify.Delivery, error)
}

func registerNotificationRoutes(mux *http.ServeMux, notifications Notifications) {
	mux.HandleFunc("GET /api/system/notifications/settings", requireSuperadminUser(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, notifications.View())
	}))
	mux.HandleFunc("PUT /api/system/notifications/settings", requireSuperadminUser(func(w http.ResponseWriter, r *http.Request) {
		// Pointers tell a missing field from false. The secrets may be left
		// out, which keeps the saved ones.
		var req struct {
			Telegram struct {
				Enabled  *bool   `json:"enabled"`
				ChatID   *string `json:"chatId"`
				BotToken *string `json:"botToken"`
			} `json:"telegram"`
			Webhook struct {
				Enabled *bool   `json:"enabled"`
				URL     *string `json:"url"`
			} `json:"webhook"`
			Events struct {
				Crash    *bool `json:"crash"`
				Down     *bool `json:"down"`
				Logout   *bool `json:"logout"`
				Recovery *bool `json:"recovery"`
			} `json:"events"`
		}
		if !decodeRequest(w, r, &req) {
			return
		}
		e := req.Events
		if req.Telegram.Enabled == nil || req.Telegram.ChatID == nil || req.Webhook.Enabled == nil || e.Crash == nil || e.Down == nil || e.Logout == nil || e.Recovery == nil {
			writeValidation(w, "telegram.enabled, telegram.chatId, webhook.enabled and events.crash, down, logout and recovery are required")
			return
		}
		settings := notify.Settings{
			Telegram: notify.Telegram{Enabled: *req.Telegram.Enabled, ChatID: *req.Telegram.ChatID},
			Webhook:  notify.Webhook{Enabled: *req.Webhook.Enabled},
			Events:   notify.Events{Crash: *e.Crash, Down: *e.Down, Logout: *e.Logout, Recovery: *e.Recovery},
		}
		err := notifications.Update(r.Context(), settings, req.Telegram.BotToken, req.Webhook.URL)
		if errors.Is(err, notify.ErrInvalidSettings) {
			writeValidation(w, err.Error())
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "Failed to save notification settings"})
			return
		}
		writeJSON(w, http.StatusOK, notifications.View())
	}))
	mux.HandleFunc("POST /api/system/notifications/test", requireSuperadminUser(func(w http.ResponseWriter, r *http.Request) {
		results, err := notifications.Test(r.Context())
		if err != nil {
			writeValidation(w, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": results})
	}))
}
