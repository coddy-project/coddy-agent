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
		{Type: "acp", ACP: &config.ACPProviderConfig{Command: "pi-acp.cmd.exe"}},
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

func TestPiUsageNeedsOneProviderWideProfile(t *testing.T) {
	for _, c := range []config.ACPProviderConfig{
		{Command: "${CWD}/pi-acp"},
		{Command: "pi-acp", CWD: "${CWD}"},
		{Command: "pi-acp", Env: map[string]string{"PI_CODING_AGENT_DIR": "${CWD}/.pi"}},
	} {
		if PiACPUsageSource(config.ProviderConfig{Type: "acp", ACP: &c}) {
			t.Errorf("workspace-dependent profile accepted: %+v", c)
		}
	}
	p := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{Command: "pi-acp"}}
	before := PiACPUsageFingerprint(p)
	p.ACP.CWD = "/another/dir"
	if PiACPUsageFingerprint(p) == before {
		t.Error("changing acp.cwd must invalidate the usage cache")
	}
}

func resolveTestPi(t *testing.T, row config.ProviderConfig) (string, error) {
	t.Helper()
	spec, err := resolveACPSpec(ProviderInput{ACP: row.ACP, ProxyURL: row.Proxy}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return piBinary(spec)
}

func TestPiBinaryUsesEffectiveEnvironment(t *testing.T) {
	local := writePiStub(t, "fixture", 0)
	other := writePiStub(t, "fixture", 0)
	t.Setenv("PATH", filepath.Dir(other))
	t.Setenv(piACPPiCommandEnv, other)
	row := config.ProviderConfig{Type: "acp", ACP: &config.ACPProviderConfig{
		Command: filepath.Join(filepath.Dir(local), "pi-acp"),
	}}
	if got, err := resolveTestPi(t, row); err != nil || got != other {
		t.Errorf("inherited override: got %q, %v; want %q", got, err, other)
	}
	row.ACP.Command = "pi-acp"
	for _, name := range []string{"", "pi"} {
		row.ACP.Env = map[string]string{piACPPiCommandEnv: name, "PATH": filepath.Dir(local)}
		if got, err := resolveTestPi(t, row); err != nil || got != local {
			t.Errorf("override %q with row PATH: got %q, %v; want %q", name, got, err, local)
		}
	}
}

func TestReadPiUltraBearerRejectsTruncation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cmd.exe limits the length of an echo command")
	}
	for _, n := range []int{piBearerOutputCap, piBearerOutputCap + 1} {
		got, err := readPiUltraBearer(t.Context(), writePiStub(t, strings.Repeat("x", n), 0), acpSpec{})
		if n == piBearerOutputCap && (err != nil || len(got) != n) {
			t.Fatalf("complete line: %d bytes, %v", len(got), err)
		}
		if n > piBearerOutputCap && (err == nil || got != "") {
			t.Fatal("accepted a truncated first line")
		}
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
	_, err := readPiUltraBearer(context.Background(), failed, acpSpec{})
	if err == nil || strings.Contains(err.Error(), "ya29.from-stdout") || !strings.Contains(err.Error(), ProviderUsageUnauthorized) {
		t.Fatalf("failed pi auth: %v", err)
	}

	ready := writePiStub(t, "ya29.ready-bearer", 0)
	token, err := readPiUltraBearer(context.Background(), ready, acpSpec{})
	if err != nil || token != "ya29.ready-bearer" {
		t.Fatalf("token=%q err=%v", token, err)
	}
}

func TestReadPiUltraBearerRejectsDirtyOutput(t *testing.T) {
	empty := writePiStub(t, "", 0)
	_, err := readPiUltraBearer(context.Background(), empty, acpSpec{})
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
	_, err = readPiUltraBearer(context.Background(), dirty, acpSpec{})
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnauthorized) || strings.Contains(err.Error(), "not-ready") || strings.Contains(err.Error(), "Refreshing") {
		t.Fatalf("internal cr: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = readPiUltraBearer(ctx, writePiStub(t, "ya29.ready-bearer", 0), acpSpec{})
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
	_, err := readPiUltraBearer(context.Background(), missing, acpSpec{})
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
	t.Setenv(piACPPiCommandEnv, "")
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
	got, err := resolveTestPi(t, row)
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
		got, err = resolveTestPi(t, row)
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
	got, err = resolveTestPi(t, row)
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
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnavailable) || strings.Contains(err.Error(), "://bad") || called {
		t.Fatalf("bad proxy err=%v called=%v", err, called)
	}
}

func TestPiUsageRunsInTheAgentEnvironment(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "profile"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	name, body := "pi", `#!/bin/sh
[ "$*" = "auth print-bearer-token --provider google-ai-ultra" ] || exit 1
[ -f "$PI_CODING_AGENT_DIR" ] && [ -z "$HTTPS_PROXY" ] || exit 1
echo fixture
`
	if runtime.GOOS == "windows" {
		name, body = "pi.cmd", `@echo off
if not "%*"=="auth print-bearer-token --provider google-ai-ultra" exit /b 1
if not exist "%PI_CODING_AGENT_DIR%" exit /b 1
if defined HTTPS_PROXY exit /b 1
echo fixture
`
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing fixture login")
		}
		_, _ = w.Write([]byte(`{"remainingPercentage":37.5}`))
	}))
	defer srv.Close()
	defer SetPiUltraUsageTestHooks(nil, srv.URL)()
	u, err := GoogleAIUltraUsageForProvider(t.Context(), config.ProviderConfig{
		Type: "acp", Proxy: "none", ACP: &config.ACPProviderConfig{
			Command: "./pi-acp", CWD: dir,
			Env: map[string]string{piACPPiCommandEnv: "", "PI_CODING_AGENT_DIR": "profile"},
		},
	})
	if err != nil || u.RemainingPercent != 37.5 {
		t.Fatalf("usage = %+v, error = %v", u, err)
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
	_, err := readPiUltraBearer(context.Background(), path, acpSpec{})
	elapsed := time.Since(start)
	killPidFile(pidFile)
	if elapsed >= 12*time.Second {
		t.Fatalf("stdout hold waited %s", elapsed)
	}
	if err == nil || !strings.Contains(err.Error(), ProviderUsageUnavailable) || !strings.Contains(err.Error(), "pi auth timed out") {
		t.Fatalf("stdout hold: %v after %s", err, elapsed)
	}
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
