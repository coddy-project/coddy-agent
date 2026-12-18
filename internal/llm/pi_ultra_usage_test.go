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
	cmdShim := pi
	cmdShim.ACP = &config.ACPProviderConfig{Command: `C:\Users\alice\AppData\Roaming\npm\pi-acp.cmd`}
	if !PiACPUsageSource(cmdShim) {
		t.Fatal("pi-acp.cmd is a usage source")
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
	first := PiACPUsageFingerprint(row)
	again := PiACPUsageFingerprint(row)
	if first != again {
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

func TestReadPiUltraBearerRejectsDirtyOutput(t *testing.T) {
	empty := writePiStub(t, "", 0)
	_, err := readPiUltraBearer(context.Background(), empty, nil)
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnauthorized) {
		t.Fatalf("empty: %v", err)
	}

	for _, token := range []string{"Refreshing...\rnot-ready", "ya29.a\vb", "ya29.a\fb", "ya29.a\u00a0b", "ya29.a\x7fb", "ya29.a\x01b"} {
		if !piBearerRejected(token) {
			t.Fatalf("accepted %q", token)
		}
	}
	if piBearerRejected("ya29.ready-bearer") {
		t.Fatal("clean token rejected")
	}
	scriptName, scriptBody := dirtyPiBearerScript()
	dirty := writePiScript(t, scriptName, scriptBody)
	_, err = readPiUltraBearer(context.Background(), dirty, nil)
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnauthorized) || strings.Contains(err.Error(), "not-ready") || strings.Contains(err.Error(), "Refreshing") {
		t.Fatalf("internal cr: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = readPiUltraBearer(ctx, writePiStub(t, "ya29.ready-bearer", 0), nil)
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnavailable) || !strings.Contains(err.Error(), "pi auth timed out") || strings.Contains(err.Error(), "ya29") {
		t.Fatalf("cancel: %v", err)
	}
}

func dirtyPiBearerScript() (name, body string) {
	if runtime.GOOS == "windows" {
		return "pi.cmd", "@echo off\r\npowershell -NoProfile -Command \"[Console]::Out.Write(('Refreshing...' + [char]13 + 'not-ready' + [char]10))\"\r\n"
	}
	return "pi", "#!/bin/sh\nprintf 'Refreshing...\\rnot-ready\\n'\n"
}

func writePiScript(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadPiUltraBearerStartFailureIsUnavailable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-pi")
	_, err := readPiUltraBearer(context.Background(), missing, nil)
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnavailable) || strings.Contains(err.Error(), "missing-pi") {
		t.Fatalf("start failure: %v", err)
	}
}

func TestPiSiblingPathKeepsARelativeDirectory(t *testing.T) {
	sep := string(filepath.Separator)
	name := "pi"
	if runtime.GOOS == "windows" {
		name = "pi.exe"
	}
	got := piSiblingPath("."+sep+"pi-acp", name)
	if want := "." + sep + name; got != want {
		t.Fatalf("dot sibling: got %q want %q", got, want)
	}
	got = piSiblingPath("."+sep+"."+sep+"pi-acp", name)
	if want := "." + sep + name; got != want {
		t.Fatalf("cleaned dot sibling: got %q want %q", got, want)
	}
	got = piSiblingPath("tools"+sep+"pi-acp", name)
	if want := "tools" + sep + name; got != want {
		t.Fatalf("nested sibling: got %q want %q", got, want)
	}
}

