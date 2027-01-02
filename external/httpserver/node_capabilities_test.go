//go:build http

package httpserver

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

func TestNodeCapabilities(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	cfg := &config.Config{Providers: []config.ProviderConfig{{Name: "SECRET-provider", Type: "acp", APIKey: "SECRET-key", ACP: &config.ACPProviderConfig{Command: "SECRET-program"}}}}
	ts := newStatusTestServer(t, cfg, nil)
	got, _ := readInfo(t, ts)["capabilities"].(map[string]any)
	for key, want := range map[string]string{
		"shell": "missing", "terminal": "missing", "git": "available", "gitCli": "missing", "gitHistory": "available", "worktree": "available",
		"acp": "unknown", "cursor": "missing", "pi": "missing", "providerLogin": "available", "attention": "available",
		"sessionZip": "available", "projectZip": "unsupported", "hostCredentials": "unsupported", "remoteForward": "unsupported",
	} {
		if got[key] != want {
			t.Errorf("no external programs: %s = %v, want %s", key, got[key], want)
		}
	}
	marker := filepath.Join(dir, "started")
	t.Setenv("CODDY_TEST_MARKER", marker)
	for _, name := range []string{"git", "sh", "pwsh", "cursor-agent", "pi", "SECRET-program"} {
		script := "#!/bin/sh\necho ran > \"$CODDY_TEST_MARKER\"\n"
		if runtime.GOOS == "windows" {
			name += ".cmd"
			script = "@echo ran > \"%CODDY_TEST_MARKER%\"\r\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	info := readInfo(t, ts)
	got, _ = info["capabilities"].(map[string]any)
	for _, key := range []string{"shell", "terminal", "gitCli", "gitHistory", "worktree", "cursor", "pi"} {
		if got[key] != "available" {
			t.Errorf("installed: %s = %v, want available", key, got[key])
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("discovery ran an executable: %v", err)
	}
	raw, err := json.Marshal(info)
	if err != nil || strings.Contains(string(raw), "SECRET-") || strings.Contains(string(raw), "TestNodeCapabilities") {
		t.Fatalf("info leaked a command, secret or path: %s (%v)", raw, err)
	}
}

func TestNodeCapabilitiesPolicy(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providerconsent.Install(func(r providerconsent.Recipient) bool { return r.Kind == providerconsent.HTTP }); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	ts, _ := newInfoTestServer(t, config.PermModeBypass)
	got, _ := readInfo(t, ts)["capabilities"].(map[string]any)
	for _, key := range []string{"acp", "cursor", "pi"} {
		if got[key] != "policy" {
			t.Errorf("%s = %v, want host policy even in bypass mode", key, got[key])
		}
	}
}

func TestNodeCapabilitiesCaller(t *testing.T) {
	cfg := &config.Config{HTTPServer: config.HTTPServerConfig{AuthToken: "test"}}
	cfg.Paths.Credentials = credentials.NewSession("host")
	ts := newStatusTestServer(t, cfg, nil)
	if res, raw := getStatusAtInfo(t, ts.URL, "", ts.URL); res.StatusCode != http.StatusUnauthorized || raw != nil {
		t.Fatal("anonymous caller received capabilities")
	}
	for origin, want := range map[string]string{ts.URL: "available", "https://elsewhere.test": "forbidden"} {
		res, got := getStatusAtInfo(t, ts.URL, "test", origin)
		if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" || got["remoteForward"] != want || got["hostCredentials"] != "available" {
			t.Errorf("%s: %s, cache %q, got %v, want forwarding %s", origin, res.Status, res.Header.Get("Cache-Control"), got, want)
		}
	}
}

func getStatusAtInfo(t *testing.T, base, bearer, origin string) (*http.Response, map[string]string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+"/coddy/info", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var info struct{ Capabilities map[string]string }
	if res.StatusCode == http.StatusOK {
		if err := json.NewDecoder(res.Body).Decode(&info); err != nil {
			t.Fatal(err)
		}
	}
	return res, info.Capabilities
}

func TestNodeCapabilitiesOpenAPI(t *testing.T) {
	var field any = openAPISpec()
	for _, key := range []string{"paths", "/coddy/info", "get", "responses", "200", "content", "application/json", "schema", "properties", "capabilities", "properties"} {
		obj, _ := field.(map[string]any)
		field = obj[key]
		if field == nil {
			t.Fatalf("missing %s in /coddy/info schema", key)
		}
	}
	props, _ := field.(map[string]any)
	ts, _ := newInfoTestServer(t, "")
	got, _ := readInfo(t, ts)["capabilities"].(map[string]any)
	if len(got) == 0 || len(got) != len(props) {
		t.Fatalf("info %v differs from schema %v", got, props)
	}
	for key, state := range got {
		schema, _ := props[key].(map[string]any)
		values, _ := schema["enum"].([]string)
		if !slices.Contains(values, state.(string)) {
			t.Errorf("schema for %s does not describe %v", key, state)
		}
	}
}
