package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// maintenanceInterval is how often raw samples are rolled up and both tables
// pruned.
const maintenanceInterval = time.Hour

// collectTimeout bounds one sampling pass so a stuck process query cannot
// stall the collector.
const collectTimeout = 20 * time.Second

// InstanceSample is one instance's resource usage at sampling time.
type InstanceSample struct {
	InstanceID int64
	CPUPercent float64
	MemoryMB   float64
	DiskMB     *float64
}

// Source reports the current resource usage of every running instance.
type Source interface {
	Samples(ctx context.Context) ([]InstanceSample, error)
}

// Options configures a Service. Now and Logger default to time.Now and
// slog.Default.
type Options struct {
	DB     *sql.DB
	Source Source
	Logger *slog.Logger
	Now    func() time.Time
}

// Service owns analytics settings, the background collector, and history
// queries.
type Service struct {
	db     *sql.DB
	source Source
	logger *slog.Logger
	now    func() time.Time

	mu       sync.RWMutex
	settings Settings

	wake chan struct{}

	runMu           sync.Mutex
	stop            chan struct{}
	done            chan struct{}
	lastMaintenance time.Time
}

// New loads the saved settings (or the defaults) and returns a stopped
// Service.
func New(ctx context.Context, opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, errors.New("analytics: database is required")
	}
	s := &Service{db: opts.DB, source: opts.Source, logger: opts.Logger, now: opts.Now, wake: make(chan struct{}, 1)}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.now == nil {
		s.now = time.Now
	}
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return nil, err
	}
	s.settings = settings
	return s, nil
}

func (s *Service) loadSettings(ctx context.Context) (Settings, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("load analytics settings: %w", err)
	}
	settings := DefaultSettings()
	if err := json.Unmarshal([]byte(raw), &settings); err != nil || settings.Validate() != nil {
		s.logger.Warn("analytics: saved settings are invalid, using defaults")
		return DefaultSettings(), nil
	}
	return settings, nil
}

// Settings returns the current settings.
func (s *Service) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// UpdateSettings validates, saves, and applies new settings. A running
// collector picks up a new interval at once.
func (s *Service) UpdateSettings(ctx context.Context, settings Settings) (Settings, error) {
	if err := settings.Validate(); err != nil {
		return Settings{}, err
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return Settings{}, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, settingsKey, string(raw)); err != nil {
		return Settings{}, fmt.Errorf("save analytics settings: %w", err)
	}
	s.mu.Lock()
	s.settings = settings
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return settings, nil
}

// Start runs the collector until ctx is cancelled or Stop is called. A second
// Start while running does nothing.
func (s *Service) Start(ctx context.Context) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.stop != nil {
		return
	}
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	go s.loop(ctx, s.stop, s.done)
}

// Stop halts the collector and waits for an in-flight pass to finish.
func (s *Service) Stop() {
	s.runMu.Lock()
	stop, done := s.stop, s.done
	s.stop, s.done = nil, nil
	s.runMu.Unlock()
	if stop == nil {
		return
	}
	close(stop)
	<-done
}

func (s *Service) loop(ctx context.Context, stop, done chan struct{}) {
	defer close(done)
	for {
		timer := time.NewTimer(time.Duration(s.Settings().SampleIntervalSeconds) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-stop:
			timer.Stop()
			return
		case <-s.wake:
			// Settings changed: wait again with the new interval.
			timer.Stop()
			continue
		case <-timer.C:
		}
		s.tick(ctx)
	}
}

// tick takes one sample (when enabled) and runs maintenance when due.
// Maintenance also runs while sampling is disabled, so old data still expires.
func (s *Service) tick(ctx context.Context) {
	settings := s.Settings()
	if settings.Enabled {
		if err := s.collect(ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Warn("analytics: collect samples failed", "error", err)
		}
	}
	now := s.now()
	if s.lastMaintenance.IsZero() || now.Sub(s.lastMaintenance) >= maintenanceInterval {
		if err := s.maintain(ctx, now, settings); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Warn("analytics: maintenance failed", "error", err)
			return
		}
		s.lastMaintenance = now
	}
}

func (s *Service) collect(ctx context.Context) error {
	if s.source == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	samples, err := s.source.Samples(ctx)
	if err != nil {
		return err
	}
	if len(samples) == 0 {
		return nil
	}
	ts := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The EXISTS guard skips an instance deleted since it was sampled
	// instead of failing the whole batch on the foreign key.
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO resource_samples (instance_id, ts, cpu_percent, memory_mb, disk_mb)
SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM instances WHERE id = ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, sample := range samples {
		if _, err := stmt.ExecContext(ctx, sample.InstanceID, ts, sample.CPUPercent, sample.MemoryMB, sample.DiskMB, sample.InstanceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// maintain rolls up every complete hour not yet rolled up, then prunes raw
// samples and rollups past their retention. Rolling up before pruning means
// no hour is lost, and starting after the last rolled-up hour means a
// partly pruned hour is never rolled up again with fewer samples.
func (s *Service) maintain(ctx context.Context, now time.Time, settings Settings) error {
	nowUnix := now.Unix()
	currentHour := nowUnix - nowUnix%3600
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var since int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(hour) + 3600, 0) FROM resource_rollups_hourly`).Scan(&since); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO resource_rollups_hourly
  (instance_id, hour, cpu_avg, cpu_max, memory_avg, memory_max, disk_max, samples)
SELECT instance_id, ts - ts % 3600, AVG(cpu_percent), MAX(cpu_percent), AVG(memory_mb), MAX(memory_mb), MAX(disk_mb), COUNT(*)
FROM resource_samples
WHERE ts >= ? AND ts < ?
GROUP BY instance_id, ts - ts % 3600`, since, currentHour); err != nil {
		return err
	}
	rawCutoff := nowUnix - int64(settings.RawRetentionHours)*3600
	if _, err := tx.ExecContext(ctx, `DELETE FROM resource_samples WHERE ts < ?`, rawCutoff); err != nil {
		return err
	}
	rollupCutoff := nowUnix - int64(settings.RollupRetentionDays)*86400
	if _, err := tx.ExecContext(ctx, `DELETE FROM resource_rollups_hourly WHERE hour < ?`, rollupCutoff); err != nil {
		return err
	}
	return tx.Commit()
}
