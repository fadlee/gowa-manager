// Package analytics records instance resource usage (CPU, memory, disk) over
// time and answers history queries for charts. A background collector stores
// raw samples, rolls them up per hour, and prunes both by retention. Its
// settings are kept in the settings table and changed from the UI.
package analytics

import (
	"errors"
	"fmt"
)

// settingsKey is the settings-table key holding the JSON-encoded Settings.
const settingsKey = "resource_analytics"

// Bounds for each setting. The interval is capped at 5 minutes so a changed
// interval and an hourly rollup never wait long.
const (
	MinSampleIntervalSeconds = 10
	MaxSampleIntervalSeconds = 300
	MinRawRetentionHours     = 1
	MaxRawRetentionHours     = 168
	MinRollupRetentionDays   = 1
	MaxRollupRetentionDays   = 365
)

// ErrInvalidSettings wraps every settings validation failure.
var ErrInvalidSettings = errors.New("invalid analytics settings")

// Settings controls resource sampling and how long its data is kept.
type Settings struct {
	Enabled               bool `json:"enabled"`
	SampleIntervalSeconds int  `json:"sampleIntervalSeconds"`
	RawRetentionHours     int  `json:"rawRetentionHours"`
	RollupRetentionDays   int  `json:"rollupRetentionDays"`
}

// DefaultSettings is used until an admin saves settings.
func DefaultSettings() Settings {
	return Settings{Enabled: true, SampleIntervalSeconds: 30, RawRetentionHours: 24, RollupRetentionDays: 30}
}

// Validate reports the first setting outside its bounds.
func (s Settings) Validate() error {
	check := func(name string, value, min, max int) error {
		if value < min || value > max {
			return fmt.Errorf("%w: %s must be between %d and %d", ErrInvalidSettings, name, min, max)
		}
		return nil
	}
	return errors.Join(
		check("sampleIntervalSeconds", s.SampleIntervalSeconds, MinSampleIntervalSeconds, MaxSampleIntervalSeconds),
		check("rawRetentionHours", s.RawRetentionHours, MinRawRetentionHours, MaxRawRetentionHours),
		check("rollupRetentionDays", s.RollupRetentionDays, MinRollupRetentionDays, MaxRollupRetentionDays),
	)
}
