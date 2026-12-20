//go:build http && browser

package httpserver

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/external/browser/browsertest"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func browserConnectStatus(ts *httptest.Server, origin, encoding string, connection ...string) (int, error) {
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/browser/v1/connect", nil)
	if err != nil {
		return 0, err
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.Header.Set("Accept-Encoding", encoding)
	if len(connection) != 0 {
		req.Header.Set("Upgrade", "websocket")
		for _, value := range connection {
			req.Header.Add("Connection", value)
		}
		req.Header.Set("Sec-WebSocket-Version", "13")
		req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func TestBrowserConnectFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "browser-connect",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var ts *httptest.Server
			var status int
			sc.Step(`^the browser endpoint is enabled with an extension key$`, func() {
				_, ts, _ = browserAuthServer(t, true)
			})
			sc.Step(`^an extension sends a GET to /browser/v1/connect accepting gzip without a WebSocket upgrade$`, func() error {
				var err error
				status, err = browserConnectStatus(ts, "chrome-extension://coddyfortestsonly", "gzip")
				return err
			})
			sc.Step(`^a Safari web extension requests a WebSocket upgrade$`, func() error {
				var err error
				status, err = browserConnectStatus(ts, "safari-web-extension://0A1B2C3D-4E5F-4A6B-8C7D-9E0F1A2B3C4D", "identity", "Upgrade")
				return err
			})
			sc.Step(`^the server switches to WebSocket$`, func() error {
				if status != http.StatusSwitchingProtocols {
					return fmt.Errorf("got HTTP %d, want 101", status)
				}
				return nil
			})
			sc.Step(`^the server answers HTTP 400 Bad Request$`, func() error {
				if status != http.StatusBadRequest {
					return fmt.Errorf("got HTTP %d, want 400", status)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/browser_connect.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("browser connect scenarios failed")
	}
}

func TestBrowserConnectOriginAndUpgrade(t *testing.T) {
	_, ts, _ := browserAuthServer(t, true)
	const origin = "chrome-extension://coddyfortestsonly"
	for _, tc := range []struct {
		name, origin, encoding string
		connection             []string
		want                   int
	}{
		{"missing origin", "", "gzip", nil, http.StatusForbidden},
		{"Safari website", "safari-web-extension://example.org", "identity", nil, http.StatusForbidden},
		{"Safari path", "safari-web-extension://0A1B2C3D-4E5F-4A6B-8C7D-9E0F1A2B3C4D/panel.html", "identity", nil, http.StatusForbidden},
		{"Safari port", "safari-web-extension://0A1B2C3D-4E5F-4A6B-8C7D-9E0F1A2B3C4D:12345", "identity", nil, http.StatusForbidden},
		{"web origin", "https://example.org", "gzip", nil, http.StatusForbidden},
		{"plain HTTP", origin, "identity", nil, http.StatusBadRequest},
		{"Firefox", "moz-extension://coddyfortestsonly", "gzip", nil, http.StatusBadRequest},
		{"not an upgrade token", origin, "gzip", []string{"notupgrade"}, http.StatusBadRequest},
		{"WebSocket", origin, "gzip, deflate, br", []string{"keep-alive, Upgrade"}, http.StatusSwitchingProtocols},
		{"split Connection", origin, "gzip", []string{"keep-alive", "Upgrade"}, http.StatusSwitchingProtocols},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := browserConnectStatus(ts, tc.origin, tc.encoding, tc.connection...)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got HTTP %d, want %d", got, tc.want)
			}
		})
	}
}

func TestBrowserConnectOpenAPI(t *testing.T) {
	op := openAPIAuthOperation(t, "/browser/v1/connect", "get")
	if sec, ok := op["security"].([]interface{}); !ok || len(sec) != 0 {
		t.Fatal("the extension must not inherit the API's credentials")
	}
	responses, _ := op["responses"].(map[string]interface{})
	for _, code := range []string{"101", "400", "403", "404"} {
		if responses[code] == nil {
			t.Errorf("missing HTTP %s response", code)
		}
	}
}

