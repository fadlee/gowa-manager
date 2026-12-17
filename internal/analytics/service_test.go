package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fadlee/gowa-manager/internal/database"
)

type fakeSource struct{ samples []InstanceSample }

func (f *fakeSource) Samples(context.Context) ([]InstanceSample, error) { return f.samples, nil }

type fixture struct {
	svc    *Service
	db     *database.DB
	source *fakeSource
	now    time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, id := range []int64{1, 2} {
		if _, err := db.SQL.Exec(`INSERT INTO instances (id, key, name) VALUES (?, ?, ?)`, id, "k"+string(rune('0'+id)), "inst"+string(rune('0'+id))); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{db: db, source: &fakeSource{}, now: time.Unix(1_700_000_000, 0).Truncate(time.Hour)}
	f.svc, err = New(ctx, Options{DB: db.SQL, Source: f.source, Now: func() time.Time { return f.now }})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := f.db.SQL.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSettingsDefaultsPersistAndValidate(t *testing.T) {
	f := newFixture(t)
	if got := f.svc.Settings(); got != DefaultSettings() {
		t.Fatalf("settings = %+v, want defaults", got)
	}
	bad := DefaultSettings()
	bad.SampleIntervalSeconds = 5
	if _, err := f.svc.UpdateSettings(context.Background(), bad); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("err = %v, want ErrInvalidSettings", err)
	}
	want := Settings{Enabled: false, SampleIntervalSeconds: 60, RawRetentionHours: 48, RollupRetentionDays: 90}
	if _, err := f.svc.UpdateSettings(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(context.Background(), Options{DB: f.db.SQL})
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Settings(); got != want {
		t.Fatalf("reloaded settings = %+v, want %+v", got, want)
	}
}

func TestCollectSkipsDisabledAndDeletedInstances(t *testing.T) {
	f := newFixture(t)
	disk := 12.5
	f.source.samples = []InstanceSample{{InstanceID: 1, CPUPercent: 10, MemoryMB: 100, DiskMB: &disk}, {InstanceID: 99, CPUPercent: 1, MemoryMB: 1}}
	f.svc.tick(context.Background())
	if n := f.count(t, "resource_samples"); n != 1 {
		t.Fatalf("samples = %d, want 1 (unknown instance skipped)", n)
	}

	settings := DefaultSettings()
	settings.Enabled = false
	if _, err := f.svc.UpdateSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	f.svc.tick(context.Background())
	if n := f.count(t, "resource_samples"); n != 1 {
		t.Fatalf("samples = %d after disabled tick, want 1", n)
	}

	if _, err := f.db.SQL.Exec(`DELETE FROM instances WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "resource_samples"); n != 0 {
		t.Fatalf("samples = %d after instance delete, want 0", n)
	}
}

func TestMaintainRollsUpCompleteHoursAndPrunes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := f.now
	// Two samples in hour 0, one in hour 1.
	for i, at := range []time.Duration{10 * time.Minute, 20 * time.Minute, 70 * time.Minute} {
		f.now = start.Add(at)
		f.source.samples = []InstanceSample{{InstanceID: 1, CPUPercent: float64(10 * (i + 1)), MemoryMB: 100}}
		if err := f.svc.collect(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Maintenance during hour 1 rolls up hour 0 only.
	if err := f.svc.maintain(ctx, start.Add(80*time.Minute), f.svc.Settings()); err != nil {
		t.Fatal(err)
	}
	var cpuAvg, cpuMax float64
	var samples int
	if err := f.db.SQL.QueryRow(`SELECT cpu_avg, cpu_max, samples FROM resource_rollups_hourly WHERE instance_id = 1 AND hour = ?`, start.Unix()).Scan(&cpuAvg, &cpuMax, &samples); err != nil {
		t.Fatal(err)
	}
	if cpuAvg != 15 || cpuMax != 20 || samples != 2 {
		t.Fatalf("rollup = avg %v max %v samples %d, want 15/20/2", cpuAvg, cpuMax, samples)
	}
	if n := f.count(t, "resource_rollups_hourly"); n != 1 {
		t.Fatalf("rollups = %d, want 1 (current hour not rolled up)", n)
	}

	// A day later: raw samples are past the 24h retention and pruned, hour 1
	// is rolled up first, and a re-run never shrinks an existing rollup.
	later := start.Add(26 * time.Hour)
	if err := f.svc.maintain(ctx, later, f.svc.Settings()); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "resource_samples"); n != 0 {
		t.Fatalf("raw samples = %d, want 0 after retention", n)
	}
	if n := f.count(t, "resource_rollups_hourly"); n != 2 {
		t.Fatalf("rollups = %d, want 2", n)
	}

	// Past the rollup retention everything is gone.
	if err := f.svc.maintain(ctx, start.Add(31*24*time.Hour), f.svc.Settings()); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "resource_rollups_hourly"); n != 0 {
		t.Fatalf("rollups = %d, want 0 after retention", n)
	}
}

func TestHistoryUsesRawOrHourlyResolution(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := f.now
	for i := range 4 {
		f.now = start.Add(time.Duration(i) * 30 * time.Minute)
		disk := float64(i)
		f.source.samples = []InstanceSample{{InstanceID: 1, CPUPercent: float64(i * 10), MemoryMB: 200, DiskMB: &disk}}
		if err := f.svc.collect(ctx); err != nil {
			t.Fatal(err)
		}
	}
	f.now = start.Add(2*time.Hour + time.Minute)
	if err := f.svc.maintain(ctx, f.now, f.svc.Settings()); err != nil {
		t.Fatal(err)
	}

	raw, err := f.svc.History(ctx, 1, "6h")
	if err != nil {
		t.Fatal(err)
	}
	if raw.Resolution != "raw" || len(raw.Points) != 4 {
		t.Fatalf("raw history = %s with %d points, want raw with 4", raw.Resolution, len(raw.Points))
	}
	if raw.Summary == nil || raw.Summary.CPUMax != 30 || raw.Summary.CPUAvg != 15 || *raw.Summary.DiskMB != 3 {
		t.Fatalf("raw summary = %+v", raw.Summary)
	}

	hourly, err := f.svc.History(ctx, 1, "7d")
	if err != nil {
		t.Fatal(err)
	}
	if hourly.Resolution != "hourly" || len(hourly.Points) != 2 {
		t.Fatalf("hourly history = %s with %d points, want hourly with 2", hourly.Resolution, len(hourly.Points))
	}
	if hourly.Summary.CPUAvg != 15 || hourly.Summary.Samples != 4 {
		t.Fatalf("hourly summary = %+v, want weighted avg 15 over 4 samples", hourly.Summary)
	}

	if _, err := f.svc.History(ctx, 1, "2y"); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("err = %v, want ErrInvalidRange", err)
	}
	empty, err := f.svc.History(ctx, 2, "1h")
	if err != nil || len(empty.Points) != 0 || empty.Summary != nil {
		t.Fatalf("empty history = %+v, %v", empty, err)
	}
}

func TestBucketSeconds(t *testing.T) {
	cases := []struct {
		window time.Duration
		step   int64
		want   int64
	}{
		{time.Hour, 30, 30},
		{24 * time.Hour, 30, 360},
		{24 * time.Hour, 60, 360},
		{7 * 24 * time.Hour, 3600, 3600},
		{30 * 24 * time.Hour, 3600, 10800},
	}
	for _, c := range cases {
		if got := bucketSeconds(c.window, c.step); got != c.want {
			t.Errorf("bucketSeconds(%v, %d) = %d, want %d", c.window, c.step, got, c.want)
		}
	}
}

func TestStartStopIsIdempotent(t *testing.T) {
	f := newFixture(t)
	f.svc.Start(context.Background())
	f.svc.Start(context.Background())
	f.svc.Stop()
	f.svc.Stop()
}
