package providerlogin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestGrokCLIReadyOnlyForItsRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	t.Setenv("CODDY_GROK_AUTH_FILE", path)
	t.Setenv("GROK_API_KEY", "")
	t.Setenv("OTHER_API_KEY", "")
	cfg := &config.Config{Providers: []config.ProviderConfig{{Name: "grok", Type: "grok"}, {Name: "other", Type: "grok"}}}
	if Ready(cfg) {
		t.Fatal("ready before login")
	}
	if err := os.WriteFile(path, []byte(`{"work":{"key":"key","refresh_token":"refresh","expires_at":"2099-01-01T00:00:00Z","oidc_issuer":"https://auth.x.ai"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"grok", "other"} {
		want := name == "grok"
		if cfg.ProviderMayUseCLILogin(name, "grok") != want || ProviderReady(cfg, name) != want {
			t.Errorf("row %s: want CLI access and readiness %v", name, want)
		}
	}
}
