package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestKimiCredentialSummaryKeySources(t *testing.T) {
	for _, tc := range []struct{ name, key, command, env, want string }{
		{"key", "fixture", "", "", "api_key from config.yaml"},
		{"helper", "", "not-a-real-helper", "", "api_key_command"},
		{"environment", "", "", "fixture", "KIMI_API_KEY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KIMI_API_KEY", tc.env)
			p := config.ProviderConfig{Name: "kimi", Type: "kimi", APIKey: tc.key, APIKeyCommand: tc.command}
			if got := providerCredentialSummary(&config.Config{}, &p); !strings.Contains(got, tc.want) {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestKimiLogoutWithKeyDoesNotClaimCLILoginIsUsed(t *testing.T) {
	if !llm.KimiRefreshSupported() {
		t.Skip("managed Kimi credentials unavailable")
	}
	cli := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", cli)
	t.Setenv("KIMI_API_KEY", "")
	if err := os.MkdirAll(filepath.Join(cli, "credentials"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cli, "credentials", "kimi-code.json"), []byte(`{"access_token":"cli-token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	id, err := config.NewKimiIdentity()
	if err != nil {
		t.Fatal(err)
	}
	p := config.ProviderConfig{Name: "kimi", Type: "kimi", Region: "china", KimiIdentity: id, APIKey: "fixture"}
	cfg := &config.Config{Paths: config.Paths{Home: home}, Providers: []config.ProviderConfig{p}}
	store := llm.NewKimiCredentialStore(config.KimiIdentityDir(home, id))
	attempt, err := store.BeginLogin(t.Context(), "china")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CompleteLogin(t.Context(), "china", attempt, llm.KimiCredential{AccessToken: "fixture", RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var logoutErr error
	out, err := captureStdout(func() { logoutErr = providersLogout(cfg, "kimi") })
	if err != nil || logoutErr != nil {
		t.Fatalf("capture=%v logout=%v", err, logoutErr)
	}
	if strings.Contains(out, "CLI login remains active and will be used") {
		t.Fatalf("incorrect logout message: %s", out)
	}
	if !strings.Contains(out, "api_key") {
		t.Fatalf("active key not reported: %s", out)
	}
}
