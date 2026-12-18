package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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
	proxied := row
	proxied.Proxy = "none"
	if PiACPUsageFingerprint(row) == PiACPUsageFingerprint(proxied) {
		t.Fatal("proxy is part of the fingerprint")
	}
	profile := row
	profile.ACP = &config.ACPProviderConfig{Command: "/opt/pi-acp", Env: map[string]string{
		"PI_ACP_PI_COMMAND":   "/opt/pi",
		"PI_CODING_AGENT_DIR": "/other-profile",
	}}
	if PiACPUsageFingerprint(row) == PiACPUsageFingerprint(profile) {
		t.Fatal("acp.env is part of the fingerprint")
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
	_, err := fetchGoogleAIUltraUsage(context.Background(), unauthorized.URL, token, "none")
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
	_, err = fetchGoogleAIUltraUsage(context.Background(), redirect.URL, token, "none")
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
	failed := writePiStub(t, "ya29.from-stdout", 1)
	_, err := readPiUltraBearer(context.Background(), failed, nil)
	if err == nil || strings.Contains(err.Error(), "ya29.from-stdout") || !strings.Contains(err.Error(), ProviderUsageUnauthorized) {
		t.Fatalf("failed pi auth: %v", err)
	}

	ready := writePiStub(t, "ya29.ready-bearer", 0)
	token, err := readPiUltraBearer(context.Background(), ready, nil)
	if err != nil || token != "ya29.ready-bearer" {
		t.Fatalf("token=%q err=%v", token, err)
	}
}

func TestReadPiUltraBearerStartFailureIsUnavailable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-pi")
	_, err := readPiUltraBearer(context.Background(), missing, nil)
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnavailable) || strings.Contains(err.Error(), "missing-pi") {
		t.Fatalf("start failure: %v", err)
	}
}

func TestPiBinaryPrefersTheRowCommand(t *testing.T) {
	dir := t.TempDir()
	sibling := filepath.Join(dir, piSiblingNames()[0])
	if err := os.WriteFile(sibling, []byte("pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	row := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{Command: filepath.Join(dir, "pi-acp")}}
	got, err := piBinary(row)
	if err != nil || got != sibling {
		t.Fatalf("sibling pi: got %q err %v", got, err)
	}
	row.ACP.Env = map[string]string{piACPPiCommandEnv: "~/configured/pi"}
	got, err = piBinary(row)
	if err != nil || got != expandLeadingHome("~/configured/pi") {
		t.Fatalf("env pi: got %q err %v", got, err)
	}
}

func TestFetchGoogleAIUltraUsageUsesTheRowProxy(t *testing.T) {
	const token = "ya29.secret-bearer"
	var gotAuth string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.Host != "quota.invalid" && r.URL.Host != "quota.invalid" {
			t.Errorf("proxy saw host %q url %q", r.Host, r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"remainingPercentage":12.5,"resetTime":"2027-01-01T08:00:00Z"}`))
	}))
	defer proxy.Close()
	got, err := fetchGoogleAIUltraUsage(context.Background(), "http://quota.invalid/quota", token, proxy.URL)
	if err != nil || got == nil || got.RemainingPercent != 12.5 {
		t.Fatalf("proxy read: %+v err=%v", got, err)
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("proxy authorization = %q", gotAuth)
	}
}

func TestGoogleAIUltraUsageRejectsABadProxyBeforeReadingTheBearer(t *testing.T) {
	called := false
	restore := SetPiUltraUsageTestHooks(func(context.Context, string) (string, error) {
		called = true
		return "ya29.secret-bearer", nil
	}, "http://127.0.0.1:0")
	defer restore()
	_, err := GoogleAIUltraUsageForProvider(context.Background(), config.ProviderConfig{
		Type: "acp", Proxy: "://bad",
		ACP: &config.ACPProviderConfig{Command: "pi-acp"},
	})
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnavailable) || strings.Contains(err.Error(), "://bad") || called {
		t.Fatalf("bad proxy err=%v called=%v", err, called)
	}
}

func writePiStub(t *testing.T, token string, exitCode int) string {
	t.Helper()
	dir := t.TempDir()
	var name, body string
	if runtime.GOOS == "windows" {
		name = "pi.cmd"
		body = "@echo off\r\necho " + token + "\r\n"
		if exitCode != 0 {
			body += "exit /b " + strconv.Itoa(exitCode) + "\r\n"
		}
	} else {
		name = "pi"
		body = "#!/bin/sh\nprintf '%s\\n' '" + token + "'\nexit " + strconv.Itoa(exitCode) + "\n"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
