package maintenance

import (
	"context"
	"errors"
	"testing"

	"github.com/fadlee/gowa-manager/internal/database"
)

func TestStorePersistsSettings(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store, err := NewStore(ctx, db.SQL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Settings(); got != DefaultSettings() {
		t.Fatalf("initial settings = %+v, want defaults", got)
	}
	want := Settings{AutoUpdateEnabled: false, MediaCleanupEnabled: true, MediaRetentionDays: 14}
	if _, err := store.UpdateSettings(ctx, want); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateSettings(ctx, Settings{MediaRetentionDays: -1}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("negative retention error = %v, want ErrInvalidSettings", err)
	}
	reloaded, err := NewStore(ctx, db.SQL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Settings(); got != want {
		t.Fatalf("reloaded settings = %+v, want %+v", got, want)
	}
}

func TestStoreFallsBackToDefaultsOnInvalidRow(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SQL.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)`, settingsKey, `{"mediaRetentionDays":9999}`); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(ctx, db.SQL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Settings(); got != DefaultSettings() {
		t.Fatalf("settings = %+v, want defaults", got)
	}
}