func TestPiBinaryPrefersTheRowCommand(t *testing.T) {
	dir := t.TempDir()
	name := "pi"
	if runtime.GOOS == "windows" {
		name = "pi.exe"
	}
	sibling := filepath.Join(dir, name)
	if err := os.WriteFile(sibling, []byte("pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	row := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{Command: filepath.Join(dir, "pi-acp")}}
	got, err := piBinary(row)
	if err != nil || got != sibling {
		t.Fatalf("sibling pi: got %q err %v", got, err)
	}
	if runtime.GOOS == "windows" {
		if err := os.Remove(sibling); err != nil {
			t.Fatal(err)
		}
		cmdShim := filepath.Join(dir, "pi.cmd")
		if err := os.WriteFile(cmdShim, []byte("pi"), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err = piBinary(row)
		if err != nil || got != cmdShim {
			t.Fatalf("sibling pi.cmd: got %q err %v", got, err)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "configured", "pi")
	row.ACP.Env = map[string]string{piACPPiCommandEnv: "~/configured/pi"}
	got, err = piBinary(row)
	if err != nil || got != want {
		t.Fatalf("env pi: got %q want %q err %v", got, want, err)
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
		ACP: &config.ACPProviderConfig{
			Command: "pi-acp",
			Env:     map[string]string{piACPPiCommandEnv: "/opt/pi/pi"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid proxy configuration") || strings.Contains(err.Error(), "://bad") || called {
		t.Fatalf("bad proxy err=%v called=%v", err, called)
	}
}

func TestPiAuthEnvFollowsTheRowProxyAndExpandsHome(t *testing.T) {
	proxyVars := [][2]string{
		{"HTTPS_PROXY", "http://env-proxy.example"},
		{"https_proxy", "http://env-proxy.example"},
		{"HTTP_PROXY", "http://env-proxy.example"},
		{"http_proxy", "http://env-proxy.example"},
		{"ALL_PROXY", "http://env-all.example"},
		{"all_proxy", "http://env-all.example"},
		{"NO_PROXY", "*"},
		{"no_proxy", "*"},
	}
	for _, kv := range proxyVars {
		t.Setenv(kv[0], kv[1])
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, "pi-profile")
	row := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{Env: map[string]string{
		"PI_CODING_AGENT_DIR": "~/pi-profile",
		"Z_LAST":              "kept",
	}}}

	inherited, err := piAuthEnv(row)
	if err != nil {
		t.Fatal(err)
	}
	requireEnv(t, inherited, "HTTPS_PROXY", "http://env-proxy.example")
	requireEnv(t, inherited, "ALL_PROXY", "http://env-all.example")
	requireEnv(t, inherited, "NO_PROXY", "*")
	requireEnv(t, inherited, "PI_CODING_AGENT_DIR", profile)
	requireEnv(t, inherited, "Z_LAST", "kept")
	if len(inherited) < 2 {
		t.Fatal("short env")
	}
	tail := inherited[len(inherited)-2:]
	if tail[0] != "PI_CODING_AGENT_DIR="+profile || tail[1] != "Z_LAST=kept" {
		t.Fatalf("overlay order = %#v", tail)
	}

	row.Proxy = "none"
	direct, err := piAuthEnv(row)
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range proxyVars {
		requireEnvAbsent(t, direct, kv[0])
	}
	requireEnv(t, direct, "PI_CODING_AGENT_DIR", profile)

	const proxyURL = "http://row-proxy.example:8080"
	row.Proxy = proxyURL
	routed, err := piAuthEnv(row)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		requireEnv(t, routed, name, proxyURL)
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		requireEnv(t, routed, name, "localhost,127.0.0.1,::1")
	}
	requireEnvAbsent(t, routed, "ALL_PROXY")
	requireEnvAbsent(t, routed, "all_proxy")
	requireEnv(t, routed, "PI_CODING_AGENT_DIR", profile)

	row.ACP.Env["HTTPS_PROXY"] = "http://from-profile.example"
	overlaid, err := piAuthEnv(row)
	if err != nil {
		t.Fatal(err)
	}
	requireEnv(t, overlaid, "HTTPS_PROXY", "http://from-profile.example")
	requireEnv(t, overlaid, "https_proxy", proxyURL)
}

func TestReadPiUltraBearerUsesTheGivenEnv(t *testing.T) {
	dir := t.TempDir()
	var name, body string
	if runtime.GOOS == "windows" {
		name = "pi.cmd"
		body = "@echo off\r\nif not \"%PI_CODING_AGENT_DIR%\"==\"profile-dir\" exit /b 1\r\necho ya29.ready-bearer\r\n"
	} else {
		name = "pi"
		body = "#!/bin/sh\nif [ \"$PI_CODING_AGENT_DIR\" = profile-dir ]; then printf '%s\\n' 'ya29.ready-bearer'; exit 0; fi\nexit 1\n"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	token, err := readPiUltraBearer(context.Background(), path, []string{"PI_CODING_AGENT_DIR=profile-dir"})
	if err != nil || token != "ya29.ready-bearer" {
		t.Fatalf("token=%q err=%v", token, err)
	}
}

func TestReadPiUltraBearerStopsWhenStdoutStaysOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hold is a Unix grandchild on the stdout pipe")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "pi")
	body := "#!/bin/sh\nsleep 60 &\necho $! > \"$0.pid\"\nexit 0\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	pidFile := path + ".pid"
	t.Cleanup(func() { killPidFile(pidFile) })
	start := time.Now()
	_, err := readPiUltraBearer(context.Background(), path, nil)
	elapsed := time.Since(start)
	killPidFile(pidFile)
	if elapsed >= 12*time.Second {
		t.Fatalf("stdout hold waited %s", elapsed)
	}
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnavailable) || !strings.Contains(err.Error(), "pi auth timed out") {
		t.Fatalf("stdout hold: %v after %s", err, elapsed)
	}
}

func requireEnv(t *testing.T, env []string, key, want string) {
	t.Helper()
	got, ok := envValue(env, key)
	if !ok || got != want {
		t.Fatalf("%s = %q, want %q", key, got, want)
	}
}

func requireEnvAbsent(t *testing.T, env []string, key string) {
	t.Helper()
	if _, ok := envValue(env, key); ok {
		t.Fatalf("%s is still set", key)
	}
}

func envValue(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix), true
		}
	}
	return "", false
}

func killPidFile(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = proc.Kill()
}

func writePiStub(t *testing.T, token string, exitCode int) string {
	t.Helper()
	name, body := piStubScript(runtime.GOOS, token, exitCode)
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// piStubScript builds the fake pi process. An empty token on Windows must
// not use bare `echo`, which prints "ECHO is off." instead of nothing.
func piStubScript(goos, token string, exitCode int) (string, string) {
	if goos == "windows" {
		body := "@echo off\r\n"
		if token != "" {
			body += "echo " + token + "\r\n"
		}
		if exitCode != 0 {
			body += "exit /b " + strconv.Itoa(exitCode) + "\r\n"
		}
		return "pi.cmd", body
	}
	return "pi", "#!/bin/sh\nprintf '%s\\n' '" + token + "'\nexit " + strconv.Itoa(exitCode) + "\n"
}

func TestWindowsEmptyPiStubPrintsNothing(t *testing.T) {
	name, body := piStubScript("windows", "", 0)
	if name != "pi.cmd" || body != "@echo off\r\n" {
		t.Fatalf("empty windows stub: name=%q body=%q", name, body)
	}
	name, body = piStubScript("windows", "ya29.ready-bearer", 1)
	if name != "pi.cmd" || !strings.Contains(body, "echo ya29.ready-bearer\r\n") || !strings.Contains(body, "exit /b 1\r\n") {
		t.Fatalf("token windows stub: name=%q body=%q", name, body)
	}
}
