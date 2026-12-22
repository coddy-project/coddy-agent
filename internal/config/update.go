package config

// UpdateConfig is the YAML update section (key update): how this process
// learns about newer releases. `coddy update` always works by hand.
type UpdateConfig struct {
	// Check turns the background release check on: the process asks GitHub
	// Releases for a newer version at start and then periodically. Nil means
	// on; false stops every automatic request, which an air-gapped host needs.
	Check *bool `yaml:"check"`
}

// ChecksEnabled reports whether the process checks for newer releases in the
// background. A config built without the key counts as enabled.
func (u UpdateConfig) ChecksEnabled() bool {
	return u.Check == nil || *u.Check
}

// UpdateChecksEnabled reports whether this process runs background release
// checks. `coddy update` and `coddy update --check` work either way.
func (c *Config) UpdateChecksEnabled() bool {
	return c.Update.ChecksEnabled()
}
