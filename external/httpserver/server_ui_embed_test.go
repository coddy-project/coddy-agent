//go:build http && ui

package httpserver

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/ui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestGETUIStatic(t *testing.T) {
	cfg := &config.Config{
		Models: []config.ModelEntry{{Model: "openai/gpt-4o", MaxTokens: 100, Temperature: 0.2}},
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), "/tmp", nil)
	srv := New(cfg, mgr, slog.Default(), "/tmp")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	res, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ioReadAllClose(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d body %s", res.StatusCode, b)
	}
	if !strings.Contains(string(b), "<title>Coddy Agent</title>") {
		t.Fatal("missing UI title")
	}
	if !strings.Contains(string(b), `href="/coddy-favicon.svg?v=2"`) {
		t.Fatal("missing favicon link")
	}
}

func TestEmbeddedUIFaviconAssets(t *testing.T) {
	cfg := &config.Config{
		Agent: config.Agent{Model: "openai/gpt-4o"},
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), nil)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	for _, tc := range []struct {
		path     string
		contains string
	}{
		{"/coddy-favicon.svg?v=2", `stroke="#b59dff"`},
		{"/coddy-favicon-alert.svg?v=2", `stroke="#b59dff"`},
		{"/coddy-favicon-alert.svg", "#e0342b"},
		{"/favicon-32.png", "\x89PNG"},
		{"/favicon.ico", "\x00\x00\x01\x00"},
		{"/apple-touch-icon.png", "\x89PNG"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			res, err := http.Get(ts.URL + tc.path)
			if err != nil {
				t.Fatal(err)
			}
			b, err := ioReadAllClose(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status %d body %q", res.StatusCode, b)
			}
			if !strings.Contains(string(b), tc.contains) {
				t.Fatalf("body missing %q", tc.contains)
			}
		})
	}
}

func TestUIDisabledServesAPIOnly(t *testing.T) {
	disabled := false
	cfg := &config.Config{
		Agent:  config.Agent{Model: "openai/gpt-4o"},
		Models: []config.ModelEntry{{Model: "openai/gpt-4o", MaxTokens: 100, Temperature: 0.2}},
		UI:     config.UIConfig{Enabled: &disabled},
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), nil)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	// GET / serves the API-only notice, not the SPA, even though the UI is compiled in.
	res, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ioReadAllClose(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("ui disabled GET / status %d want 404: %s", res.StatusCode, b)
	}
	if strings.Contains(string(b), "<title>Coddy Agent</title>") {
		t.Fatal("ui disabled should not serve the SPA index")
	}
	if !strings.Contains(string(b), "ui.enable") {
		t.Fatalf("expected the UI-disabled notice, got %q", b)
	}

	// The API still works.
	mres, err := http.Get(ts.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	mb, _ := ioReadAllClose(mres.Body)
	if mres.StatusCode != http.StatusOK {
		t.Fatalf("api with ui disabled: status %d body %s", mres.StatusCode, mb)
	}
}

func TestEmbeddedUIPublicAssetsCacheControl(t *testing.T) {
	cfg := &config.Config{
		Agent: config.Agent{Model: "openai/gpt-4o"},
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), nil)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	for _, path := range []string{
		"/", "/index.html", "/app.js", "/events-worker.js", "/styles.css",
		"/coddy-favicon.svg", "/coddy-favicon-alert.svg", "/favicon-32.png", "/favicon.ico", "/apple-touch-icon.png",
		"/manifest.webmanifest", "/sw.js", "/icon-192.png", "/icon-512.png", "/icon-maskable-512.png",
	} {
		t.Run(path, func(t *testing.T) {
			res, err := http.Get(ts.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if cc := res.Header.Get("Cache-Control"); cc != "no-cache" {
				t.Fatalf("Cache-Control %q for %s, want no-cache", cc, path)
			}
		})
	}
}

// The renderers the SPA loads on demand (Mermaid, KaTeX) are content-hashed files
// under /chunks/: public like the rest of the shell, and cached for good.
func TestEmbeddedUIChunksAreImmutable(t *testing.T) {
	chunks, err := fs.Glob(ui.Assets, "chunks/*.js")
	if err != nil || len(chunks) == 0 {
		t.Fatalf("no embedded chunks (%v)", err)
	}
	cfg := &config.Config{
		Agent: config.Agent{Model: "openai/gpt-4o"},
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), nil)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	res, err := http.Get(ts.URL + "/" + chunks[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /%s: %d", chunks[0], res.StatusCode)
	}
	if cc := res.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control %q for /%s, want immutable", cc, chunks[0])
	}
}

// Every tab of one environment shares GET /coddy/events through a SharedWorker, which
// the browser loads from its own script: the file has to ship with the SPA, as
// JavaScript, public like the rest of the shell.
func TestEmbeddedUIServesEventsWorker(t *testing.T) {
	cfg := &config.Config{
		Agent: config.Agent{Model: "openai/gpt-4o"},
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), nil)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	res, err := http.Get(ts.URL + "/events-worker.js")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ioReadAllClose(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d body %q", res.StatusCode, b)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("Content-Type %q, want JavaScript", ct)
	}
	if !strings.Contains(string(b), "/coddy/events") {
		t.Fatal("events-worker.js does not read /coddy/events")
	}
}

// The browser fetches the web app manifest without credentials and registers
// the service worker before anyone signs in, so both stay public behind a
// token, like the rest of the shell (issue #508).
func TestEmbeddedUIInstallableAppIsPublic(t *testing.T) {
	_, ts := authTestServer(t, cfgWithAuth("s3cret"))
	for _, tc := range []struct{ path, contentType string }{
		{"/manifest.webmanifest", "application/manifest+json"},
		{"/sw.js", "javascript"},
		{"/icon-192.png", "image/png"},
		{"/icon-512.png", "image/png"},
		{"/icon-maskable-512.png", "image/png"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			res, err := http.Get(ts.URL + tc.path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status %d, want 200 without a token", res.StatusCode)
			}
			if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, tc.contentType) {
				t.Fatalf("Content-Type %q, want %s", ct, tc.contentType)
			}
		})
	}
}
