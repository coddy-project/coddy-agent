package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestPiACPUsageSourceOnlyMatchesPiACP(t *testing.T) {
	pi := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{Command: "/opt/bin/pi-acp"}}
	if !PiACPUsageSource(pi) {
		t.Fatal("pi-acp is a usage source")
	}
	exe := pi
	exe.ACP = &config.ACPProviderConfig{Command: `C:\Tools\pi-acp.exe`}
	if !PiACPUsageSource(exe) {
		t.Fatal("pi-acp.exe is a usage source")
	}
	for _, row := range []config.ProviderConfig{
		{Type: "acp", ACP: &config.ACPProviderConfig{Command: "agy", Args: []string{"acp"}}},
		{Type: "acp", ACP: &config.ACPProviderConfig{Command: "claude-agent-acp"}},
		{Type: "openai", ACP: &config.ACPProviderConfig{Command: "pi-acp"}},
		{Type: "acp"},
	} {
		if PiACPUsageSource(row) {
			t.Fatalf("%+v must not be a Pi quota source", row)
		}
	}
}

func TestPiACPUsageFingerprintIgnoresTheBearer(t *testing.T) {
	row := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{
		Command: "/opt/pi-acp",
		Env:     map[string]string{"PI_ACP_PI_COMMAND": "/opt/pi"},
	}}
	if PiACPUsageFingerprint(row) != PiACPUsageFingerprint(row) {
		t.Fatal("fingerprint must be stable")
	}
	moved := row
	moved.ACP = &config.ACPProviderConfig{Command: "/opt/pi-acp", Env: map[string]string{"PI_ACP_PI_COMMAND": "/other/pi"}}
	if PiACPUsageFingerprint(row) == PiACPUsageFingerprint(moved) {
		t.Fatal("PI_ACP_PI_COMMAND is part of the fingerprint")
	}
}

func TestParseGoogleAIUltraUsage(t *testing.T) {
	got, err := parseGoogleAIUltraUsage([]byte(`{"remainingPercentage":0,"resetTime":"2027-01-01T08:00:00Z","modelUsages":[{"model":"gemini-4-neon","usedPercentage":99.7}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.RemainingPercent != 0 || !got.ResetAt.Equal(time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("exhausted quota: %+v", got)
	}
	partial, err := parseGoogleAIUltraUsage([]byte(`{"remainingPercentage":37.5}`))
	if err != nil || partial.RemainingPercent != 37.5 || !partial.ResetAt.IsZero() {
		t.Fatalf("partial: %+v err=%v", partial, err)
	}
	if _, err := parseGoogleAIUltraUsage([]byte(`{"resetTime":"2027-01-01T08:00:00Z"}`)); err == nil || !strings.Contains(err.Error(), "remainingPercentage") {
		t.Fatalf("missing remaining must fail, got %v", err)
	}
}

func TestFetchGoogleAIUltraUsageDoesNotLeakTheBearer(t *testing.T) {
	const token = "ya29.secret-bearer"
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"` + token + `"}`))
	}))
	defer unauthorized.Close()
	_, err := fetchGoogleAIUltraUsage(context.Background(), unauthorized.URL, token)
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnauthorized) || strings.Contains(err.Error(), token) {
		t.Fatalf("unauthorized error leaked or lost its kind: %v", err)
	}

	followed := 0
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed++
		w.WriteHeader(http.StatusOK)
	}))
	defer next.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, next.URL, http.StatusFound)
	}))
	defer redirect.Close()
	_, err = fetchGoogleAIUltraUsage(context.Background(), redirect.URL, token)
	var usageErr *ProviderUsageError
	if !errors.As(err, &usageErr) || usageErr.Status != http.StatusFound || usageErr.Kind != ProviderUsageUnavailable {
		t.Fatalf("redirect: %v", err)
	}
	if followed != 0 {
		t.Fatalf("redirect was followed %d times", followed)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("redirect error contains the bearer: %v", err)
	}
}

func TestReadPiUltraBearerDropsCommandOutput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pi")
	script := "#!/bin/sh\nprintf '%s\\n' 'ya29.from-stdout'\nexit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := readPiUltraBearer(context.Background(), path)
	if err == nil || strings.Contains(err.Error(), "ya29.from-stdout") || !strings.Contains(err.Error(), ProviderUsageUnauthorized) {
		t.Fatalf("failed pi auth: %v", err)
	}

	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' 'ya29.ready-bearer'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	token, err := readPiUltraBearer(context.Background(), path)
	if err != nil || token != "ya29.ready-bearer" {
		t.Fatalf("token=%q err=%v", token, err)
	}
}

func TestPiBinaryPrefersTheRowCommand(t *testing.T) {
	dir := t.TempDir()
	sibling := filepath.Join(dir, "pi")
	if err := os.WriteFile(sibling, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	row := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{Command: filepath.Join(dir, "pi-acp")}}
	got, err := piBinary(row)
	if err != nil || got != sibling {
		t.Fatalf("sibling pi: got %q err %v", got, err)
	}
	row.ACP.Env = map[string]string{piACPPiCommandEnv: "/configured/pi"}
	got, err = piBinary(row)
	if err != nil || got != "/configured/pi" {
		t.Fatalf("env pi: got %q err %v", got, err)
	}
}
