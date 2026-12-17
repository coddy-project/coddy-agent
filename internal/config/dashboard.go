package config

import "fmt"

// DefaultDashboardIdleWindowHours is the idle window a config that names none gets.
const DefaultDashboardIdleWindowHours = 24

// MaxDashboardIdleWindowHours bounds the idle window so its duration cannot
// overflow time.Duration. One year is far beyond any useful board window.
const MaxDashboardIdleWindowHours = 24 * 365

// Dashboard is the YAML dashboard section (key dashboard): the session
// dashboard of the web UI.
type Dashboard struct {
	ShowProviderLimits     *bool `yaml:"show_provider_limits"`
	RefreshIntervalSeconds int   `yaml:"refresh_interval_seconds"`
	// Enable shows the Dashboard screen in the web UI. Nil means on, as a
	// fresh install has it; the HTTP endpoint answers either way.
	Enable *bool `yaml:"enable"`
	// IdleWindowHours is how long a finished session stays in the done column.
	// Zero or negative means the default of 24 hours.
	IdleWindowHours int `yaml:"idle_window_hours"`
}

// ApplyDefaults fills the fields the operator left unset.
func (d *Dashboard) ApplyDefaults() {
	if d.Enable == nil {
		on := true
		d.Enable = &on
	}
	if d.ShowProviderLimits == nil {
		on := true
		d.ShowProviderLimits = &on
	}
	if d.RefreshIntervalSeconds == 0 {
		d.RefreshIntervalSeconds = 10
	}
	if d.IdleWindowHours <= 0 {
		d.IdleWindowHours = DefaultDashboardIdleWindowHours
	}
}

// Validate checks bounds after defaults.
func (d Dashboard) Validate() error {
	if d.IdleWindowHours > MaxDashboardIdleWindowHours {
		return fmt.Errorf("idle_window_hours must be at most %d hours", MaxDashboardIdleWindowHours)
	}
	if d.RefreshIntervalSeconds != 0 && (d.RefreshIntervalSeconds < 5 || d.RefreshIntervalSeconds > 3600) {
		return fmt.Errorf("refresh_interval_seconds must be between 5 and 3600 seconds, or 0 for the default")
	}
	return nil
}

// IsEnabled reports whether the web UI shows the dashboard. A config built
// without ApplyDefaults counts as enabled.
func (d Dashboard) IsEnabled() bool {
	return d.Enable == nil || *d.Enable
}
