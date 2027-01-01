package config

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providertransport"
)

func TestHostProviderSettings(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{AllowLoopback: true}); err != nil {
		t.Fatal(err)
	}
	paths := Paths{ConfigPath: filepath.Join(t.TempDir(), "config.yaml")}
	t.Setenv("TEST_HTTP_BASE", "http://models.invalid/v1")
	for _, row := range []string{
		"api_base: http://user:private@models.invalid/v1?q=private",
		"api_base: ${TEST_HTTP_BASE}",
		"proxy: socks5h://user:private@proxy.invalid",
		"api_base: http://127.0.0.1:8000\n    proxy: https://proxy.invalid",
	} {
		doc := []byte("providers:\n  - name: demo\n    type: openai\n    " + row + "\n")
		for _, check := range []func() error{
			func() error { _, err := applyUCICommandsToBytes(paths, doc, nil); return err },
			func() error { _, err := PrepareConfigYAMLWrite(paths, doc); return err },
		} {
			err := check()
			if err == nil || !strings.Contains(err.Error(), "HTTPS") || strings.Contains(err.Error(), "private") {
				t.Errorf("unsafe route accepted or unsafe message: %v", err)
			}
		}
	}
	if _, err := PrepareConfigYAMLWrite(paths, []byte("providers:\n  - name: demo\n    type: openai\n    api_base: https://models.invalid/v1\n    proxy: https://user:private@proxy.invalid\n")); err != nil {
		t.Fatal(err)
	}
}

func TestHostProviderWatcher(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{}); err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(watchBaseYAML, "type: openai", "type: openai\n    api_base: http://models.invalid", 1)
	w, _, live := watchFixture(t, legacy)
	// Backup-code consumption and TOTP enrollment parse an existing document
	// without editing its provider routes. A legacy row must not lock users out.
	if _, err := ParseConfigYAML([]byte(legacy), w.Paths); err != nil {
		t.Errorf("cannot round-trip existing config during authentication: %v", err)
	}
	var log strings.Builder
	w.Log = slog.New(slog.NewTextHandler(&log, nil))
	for range 2 {
		if w.Poll() {
			t.Fatal("reloaded an unsafe provider route")
		}
	}
	if strings.Count(log.String(), "HTTPS") != 1 {
		t.Errorf("expected one warning for an unchanged legacy file, got %s", log.String())
	}
	rewriteWatched(t, w, strings.Replace(legacy, "http://", "https://", 1))
	if !w.Poll() || live().Providers[0].APIBase != "https://models.invalid" {
		t.Fatal("corrected endpoint did not reload")
	}
}
