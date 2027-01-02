//go:build http && swarm

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/external/httpserver"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

// The native app verifies the WebView session before marking requests for
// the embedded HTTP server. The WebView knows the route, not the bearer.
type mobileSwarmApp struct {
	local *httptest.Server
	route string
}

func newMobileSwarmApp(t *testing.T, relayURL string) mobileSwarmApp {
	t.Helper()
	home := t.TempDir()
	paths := config.Paths{Home: home, CWD: home, ConfigPath: filepath.Join(home, "config.yaml"), Credentials: credentials.NewSession("phone")}
	saved := &config.Config{Paths: paths}
	saved.HTTPServer.Remotes = []config.HTTPRemote{{Name: "hub", URL: relayURL, Token: storyToken}}
	if _, err := saved.StageCredentials(); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf("httpserver:\n  remotes:\n    - name: hub\n      url: %q\n      token_ref: %q\n", relayURL, saved.HTTPServer.Remotes[0].TokenRef)
	if err := os.WriteFile(paths.ConfigPath, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	route := config.ConfigToJSONDTO(cfg).HTTPServer.Remotes[0].TokenRoute
	if !strings.HasPrefix(route, "/coddy/remotes/") || strings.Contains(route, storyToken) {
		t.Fatal("expected an opaque host route")
	}
	log := slog.New(slog.DiscardHandler)
	mgr := session.NewManager(cfg, nil, nil, log, home, nil)
	next := httpserver.New(cfg, mgr, log, home).Handler()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("coddy_mobile"); err == nil && c.Value == "native-session" {
			r = httpserver.AuthenticatedHostRequest(r, paths.Credentials)
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(local.Close)
	local.Client().Timeout = 30 * time.Second
	return mobileSwarmApp{local, route}
}

func (app mobileSwarmApp) request(path, body string, authenticated bool, want int) ([]byte, http.Header, error) {
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequest(method, app.local.URL+app.route+path, strings.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	if authenticated {
		req.AddCookie(&http.Cookie{Name: "coddy_mobile", Value: "native-session"})
	}
	req.Header.Set("Origin", app.local.URL)
	req.Header.Set("X-Coddy-Remote", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := app.local.Client().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != want || bytes.Contains(data, []byte(storyToken)) || res.Header.Get("Authorization") != "" {
		return nil, nil, fmt.Errorf("mobile %s: expected HTTP %d without a bearer, got %d (%v)", path, want, res.StatusCode, err)
	}
	return data, res.Header, nil
}

func registerMobileClientStory(t *testing.T, sc *godog.ScenarioContext) {
	var app mobileSwarmApp
	var info swarm.Info
	var id string
	sc.Step(`^the mobile host has saved a protected connection to a relay with its own agent$`, func() {
		hub := startRelayAgentFixture(t, storyToken, storyToken, true)
		app = newMobileSwarmApp(t, hub.relayURL)
	})
	sc.Step(`^the app discovers the relay using the host route without a bearer of its own$`, func() error {
		if _, _, err := app.request("/swarm/info", "", false, http.StatusForbidden); err != nil {
			return err
		}
		data, _, err := app.request("/swarm/info", "", true, http.StatusOK)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, &info)
	})
	sc.Step(`^the app sees that the relay offers chat$`, func() error {
		if !info.Swarm || !info.Agent {
			return fmt.Errorf("expected a dual-role relay, got %+v", info)
		}
		return nil
	})
	sc.Step(`^the user sends a message to the relay through the app$`, func() error {
		body, headers, err := app.request("/v1/responses", `{"model":"agent","input":"hello from mobile"}`, true, http.StatusOK)
		if err != nil {
			return err
		}
		id = headers.Get("X-Coddy-Session-ID")
		if swarm.ValidateSessionID(id) != nil || !bytes.Contains(body, []byte("reply at dispatch depth 0")) {
			return fmt.Errorf("missing relay session or reply: %s", body)
		}
		return nil
	})
	sc.Step(`^the app can reopen the same conversation on the relay and read the reply$`, func() error {
		body, _, err := app.request("/coddy/sessions/"+id+"/messages", "", true, http.StatusOK)
		if err != nil {
			return err
		}
		if !bytes.Contains(body, []byte("hello from mobile")) || !bytes.Contains(body, []byte("reply at dispatch depth 0")) {
			return fmt.Errorf("relay conversation %s: %s", id, body)
		}
		return nil
	})
}

func registerMobileAgentStory(t *testing.T, sc *godog.ScenarioContext) {
	var hub *relayAgentFixture
	var answer string
	phones := []string{"phone-a", "phone-b"}
	sc.Step(`^a relay accepting mobile agents$`, func() {
		hub = startStoryAgent(t, storyModel(func(_ context.Context, _ string, results []string) storyReply {
			if len(results) == 0 {
				return storyCall("swarm_dispatch", `{"tasks":[{"node":"phone-a","prompt":"count"},{"node":"phone-b","prompt":"validate"}]}`)
			}
			return storyText(results[0])
		}), freeLoopbackPort(t), nil)
	})
	sc.Step(`^the agents on two phones join it without advertising their addresses$`, func() {
		for _, name := range phones {
			startStoryAgent(t, storyModel(func(_ context.Context, user string, _ []string) storyReply {
				return storyText(name + ": " + user)
			}), 0, func(cfg *config.Config) {
				cfg.HTTPServer.AuthToken = name + "-only"
				cfg.Swarm.Join = []config.SwarmJoin{{URL: hub.relayURL, Name: name, PairingToken: storyPair, Token: cfg.HTTPServer.AuthToken}}
			})
		}
	})
	sc.Step(`^the relay lists both phones online on distinct tunnels$`, func() error {
		return waitForStoryTunnels(hub, phones[0], phones[1])
	})
	sc.Step(`^the controller gives each phone a different task$`, func() error {
		var err error
		_, answer, err = storyPrompt(hub, hub.relayURL, "assign the phone tasks")
		return err
	})
	sc.Step(`^the controller receives each phone's own answer and session$`, func() error {
		rows, err := storyResults(answer)
		if err != nil || len(rows) != 2 || rows[0].SessionID == rows[1].SessionID {
			return fmt.Errorf("expected two phone sessions: %s (%v)", answer, err)
		}
		for i, want := range []string{"phone-a: count", "phone-b: validate"} {
			if rows[i].Node != phones[i] || rows[i].Text != want || rows[i].SessionID == "" || rows[i].Error != "" {
				return fmt.Errorf("wrong phone result: %+v", rows[i])
			}
		}
		return nil
	})
}

func TestSwarmMobileFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "swarm_mobile",
		Options: &godog.Options{Strict: true, TestingT: t, Format: "progress", Paths: []string{"../../features/swarm_mobile.feature"}},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			registerMobileClientStory(t, sc)
			registerMobileAgentStory(t, sc)
		},
	}
	if suite.Run() != 0 {
		t.Fatal("swarm mobile feature failed")
	}
}
