package dryrun

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestGrokDryRunMissingLogin(t *testing.T) {
	t.Setenv("GROK_API_KEY", "")
	t.Setenv("CODDY_GROK_AUTH_FILE", filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
	cfg := &config.Config{Providers: []config.ProviderConfig{{Name: "grok", Type: "grok", Proxy: "none"}}}
	r := &runner{req: Request{Cfg: cfg, Timeout: time.Second}, rep: &Report{}}
	checks := r.probeProvider(t.Context(), &cfg.Providers[0], nil)
	if len(checks) != 1 || checks[0].Status != StatusError || !strings.Contains(checks[0].Message, "https://cli-chat-proxy.grok.com/v1") || !strings.Contains(checks[0].Fix, "grok login") || strings.Contains(checks[0].Fix, "request went") {
		t.Fatalf("missing Grok login reported as %+v", checks)
	}
}
