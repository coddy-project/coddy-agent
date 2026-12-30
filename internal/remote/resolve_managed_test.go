package remote

import (
	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"strings"
	"testing"
)

func TestProtectedRemoteIdentityAndURL(t *testing.T) {
	t.Setenv(TokenEnvVar, "unbound")
	cfg := &config.Config{}
	cfg.Paths.Credentials = &credentials.Host{}
	cfg.HTTPServer.Remotes = []config.HTTPRemote{{Name: "empty", URL: "https://example.test/base"}, {Name: "other", URL: "https://example.test/base", Token: "other-token"}}
	if got, err := Resolve(cfg, "empty", ""); err != nil || got.Token != "" {
		t.Fatalf("named entry borrowed token: %#v %v", got, err)
	}
	if _, err := Resolve(cfg, "https://example.test/base", ""); err == nil {
		t.Fatal("ambiguous URL accepted")
	}
	for _, raw := range []string{"http://example.test", "http://localhost", "https://example.test/a/../b", "https://example.test/a%2fb", "https://user@example.test", "https://example.test/?x=1"} {
		cfg.HTTPServer.Remotes = []config.HTTPRemote{{Name: "bad", URL: raw}}
		if _, err := Resolve(cfg, "bad", "explicit"); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestManagedURLRedactsAndAcceptsCleanPaths(t *testing.T) {
	for _, raw := range []string{"https://user:secret@example.test/base", "https://example.test/base?secret=value"} {
		_, err := (config.HTTPRemote{URL: raw}).ManagedURL()
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe error: %v", err)
		}
	}
	for _, raw := range []string{"https://example.test/a/b", "http://127.0.0.1:8080/a", "http://[::1]/a"} {
		if _, err := (config.HTTPRemote{URL: raw}).ManagedURL(); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}