func TestBrowserKeyDollarsAuthenticateAfterSettingsReload(t *testing.T) {
	w := &configRoundTripWorld{}
	if err := w.startSpelledGateway(t); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.srv.Drain)
	key := strings.Repeat("k", 32) + "$CODDY_BDD_LOCAL_KEY-${CODDY_BDD_LOCAL_KEY}-$$"
	if err := w.saveBrowserKey(key); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"saved", "unrelated save"} {
		t.Run(stage, func(t *testing.T) {
			if stage == "unrelated save" {
				if err := w.saveWithField("agent.max_turns", 42); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.LoadWithPaths(w.paths)
			if err != nil {
				t.Fatal(err)
			}
			srv, ts, _ := browserAuthServer(t, true)
			srv.ReplaceConfig(cfg)
			ext, err := browsertest.Connect(ts.URL, browsertest.Options{Key: key})
			if err != nil {
				t.Fatalf("the original key did not authenticate after reload: %v", err)
			}
			defer func() { _ = ext.Close() }()
			for _, wrong := range []string{
				strings.Repeat("k", 32) + "sk-local-sk-local-$",
				strings.ReplaceAll(key, "$", "$$"),
			} {
				other, err := browsertest.Connect(ts.URL, browsertest.Options{Key: wrong, ID: "browser-wrong-key"})
				if other != nil {
					_ = other.Close()
				}
				var rpcErr *browsertest.RPCError
				if !errors.As(err, &rpcErr) || rpcErr.Code != -32001 {
					t.Fatalf("a changed key must be refused as unauthorized, got %v", err)
				}
			}
		})
	}
}

// The extension reaches the HTTP server with its own key, past the token gate,
// and a new key in the settings disconnects an extension that held the old one.
func TestTheEndpointTakesTheExtensionKeyAndDropsItWhenTheKeyChanges(t *testing.T) {
	srv, ts, _ := browserAuthServer(t, true)
	if _, err := browsertest.Connect(ts.URL, browsertest.Options{Key: "web-ui-token"}); err == nil {
		t.Fatal("the HTTP API's token opened the extension's socket")
	}
	ext, err := browsertest.Connect(ts.URL, browsertest.Options{Key: browserTestKey, ID: "browser-endpoint-01"})
	if err != nil {
		t.Fatalf("the extension key did not pass the token gate: %v", err)
	}
	defer func() { _ = ext.Close() }()
	next := *srv.activeCfg()
	next.Browser.Token = strings.Repeat("n", 32)
	srv.ReplaceConfig(&next)
	select {
	case <-ext.Closed():
	case <-time.After(3 * time.Second):
		t.Fatal("an extension of the old key stayed connected")
	}
	var rpcErr *browsertest.RPCError
	if _, err := browsertest.Connect(ts.URL, browsertest.Options{Key: browserTestKey}); !errors.As(err, &rpcErr) {
		t.Fatalf("the old key: %v", err)
	}
	// browser.enable off: the endpoint is gone.
	next.Browser.Enable = false
	srv.ReplaceConfig(&next)
	resp, err := http.Get(ts.URL + "/browser/v1/connect")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the endpoint with browser.enable off: %d", resp.StatusCode)
	}
}

// The API other Coddy processes reach the browsers through is part of the
// HTTP API: its own credential opens it, the extension key does not, and it
// answers only while browser.serve_remote is on.
func TestTheBrowserAPIIsBehindTheGateAndServeRemote(t *testing.T) {
	srv, ts, _ := browserAuthServer(t, true)
	get := func(token string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/coddy/browser/v1/browsers", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if code := get(""); code != http.StatusUnauthorized {
		t.Fatalf("no credential: %d", code)
	}
	if code := get(browserTestKey); code != http.StatusUnauthorized {
		t.Fatalf("the extension key opened the API: %d", code)
	}
	if code := get("web-ui-token"); code != http.StatusNotFound {
		t.Fatalf("serve_remote off: %d", code)
	}
	next := *srv.activeCfg()
	next.Browser.ServeRemote = true
	srv.ReplaceConfig(&next)
	if code := get("web-ui-token"); code != http.StatusOK {
		t.Fatalf("serve_remote on: %d", code)
	}
	next.Browser.Enable = false
	srv.ReplaceConfig(&next)
	if code := get("web-ui-token"); code != http.StatusNotFound {
		t.Fatalf("browser.enable off: %d", code)
	}
}
