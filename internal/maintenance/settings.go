// Package maintenance holds the admin's choices for the manager's scheduled
// jobs: automatic GOWA updates and the daily media cleanup. The settings are
// kept in the settings table and changed from the UI.
package maintenance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
)

// settingsKey is the settings-table key holding the JSON-encoded Settings.
const settingsKey = "maintenance"

// MaxMediaRetentionDays bounds MediaRetentionDays.
const MaxMediaRetentionDays = 365

// ErrInvalidSettings wraps every settings validation failure.
var ErrInvalidSettings = errors.New("invalid maintenance settings")

// Settings controls the scheduled jobs.
type Settings struct {
	// AutoUpdateEnabled installs new GOWA releases and restarts the
	// instances that follow "latest". A manual check works either way.
	AutoUpdateEnabled bool `json:"autoUpdateEnabled"`
	// MediaCleanupEnabled deletes downloaded media every day.
	MediaCleanupEnabled bool `json:"mediaCleanupEnabled"`
	// MediaRetentionDays keeps media younger than this many days. 0 deletes
	// all media at every cleanup.
	MediaRetentionDays int `json:"mediaRetentionDays"`
}

// DefaultSettings is used until an admin saves settings. It matches how the
// manager behaved before the settings existed.
func DefaultSettings() Settings {
	return Settings{AutoUpdateEnabled: true, MediaCleanupEnabled: true, MediaRetentionDays: 0}
}

// Validate reports a setting outside its bounds.
func (s Settings) Validate() error {
	if s.MediaRetentionDays < 0 || s.MediaRetentionDays > MaxMediaRetentionDays {
		return fmt.Errorf("%w: mediaRetentionDays must be between 0 and %d", ErrInvalidSettings, MaxMediaRetentionDays)
	}
	return nil
}

// Store serves the current settings and saves changes.
type Store struct {
	db *sql.DB

	mu       sync.RWMutex
	settings Settings
}

// NewStore loads the saved settings from db.
func NewStore(ctx context.Context, db *sql.DB, logger *slog.Logger) (*Store, error) {
	store := &Store{db: db, settings: DefaultSettings()}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load maintenance settings: %w", err)
	}
	settings := DefaultSettings()
	if err := json.Unmarshal([]byte(raw), &settings); err != nil || settings.Validate() != nil {
		if logger != nil {
			logger.Warn("maintenance: saved settings are invalid, using defaults")
		}
		return store, nil
	}
	store.settings = settings
	return store, nil
}

// Settings returns the current settings.
func (s *Store) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// UpdateSettings validates, saves, and applies new settings.
func (s *Store) UpdateSettings(ctx context.Context, settings Settings) (Settings, error) {
	if err := settings.Validate(); err != nil {
		return Settings{}, err
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return Settings{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, settingsKey, string(raw)); err != nil {
		return Settings{}, fmt.Errorf("save maintenance settings: %w", err)
	}
	s.settings = settings
	return settings, nil
}
