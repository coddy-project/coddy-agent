package config

// ExtensionsConfig declares operator-approved extension packages. A path is
// approved as bytes at load time; an existing different digest is never
// replaced automatically.
type ExtensionsConfig struct {
	Packages []ExtensionPackageConfig `yaml:"packages,omitempty" json:"packages,omitempty"`
}

type ExtensionPackageConfig struct {
	Path    string `yaml:"path" json:"path"`
	Enabled *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
}

func (p ExtensionPackageConfig) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

func cloneExtensionPackages(packages []ExtensionPackageConfig) []ExtensionPackageConfig {
	out := make([]ExtensionPackageConfig, len(packages))
	copy(out, packages)
	for index := range out {
		out[index].Enabled = cloneBoolPtr(out[index].Enabled)
	}
	return out
}
