package config

import (
	"fmt"

	"github.com/EvilFreelancer/coddy-agent/sdk/providertransport"
)

// CheckProviderRoute validates an edited or unsaved provider before the SDK
// can incorporate the base URL into a diagnostic. Generated requests and
// inherited proxies are checked again at dispatch.
func CheckProviderRoute(kind, base, proxy string) error {
	if !providertransport.Enabled() || kind == "acp" || kind == CursorProviderType {
		return nil
	}
	_, via, err := ParseProxySetting(proxy)
	if err != nil {
		return providertransport.ErrProxy
	}
	return providertransport.CheckBase(base, via)
}

// CheckProviderRoutes validates a candidate edit. Keep the initial load
// editable: treating an older installation's file as corrupt could restore
// a backup or leave the host without Settings.
func (c *Config) CheckProviderRoutes() error {
	if !providertransport.Enabled() {
		return nil
	}
	for i := range c.Providers {
		p := &c.Providers[i]
		if err := CheckProviderRoute(p.Type, p.APIBase, p.Proxy); err != nil {
			return fmt.Errorf("providers[%s]: %w", p.Name, err)
		}
	}
	return nil
}

// Parsing alone also serves login enrollment and backup-code consumption.
// Only a candidate configuration edit must pass the host's route check.
func parseConfigEdit(data []byte, paths Paths) (*Config, error) {
	cfg, err := ParseConfigYAML(data, paths)
	if err != nil {
		return nil, err
	}
	return cfg, cfg.CheckProviderRoutes()
}
