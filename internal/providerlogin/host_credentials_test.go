package providerlogin

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestHostCredentialOnboarding(t *testing.T) {
	t.Setenv("WORK_API_KEY", "")
	cfg, err := config.ParseConfigYAML([]byte(`providers:
  - name: work
    type: openai
    api_key_ref: 0123456789abcdef0123456789abcdef
models:
  - model: work/demo
`), config.Paths{Credentials: credentials.New("owner", nil)})
	if err != nil {
		t.Fatal(err)
	}
	if !ProviderReady(cfg, "work") {
		t.Error("onboarding ignored a configured host reference")
	}
	t.Setenv("WORK_API_KEY", "forbidden-fallback")
	cfg.Providers[0].APIKeyRef = ""
	if ProviderReady(cfg, "work") {
		t.Error("onboarding treated environment as protected credential")
	}
}

func TestSessionCredentialRestart(t *testing.T) {
	paths := config.Paths{Credentials: credentials.NewSession("owner")}
	c, err := config.ParseConfigJSONPreservingSecrets([]byte(`{"providers":[{"name":"work","type":"openai","api_key":"synthetic-session"}],"httpserver":{"remotes":[{"name":"work","url":"https://remote.example","token":"synthetic-remote"}]}}`), paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.StageCredentials(); err != nil {
		t.Fatal(err)
	}
	yb, err := config.MarshalConfigYAMLForEdit(c, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, restart := range []bool{false, true} {
		if restart {
			paths.Credentials = credentials.NewSession("owner")
		}
		cfg, err := config.ParseConfigYAML(yb, paths)
		if err != nil {
			t.Fatal(err)
		}
		dto := config.ConfigToJSONDTO(cfg)
		if *dto.Providers[0].APIKeyConfigured == restart || *dto.HTTPServer.Remotes[0].TokenConfigured == restart || ProviderReady(cfg, "work") == restart {
			t.Errorf("wrong session credential state after restart=%v", restart)
		}
		if restart {
			if _, err := cfg.Providers[0].EffectiveAPIKeyContextErr(t.Context()); err != credentials.ErrUnavailable {
				t.Fatal("expired key did not fail closed")
			}
		}
	}
}

func TestExplicitNilHostFailsClosed(t *testing.T) {
	ctx := credentials.WithHost(t.Context(), nil)
	if credentials.FromContext(ctx) == nil {
		t.Fatal("explicitly unavailable host disabled protected mode")
	}
}
