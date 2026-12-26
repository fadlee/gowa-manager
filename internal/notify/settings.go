// Package notify tells the admin about instances that need attention: it
// watches for crashes and WhatsApp logouts and sends messages to Telegram or
// a webhook.
package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Keys in the settings table.
const (
	settingsKey = "notifications"
	devicesKey  = "notifications_devices"
)

// ErrInvalidSettings wraps every settings validation failure.
var ErrInvalidSettings = errors.New("invalid notification settings")

// Settings says what to report and where to. It holds secrets: the bot token,
// and the webhook URL, which often contains one. Only View leaves the server.
type Settings struct {
	Telegram Telegram `json:"telegram"`
	Webhook  Webhook  `json:"webhook"`
	Events   Events   `json:"events"`
}

type Telegram struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"botToken"`
	ChatID   string `json:"chatId"`
}

type Webhook struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

// Events selects the kinds of messages.
type Events struct {
	Crash    bool `json:"crash"`    // crashed, restart follows
	Down     bool `json:"down"`     // stays down
	Logout   bool `json:"logout"`   // WhatsApp logged out or disconnected
	Recovery bool `json:"recovery"` // a reported problem is over
}

// DefaultSettings is used until an admin saves settings: nothing is sent.
func DefaultSettings() Settings {
	return Settings{Events: Events{Crash: true, Down: true, Logout: true, Recovery: true}}
}

var (
	botTokenPattern = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
	chatIDPattern   = regexp.MustCompile(`^(-?[0-9]+|@[A-Za-z0-9_]+)$`)
)

// Validate reports the first invalid setting. Its errors never contain values.
func (s Settings) Validate() error {
	invalid := func(message string) error { return fmt.Errorf("%w: %s", ErrInvalidSettings, message) }
	if s.Telegram.BotToken != "" && !botTokenPattern.MatchString(s.Telegram.BotToken) {
		return invalid("the bot token must look like 123456:ABC-def")
	}
	if s.Telegram.ChatID != "" && !chatIDPattern.MatchString(s.Telegram.ChatID) {
		return invalid("the chat ID must be a number or a @channel name")
	}
	if s.Telegram.Enabled && (s.Telegram.BotToken == "" || s.Telegram.ChatID == "") {
		return invalid("Telegram needs a bot token and a chat ID")
	}
	if s.Webhook.URL != "" {
		u, err := url.Parse(s.Webhook.URL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return invalid("the webhook URL must start with http:// or https://")
		}
	}
	if s.Webhook.Enabled && s.Webhook.URL == "" {
		return invalid("the webhook needs a URL")
	}
	return nil
}

func (s Settings) enabled(channel string) bool {
	if channel == channelTelegram {
		return s.Telegram.Enabled
	}
	return s.Webhook.Enabled
}

func (s Settings) anyChannel() bool { return s.Telegram.Enabled || s.Webhook.Enabled }

// View is what the API shows of the settings: secrets are cut to a hint.
type View struct {
	Telegram struct {
		Enabled      bool   `json:"enabled"`
		ChatID       string `json:"chatId"`
		BotTokenHint string `json:"botTokenHint"`
	} `json:"telegram"`
	Webhook struct {
		Enabled bool   `json:"enabled"`
		URLHint string `json:"urlHint"`
	} `json:"webhook"`
	Events Events `json:"events"`
	// LastDelivery has the latest result per channel since the manager started.
	LastDelivery map[string]Delivery `json:"lastDelivery"`
}

// View returns the current settings without secrets.
func (s *Service) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	var view View
	view.Telegram.Enabled = s.settings.Telegram.Enabled
	view.Telegram.ChatID = s.settings.Telegram.ChatID
	if bot, _, ok := strings.Cut(s.settings.Telegram.BotToken, ":"); ok {
		view.Telegram.BotTokenHint = bot + ":…"
	}
	view.Webhook.Enabled = s.settings.Webhook.Enabled
	if u, err := url.Parse(s.settings.Webhook.URL); err == nil && u.Host != "" {
		view.Webhook.URLHint = u.Scheme + "://" + u.Host + "/…"
	}
	view.Events = s.settings.Events
	view.LastDelivery = make(map[string]Delivery, len(s.last))
	for channel, delivery := range s.last {
		view.LastDelivery[channel] = delivery
	}
	return view
}

// Update validates, saves, and applies new settings. The secrets in settings
// are ignored; botToken and webhookURL replace the saved ones unless nil.
func (s *Service) Update(ctx context.Context, settings Settings, botToken, webhookURL *string) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	saved := s.current()
	settings.Telegram.BotToken, settings.Webhook.URL = saved.Telegram.BotToken, saved.Webhook.URL
	if botToken != nil {
		settings.Telegram.BotToken = strings.TrimSpace(*botToken)
	}
	if webhookURL != nil {
		settings.Webhook.URL = strings.TrimSpace(*webhookURL)
	}
	settings.Telegram.ChatID = strings.TrimSpace(settings.Telegram.ChatID)
	if err := settings.Validate(); err != nil {
		return err
	}
	if err := saveJSON(ctx, s.db, settingsKey, settings); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings = settings
	s.mu.Unlock()
	return nil
}

func (s *Service) current() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// loadJSON reads a settings-table value into dest. It reports false when there
// is none, and for a value that cannot be read.
func loadJSON(ctx context.Context, db *sql.DB, key string, dest any) (bool, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load %s: %w", key, err)
	}
	return json.Unmarshal([]byte(raw), dest) == nil, nil
}

func saveJSON(ctx context.Context, db *sql.DB, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(raw)); err != nil {
		return fmt.Errorf("save %s: %w", key, err)
	}
	return nil
}
