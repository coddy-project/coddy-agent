package providerlogin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestKimiSubscriptionKeySourcesReadyWithoutExecutingHelper(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "executed")
	for _, tc := range []struct {
		name string
		row  config.ProviderConfig
		env  string
	}{
		{name: "key", row: config.ProviderConfig{APIKey: "fixture"}},
		{name: "helper", row: config.ProviderConfig{APIKeyCommand: "touch " + marker}},
		{name: "environment", env: "fixture"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KIMI_API_KEY", tc.env)
			tc.row.Name, tc.row.Type, tc.row.Mode = "kimi", "kimi", "subscription"
			cfg := &config.Config{Providers: []config.ProviderConfig{tc.row}}
			if !Ready(cfg) || !ProviderReady(cfg, "kimi") {
				t.Fatal("subscription provider with a key source should be ready")
			}
		})
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("readiness executed helper or could not inspect marker: %v", err)
	}
}
