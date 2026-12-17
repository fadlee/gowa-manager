package analytics

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// maxPoints caps how many points one history response carries; samples are
// averaged into wider buckets to stay under it.
const maxPoints = 240

// ErrInvalidRange is returned for an unknown range key.
var ErrInvalidRange = errors.New("invalid range")

// ranges are the history windows the UI offers.
var ranges = map[string]time.Duration{
	"1h":  time.Hour,
	"6h":  6 * time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
}

// Point is one bucket of resource usage. Time is the bucket start in Unix
// seconds.
type Point struct {
	Time      int64    `json:"t"`
	CPUAvg    float64  `json:"cpuAvg"`
	CPUMax    float64  `json:"cpuMax"`
	MemoryAvg float64  `json:"memoryAvg"`
	MemoryMax float64  `json:"memoryMax"`
	DiskMB    *float64 `json:"diskMB,omitempty"`
	samples   int64
}

// Summary aggregates every sample in the range.
type Summary struct {
	CPUAvg    float64 `json:"cpuAvg"`
	CPUMax    float64 `json:"cpuMax"`
	MemoryAvg float64 `json:"memoryAvg"`
	MemoryMax float64 `json:"memoryMax"`
	// DiskMB is the most recent disk usage in the range.
	DiskMB  *float64 `json:"diskMB,omitempty"`
	Samples int64    `json:"samples"`
}

// History is the resource usage of one instance over a range.
type History struct {
	Range string `json:"range"`
	// Resolution is "raw" when built from raw samples and "hourly" when
	// built from hourly rollups.
	Resolution    string   `json:"resolution"`
	BucketSeconds int64    `json:"bucketSeconds"`
	From          int64    `json:"from"`
	To            int64    `json:"to"`
	Points        []Point  `json:"points"`
	Summary       *Summary `json:"summary,omitempty"`
}

// History returns the resource usage of one instance over rangeKey. Ranges
// within the raw retention use raw samples; longer ones use hourly rollups.
func (s *Service) History(ctx context.Context, instanceID int64, rangeKey string) (History, error) {
	window, ok := ranges[rangeKey]
	if !ok {
		return History{}, fmt.Errorf("%w: %q (use 1h, 6h, 24h, 7d or 30d)", ErrInvalidRange, rangeKey)
	}
	settings := s.Settings()
	to := s.now().Unix()
	from := to - int64(window/time.Second)
	out := History{Range: rangeKey, From: from, To: to, Points: []Point{}}

	var query string
	if window <= time.Duration(settings.RawRetentionHours)*time.Hour {
		out.Resolution = "raw"
		out.BucketSeconds = bucketSeconds(window, int64(settings.SampleIntervalSeconds))
		query = `SELECT ts - ts % ?1 AS bucket, AVG(cpu_percent), MAX(cpu_percent), AVG(memory_mb), MAX(memory_mb), MAX(disk_mb), COUNT(*)
FROM resource_samples WHERE instance_id = ?2 AND ts >= ?3
GROUP BY bucket ORDER BY bucket`
	} else {
		out.Resolution = "hourly"
		out.BucketSeconds = bucketSeconds(window, 3600)
		query = `SELECT hour - hour % ?1 AS bucket, SUM(cpu_avg * samples) / SUM(samples), MAX(cpu_max), SUM(memory_avg * samples) / SUM(samples), MAX(memory_max), MAX(disk_max), SUM(samples)
FROM resource_rollups_hourly WHERE instance_id = ?2 AND hour >= ?3
GROUP BY bucket ORDER BY bucket`
	}
	rows, err := s.db.QueryContext(ctx, query, out.BucketSeconds, instanceID, from)
	if err != nil {
		return History{}, fmt.Errorf("query resource history: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.Time, &p.CPUAvg, &p.CPUMax, &p.MemoryAvg, &p.MemoryMax, &p.DiskMB, &p.samples); err != nil {
			return History{}, err
		}
		out.Points = append(out.Points, p)
	}
	if err := rows.Err(); err != nil {
		return History{}, err
	}
	out.Summary = summarize(out.Points)
	return out, nil
}

// bucketSeconds is the smallest multiple of step that keeps window within
// maxPoints buckets.
func bucketSeconds(window time.Duration, step int64) int64 {
	if step <= 0 {
		step = 1
	}
	need := (int64(window/time.Second) + maxPoints - 1) / maxPoints
	if need <= step {
		return step
	}
	return (need + step - 1) / step * step
}

func summarize(points []Point) *Summary {
	if len(points) == 0 {
		return nil
	}
	var sum Summary
	var cpuTotal, memoryTotal float64
	for _, p := range points {
		cpuTotal += p.CPUAvg * float64(p.samples)
		memoryTotal += p.MemoryAvg * float64(p.samples)
		sum.Samples += p.samples
		sum.CPUMax = max(sum.CPUMax, p.CPUMax)
		sum.MemoryMax = max(sum.MemoryMax, p.MemoryMax)
		if p.DiskMB != nil {
			sum.DiskMB = p.DiskMB
		}
	}
	if sum.Samples > 0 {
		sum.CPUAvg = cpuTotal / float64(sum.Samples)
		sum.MemoryAvg = memoryTotal / float64(sum.Samples)
	}
	return &sum
}
