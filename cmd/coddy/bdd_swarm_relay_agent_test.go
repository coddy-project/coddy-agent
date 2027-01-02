//go:build http && swarm

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/webauth"
)

const relayAgentSessionID = "local-session"

type relayAgentFixture struct {
	cfg       *config.Config
	runtime   *serve.Runtime
	directURL string
	relayURL  string
	client    *http.Client
}

func startRelayAgentFixture(t *testing.T, hostToken, relayToken string, httpEnabled bool, setup ...func(*config.Config)) *relayAgentFixture {
	t.Helper()
	home := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: home}}
	cfg.HTTPServer.AuthToken = hostToken
	cfg.HTTPServer.CORS.Enabled = true
	cfg.HTTPServer.CORS.AllowedOrigins = []string{"https://host.example"}
	cfg.Agent.Model = "openai/gpt-4o"
	cfg.Models = []config.ModelEntry{{Model: cfg.Agent.Model}}
	cfg.Swarm.Enabled = true
	cfg.Swarm.Host = "127.0.0.1"
	cfg.Swarm.AuthToken = relayToken
	cfg.Swarm.PairingTokens = []string{"pairing-only"}
	cfg.Swarm.CORS.Enabled = true
	cfg.Swarm.CORS.AllowedOrigins = []string{"https://relay.example"}
	for _, apply := range setup {
		apply(cfg)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt := &serve.Runtime{Paths: cfg.Paths, Log: log}
	if httpEnabled {
		store := &session.FileStore{Root: filepath.Join(home, "sessions")}
		if err := saveManagedSession(store, relayAgentSessionID, "", false); err != nil {
			t.Fatal(err)
		}
		rt.Store = store
		runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: prompt[0].Text})
			st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: fmt.Sprintf("reply at dispatch depth %d", swarmdto.DispatchDepth(ctx))})
			return string(acp.StopReasonEndTurn), nil
		}
		rt.Mgr = session.NewManager(cfg, nil, runner, log, home, store)
	} else {
		rt.ReplaceConfig(cfg)
	}
	directPort, relayPort := freeLoopbackPort(t), freeLoopbackPort(t)
	for directPort == relayPort {
		relayPort = freeLoopbackPort(t)
	}
	addr := func(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }
	all := subsystems(rt, subsystemDeps{
		home: home, metrics: newMetricsWiring(rt),
		httpListenAddr:  func(*config.Config) string { return addr(directPort) },
		swarmListenAddr: func(*config.Config) string { return addr(relayPort) },
		swarmAuthTokens: []string{"extra-relay"},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 2)
	started := 0
	t.Cleanup(func() {
		cancel()
		for range started {
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(15 * time.Second):
				t.Error("listener did not stop")
			}
		}
	})
	for _, sub := range all {
		if sub.Kind == serve.KindSwarm || (httpEnabled && sub.Kind == serve.KindHTTP) {
			started++
			go func() { done <- sub.Run(ctx, cfg) }()
		}
	}
	if !eventuallyListening(t, relayPort) || (httpEnabled && !eventuallyListening(t, directPort)) {
		t.Fatal("listener did not start")
	}
	return &relayAgentFixture{cfg: cfg, runtime: rt, directURL: "http://" + addr(directPort), relayURL: "http://" + addr(relayPort), client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (f *relayAgentFixture) get(base, path, token, origin string) (int, http.Header, []byte, error) {
	return f.request(http.MethodGet, base, path, token, origin, "")
}

func (f *relayAgentFixture) request(method, base, path, token, origin, input string) (int, http.Header, []byte, error) {
	req, err := http.NewRequest(method, base+path, strings.NewReader(input))
	if err != nil {
		return 0, nil, nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if input != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := f.client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, body, err
}

func (f *relayAgentFixture) prompt(token string) (string, error) {
	req, err := http.NewRequest(http.MethodPost, f.relayURL+"/v1/responses", strings.NewReader(`{"model":"agent","input":"hello from relay"}`))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(swarmdto.DispatchDepthHeader, "2")
	client := *f.client
	client.Timeout = 30 * time.Second
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	id := res.Header.Get("X-Coddy-Session-ID")
	if err != nil || res.StatusCode != http.StatusOK || id == "" || !bytes.Contains(body, []byte("reply at dispatch depth 2")) {
		return "", fmt.Errorf("relay turn did not run with the request context: %d %s %v", res.StatusCode, body, err)
	}
	return id, nil
}

func TestSwarmRelayAgentFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "swarm_relay_agent", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var f *relayAgentFixture
		var probe []byte
		var sessionID string
		const shared = "common-bearer"
		sc.Step(`^a Coddy process serving HTTP and a swarm relay with a shared bearer$`, func() {
			f = startRelayAgentFixture(t, shared, shared, true)
		})
		sc.Step(`^the client discovers the relay using the shared bearer$`, func() error {
			status, _, body, err := f.get(f.relayURL, "/swarm/info", shared, "")
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("relay probe: %d %v", status, err)
			}
			probe = body
			return nil
		})
		sc.Step(`^the relay advertises its agent$`, func() error {
			var info struct{ Swarm, Agent bool }
			if err := json.Unmarshal(probe, &info); err != nil || !info.Swarm || !info.Agent {
				return fmt.Errorf("probe must identify both surfaces: %s (%v)", probe, err)
			}
			return nil
		})
		sc.Step(`^the client starts a turn through the relay$`, func() error {
			var err error
			sessionID, err = f.prompt(shared)
			return err
		})
		sc.Step(`^both addresses list the same local session$`, func() error {
			path, want := "/coddy/sessions", sessionID
			a, _, direct, err := f.get(f.directURL, path, shared, "")
			if err != nil || a != http.StatusOK || !bytes.Contains(direct, []byte(want)) {
				return fmt.Errorf("expected %s on direct listener: %d %s %v", want, a, direct, err)
			}
			b, _, relay, err := f.get(f.relayURL, path, shared, "")
			if err != nil || b != http.StatusOK || !bytes.Equal(direct, relay) {
				return fmt.Errorf("relay GET %s differs from direct listener: %d %s %v", path, b, relay, err)
			}
			return nil
		})
		sc.Step(`^both addresses return the same host settings$`, func() error {
			for _, base := range []string{f.directURL, f.relayURL} {
				status, _, body, err := f.get(base, "/coddy/config", shared, "")
				if err != nil || status != http.StatusOK {
					return fmt.Errorf("GET %s/coddy/config: %d %v", base, status, err)
				}
				var settings config.ConfigJSON
				if err := json.Unmarshal(body, &settings); err != nil {
					return fmt.Errorf("decode settings from %s: %w", base, err)
				}
				cors := settings.HTTPServer.CORS
				if !cors.Enabled || len(cors.AllowedOrigins) != 1 || cors.AllowedOrigins[0] != "https://host.example" {
					return fmt.Errorf("HTTP CORS settings at %s do not match the host fixture: %+v", base, cors)
				}
			}
			return nil
		})
	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/swarm_relay_agent.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("swarm relay agent feature failed")
	}
}

func TestSwarmRelayAgentAuthorization(t *testing.T) {
	const shared = "common-bearer"
	f := startRelayAgentFixture(t, shared, shared, true)
	check := func(t *testing.T, token, query, origin string, wantAgent bool) http.Header {
		t.Helper()
		status, headers, body, err := f.get(f.relayURL, "/swarm/info"+query, token, origin)
		var info swarmdto.Info
		decodeErr := json.Unmarshal(body, &info)
		if err != nil || status != http.StatusOK || decodeErr != nil || !info.Swarm || info.Agent != wantAgent {
			t.Errorf("unexpected probe: %d %s (request: %v; JSON: %v)", status, body, err, decodeErr)
		}
		wantStatus := http.StatusUnauthorized
		if wantAgent {
			wantStatus = http.StatusOK
		}
		status, _, body, err = f.get(f.relayURL, "/v1/models"+query, token, origin)
		if err != nil || status != wantStatus {
			t.Errorf("model list: got %d, want %d; %.100s %v", status, wantStatus, body, err)
		}
		return headers
	}
	for _, tt := range []struct {
		name, token, query, origin string
		wantAgent                  bool
	}{
		{name: "shared", token: shared, wantAgent: true},
		{name: "missing"},
		{name: "pairing only", token: "pairing-only"},
		{name: "relay only", token: "extra-relay"},
		{name: "probe ignores query", query: "?access_token=" + shared},
		{name: "opaque origin", token: shared, origin: "null"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			headers := check(t, tt.token, tt.query, tt.origin, tt.wantAgent)
			if !strings.Contains(headers.Get("Cache-Control"), "no-store") || !strings.Contains(strings.Join(headers.Values("Vary"), ","), "Authorization") {
				t.Errorf("probe cache headers = %v", headers)
			}
		})
	}
	status, _, body, err := f.get(f.relayURL, "/coddy/config/schema", "extra-relay", "")
	if err != nil || status != http.StatusOK || bytes.Contains(body, []byte(`"httpserver"`)) {
		t.Errorf("relay-only settings: %d %.100s %v", status, body, err)
	}
	for _, path := range []string{"/coddy/../v1/models", "/v1/%2fmodels", "/coddy/%2e%2e/v1/models"} {
		status, _, _, err := f.get(f.relayURL, path, shared, "")
		if err != nil || status != http.StatusUnauthorized {
			t.Errorf("ambiguous API path %s: %d %v", path, status, err)
		}
	}
	for _, origin := range []string{"https://host.example", "https://relay.example"} {
		status, headers, _, err := f.get(f.relayURL, "/v1/models", shared, origin)
		want := ""
		if origin == "https://relay.example" {
			want = origin
		}
		if err != nil || status != http.StatusOK || headers.Get("Access-Control-Allow-Origin") != want {
			t.Errorf("CORS for %s: %d %v %v", origin, status, headers, err)
		}
	}
	for _, nextToken := range []string{"host-only", "", shared} {
		next := *f.cfg
		next.HTTPServer.AuthToken = nextToken
		f.runtime.ReplaceConfig(&next)
		check(t, shared, "", "", nextToken == shared)
	}
	next := *f.cfg
	next.Swarm.AuthToken = "rotated-relay"
	f.runtime.ReplaceConfig(&next)
	check(t, shared, "", "", false)
	check(t, next.Swarm.AuthToken, "", "", false)
	both := next
	both.HTTPServer.AuthToken = next.Swarm.AuthToken
	f.runtime.ReplaceConfig(&both)
	check(t, both.Swarm.AuthToken, "", "", true)
}

func TestSwarmRelayAgentLoginOnlyIsNotABearerPolicy(t *testing.T) {
	const shared = "common-bearer"
	hash, err := webauth.HashPassword(shared)
	if err != nil {
		t.Fatal(err)
	}
	f := startRelayAgentFixture(t, "", shared, true, func(cfg *config.Config) {
		cfg.HTTPServer.Login.User = "operator"
		cfg.HTTPServer.Login.PasswordHash = hash
	})
	status, _, body, err := f.get(f.relayURL, "/swarm/info", shared, "")
	if err != nil || status != http.StatusOK || bytes.Contains(body, []byte(`"agent":true`)) {
		t.Errorf("login-only host treated the relay bearer as an HTTP bearer: %d %s %v", status, body, err)
	}
	status, _, _, err = f.get(f.relayURL, "/v1/models", shared, "")
	if err != nil || status != http.StatusUnauthorized {
		t.Errorf("login-only host granted relay API access: %d %v", status, err)
	}
}

func TestSwarmRelayAgentStreamsRequireAnExactBearer(t *testing.T) {
	const shared = "common-bearer"
	f := startRelayAgentFixture(t, shared, shared, true)
	for _, suffix := range []string{"/coddy/events", "/coddy/sessions/" + relayAgentSessionID + "/composer-stream"} {
		t.Run(suffix, func(t *testing.T) {
			res, err := f.client.Get(f.relayURL + suffix + "?access_token=" + shared)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
				t.Fatalf("query bearer did not open the SSE stream: %v", res)
			}
			line, err := bufio.NewReader(res.Body).ReadString('\n')
			if err != nil || line == "" {
				t.Fatalf("SSE stream did not flush: %q, %v", line, err)
			}
			for _, query := range []string{"?access_token=extra-relay", "?access_token=" + shared + "&access_token=" + shared} {
				status, _, _, err := f.get(f.relayURL, suffix+query, "", "")
				if err != nil || status != http.StatusUnauthorized {
					t.Errorf("unacceptable query bearer: %d %v", status, err)
				}
			}
		})
	}
}

func TestSwarmRelayAgentOffAndDispatchIsolation(t *testing.T) {
	const shared = "common-bearer"
	pure := startRelayAgentFixture(t, shared, shared, false)
	status, _, body, err := pure.get(pure.relayURL, "/swarm/info", shared, "")
	if err != nil || status != http.StatusOK || bytes.Contains(body, []byte(`"agent":true`)) {
		t.Fatalf("pure relay probe: %d %s %v", status, body, err)
	}
	status, _, _, err = pure.get(pure.relayURL, "/v1/models", shared, "")
	if err != nil || status != http.StatusNotFound {
		t.Fatalf("pure relay should have no host API: %d %v", status, err)
	}
	status, _, _, err = pure.get(pure.relayURL, "/swarm/nodes", "", "")
	if err != nil || status != http.StatusUnauthorized {
		t.Fatalf("network must keep the relay gate: %d %v", status, err)
	}
	h := swarmdto.Dispatcher()
	if h == nil {
		t.Fatal("running relay did not publish its dispatcher")
	}
	request := httptest.NewRequest(http.MethodGet, "/swarm/nodes", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request)
	if rec.Code != http.StatusOK {
		t.Fatalf("in-process relay gate prevented trusted dispatch: %d", rec.Code)
	}
}

func TestSwarmRelayAgentMountedCredentialsDoNotReachHost(t *testing.T) {
	const shared = "common-bearer"
	child := startRelayAgentFixture(t, shared, shared, true)
	parent := startRelayAgentFixture(t, "", "parent-client", false, func(cfg *config.Config) {
		cfg.Swarm.Upstreams = []config.SwarmUpstream{
			{Name: "child", Kind: swarmdto.KindRelay, URL: child.relayURL, Token: shared},
			{Name: "mislabelled", Kind: swarmdto.KindAgent, URL: child.relayURL, Token: shared},
		}
	})
	const mount = "/swarm/nodes/child"
	for _, path := range []string{"/swarm/info", "/coddy/config/schema"} {
		status, _, body, err := parent.get(parent.relayURL, mount+path, "parent-client", "")
		if err != nil || status != http.StatusOK || bytes.Contains(body, []byte(`"agent":true`)) || bytes.Contains(body, []byte(`"httpserver"`)) {
			t.Errorf("mount leaked the host via %s: %d %.150s %v", path, status, body, err)
		}
	}
	status, _, _, err := parent.get(parent.relayURL, mount+"/v1/models", "parent-client", "")
	if err != nil || status != http.StatusUnauthorized {
		t.Errorf("mount lent its registered bearer to a root host route: %d %v", status, err)
	}
	status, _, body, err := parent.get(parent.relayURL, "/swarm/sessions", "parent-client", "")
	if err != nil || status != http.StatusOK || bytes.Contains(body, []byte(relayAgentSessionID)) {
		t.Errorf("fan-out lent its registered bearer to a root host route: %d %.150s %v", status, body, err)
	}
	put, err := http.NewRequest(http.MethodPut, parent.relayURL+"/swarm/nodes/mislabelled/coddy/%63onfig", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	put.Header.Set("Authorization", "Bearer parent-client")
	res, err := parent.client.Do(put)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("mislabelled mount's settings write returned %d", res.StatusCode)
	}
}

func relayJoinTokenRecorder(t *testing.T) (string, <-chan string) {
	t.Helper()
	seen := make(chan string, 1)
	parent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var registration swarmdto.RegisterRequest
		if r.URL.Path != "/swarm/register" || json.NewDecoder(r.Body).Decode(&registration) != nil {
			http.NotFound(w, r)
			return
		}
		select {
		case seen <- registration.Token:
		default:
		}
		http.Error(w, "registration observed", http.StatusServiceUnavailable)
	}))
	t.Cleanup(parent.Close)
	return parent.URL, seen
}

func TestSwarmRelayJoinRejectsSharedBearer(t *testing.T) {
	for _, tc := range []struct {
		name, host, relay, join string
		hostExtra, relayExtra   []string
		pure, refuse            bool
		wantToken               string
	}{
		{name: "shared fallback", host: "shared", relay: "shared", refuse: true},
		{name: "explicit HTTP-only credential", host: "host-only", relay: "relay-only", join: "host-only", refuse: true},
		{name: "explicit HTTP-only flag", hostExtra: []string{"host-only"}, relay: "relay-only", join: "host-only", refuse: true},
		{name: "host flag makes fallback shared", relay: "shared", hostExtra: []string{"shared"}, refuse: true},
		{name: "explicit shared flags", hostExtra: []string{"shared"}, relayExtra: []string{"shared"}, join: "shared", refuse: true},
		{name: "separate explicit credential", host: "shared", relay: "shared", relayExtra: []string{"parent-only"}, join: "parent-only", wantToken: "parent-only"},
		{name: "out-of-band relay bearer is not a fallback", hostExtra: []string{"shared"}, relayExtra: []string{"shared"}},
		{name: "pure relay keeps fallback", host: "shared", relay: "shared", pure: true, wantToken: "shared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, observed := relayJoinTokenRecorder(t)
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			cfg := &config.Config{}
			httpEnabled := !tc.pure
			cfg.HTTPServer.Enabled = &httpEnabled
			cfg.HTTPServer.AuthToken = tc.host
			cfg.Swarm.AuthToken = tc.relay
			cfg.Swarm.Join = []config.SwarmJoin{{URL: parent, Name: "child", Token: tc.join, PairingToken: "pair"}}
			rt := &serve.Runtime{Log: log}
			rt.ReplaceConfig(cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			all := subsystems(rt, subsystemDeps{
				home: t.TempDir(), metrics: newMetricsWiring(rt),
				swarmListenAddr: func(*config.Config) string { return "127.0.0.1:0" },
				httpAuthTokens:  tc.hostExtra, swarmAuthTokens: tc.relayExtra,
			})
			for _, sub := range all {
				if sub.Kind == serve.KindSwarm {
					go func() { done <- sub.Run(ctx, cfg) }()
				}
			}
			waitForStop := func() {
				select {
				case err := <-done:
					if err != nil {
						t.Errorf("relay shutdown: %v", err)
					}
				case <-time.After(15 * time.Second):
					t.Error("relay did not stop")
				}
			}
			select {
			case token := <-observed:
				cancel()
				waitForStop()
				if tc.refuse || token != tc.wantToken {
					t.Errorf("unexpected registration with token %q", token)
				}
			case err := <-done:
				if !tc.refuse || err == nil || !strings.Contains(err.Error(), "swarm.join[0].token") || strings.Contains(err.Error(), `"shared"`) {
					t.Errorf("unexpected relay startup result: %v", err)
				}
			case <-ctx.Done():
				t.Error("no registration or startup refusal")
				waitForStop()
			}
		})
	}
}

func TestSwarmRelayAgentReloadDoesNotPromoteAnUpstreamBearer(t *testing.T) {
	const upstream = "used-by-parent"
	parent, observed := relayJoinTokenRecorder(t)
	f := startRelayAgentFixture(t, "initial-host-only", upstream, true, func(cfg *config.Config) {
		cfg.Swarm.Join = []config.SwarmJoin{{URL: parent, Name: "child", PairingToken: "pair"}}
	})
	select {
	case got := <-observed:
		if got != upstream {
			t.Fatalf("expected the relay fallback to reach the parent: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not receive a registration")
	}
	// An HTTP-only token change is applied without restarting the relay.
	next := *f.cfg
	next.HTTPServer.AuthToken = upstream
	f.runtime.ReplaceConfig(&next)
	status, _, body, err := f.get(f.relayURL, "/swarm/info", upstream, "")
	if err != nil || status != http.StatusOK || bytes.Contains(body, []byte(`"agent":true`)) {
		t.Errorf("reload gave a parent credential local agent discovery: %d %s %v", status, body, err)
	}
	status, _, _, err = f.get(f.relayURL, "/v1/models", upstream, "")
	if err != nil || status != http.StatusUnauthorized {
		t.Errorf("reload gave a parent credential local agent access: %d %v", status, err)
	}
	for _, token := range []string{upstream, ""} {
		status, _, _, err = f.get(f.directURL, "/v1/models", token, "")
		if err != nil || status != http.StatusUnauthorized {
			t.Errorf("reload opened direct HTTP for a reserved or absent bearer: %d %v", status, err)
		}
	}
	// Safe credentials still work after rotation.
	next = *f.cfg
	next.HTTPServer.AuthToken = "rotated-host"
	f.runtime.ReplaceConfig(&next)
	status, _, _, err = f.get(f.directURL, "/v1/models", "rotated-host", "")
	if err != nil || status != http.StatusOK {
		t.Errorf("fresh direct HTTP bearer was refused: %d %v", status, err)
	}
}

func TestSwarmRelayAgentSignedFileCapabilities(t *testing.T) {
	const shared = "common-bearer"
	const asset = "relay-capability-test-contents"
	f := startRelayAgentFixture(t, shared, shared, true)
	for name, text := range map[string]string{"clip.txt": asset, "other.txt": "outside the signed file", "index.html": "<!doctype html><p>" + asset + "</p>"} {
		if err := os.WriteFile(filepath.Join(f.runtime.Store.Root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const sessionPath = "/coddy/sessions/" + relayAgentSessionID
	const mintRaw = sessionPath + "/workspace/media-token"
	const mintCanvas = sessionPath + "/canvas/frames"
	const rawBase = sessionPath + "/workspace/raw?download=1&path_rel=clip.txt&access_token="
	const rawInput = `{"path_rel":"clip.txt","download":true}`
	const canvasInput = `{"path":"index.html"}`
	mint := func(path, input string, value any) {
		t.Helper()
		status, _, raw, err := f.request(http.MethodPost, f.relayURL, path, shared, "", input)
		if err != nil || status != http.StatusOK {
			t.Fatalf("mint %s: %d %s %v", path, status, raw, err)
		}
		if err := json.Unmarshal(raw, value); err != nil {
			t.Fatal(err)
		}
	}
	var file struct{ Token string }
	mint(mintRaw, rawInput, &file)
	var media struct{ Token string }
	mint(mintRaw, `{"path_rel":"clip.txt"}`, &media)
	var canvas struct{ Frame struct{ URL string } }
	mint(mintCanvas, canvasInput, &canvas)
	if file.Token == "" || media.Token == "" || canvas.Frame.URL == "" {
		t.Fatal("signed asset URLs not minted")
	}
	rawPath := rawBase + url.QueryEscape(file.Token)
	for _, tc := range []struct {
		name, method, path, origin string
		want                       int
		content                    bool
	}{
		{"raw", http.MethodGet, rawPath, "https://relay.example", 200, true},
		{"raw HEAD", http.MethodHead, rawPath, "", 200, false},
		{"raw inline", http.MethodGet, strings.Replace(rawBase, "download=1", "download=0", 1) + url.QueryEscape(media.Token), "", 200, true},
		{"raw signed for other download mode", http.MethodGet, strings.Replace(rawPath, "download=1", "download=0", 1), "", 401, false},
		{"canvas in opaque frame", http.MethodGet, canvas.Frame.URL, "null", 200, true},
		{"canvas HEAD", http.MethodHead, canvas.Frame.URL, "null", 200, false},
		{"raw bad signature", http.MethodGet, rawBase + "bad", "", 401, false},
		{"duplicate raw capability", http.MethodGet, rawPath + "&access_token=bad", "", 401, false},
		{"raw wrong file", http.MethodGet, strings.Replace(rawPath, "clip.txt", "other.txt", 1), "", 401, false},
		{"raw opaque", http.MethodGet, rawPath, "null", 401, false},
		{"raw wrong method", http.MethodPost, rawPath, "", 401, false},
		{"canvas bad signature", http.MethodGet, "/coddy/canvas/bad/index.html", "null", 401, false},
		{"regular API cannot use capability", http.MethodGet, "/v1/models?access_token=" + url.QueryEscape(file.Token), "", 401, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, h, raw, err := f.request(tc.method, f.relayURL, tc.path, "", tc.origin, "")
			if err != nil || status != tc.want || bytes.Contains(raw, []byte(asset)) != tc.content {
				t.Errorf("signed download: %d %.150s %v", status, raw, err)
			}
			if tc.path == canvas.Frame.URL && h.Get("Access-Control-Allow-Origin") != "*" {
				t.Errorf("signed Canvas CORS headers: %v", h)
			}
			if tc.name == "raw" && h.Get("Access-Control-Allow-Origin") != tc.origin {
				t.Errorf("signed raw link lost relay CORS: %v", h)
			}
		})
	}
	for _, tc := range []struct{ path, input string }{{mintRaw, rawInput}, {mintCanvas, canvasInput}} {
		status, _, _, err := f.request(http.MethodPost, f.relayURL, tc.path, "extra-relay", "", tc.input)
		if err != nil || status != http.StatusUnauthorized {
			t.Errorf("relay-only bearer minted a link via %s: %d %v", tc.path, status, err)
		}
	}
	parent := startRelayAgentFixture(t, "", "parent-client", false, func(cfg *config.Config) {
		cfg.Swarm.Upstreams = []config.SwarmUpstream{{Name: "child", Kind: swarmdto.KindRelay, URL: f.relayURL, Token: shared}}
	})
	for _, path := range []string{rawPath, canvas.Frame.URL} {
		status, _, body, err := parent.get(parent.relayURL, "/swarm/nodes/child"+path, "parent-client", "")
		if err != nil || status != http.StatusUnauthorized || bytes.Contains(body, []byte(asset)) {
			t.Errorf("mount reached a root signed resource: %d %.150s %v", status, body, err)
		}
	}
	next := *f.cfg
	next.HTTPServer.AuthToken = "rotated-http"
	f.runtime.ReplaceConfig(&next)
	for _, path := range []string{rawPath, canvas.Frame.URL} {
		status, _, _, err := f.get(f.relayURL, path, "", "")
		if err != nil || status != http.StatusUnauthorized {
			t.Errorf("previous signed link survived HTTP signing-key rotation: %d %v", status, err)
		}
	}
	status, _, _, err := f.request(http.MethodPost, f.relayURL, mintRaw, shared, "", rawInput)
	if err != nil || status != http.StatusUnauthorized {
		t.Errorf("old bearer minted a link after reload: %d %v", status, err)
	}
	off := false
	disabled := *f.cfg
	disabled.HTTPServer.Enabled = &off
	f.runtime.ReplaceConfig(&disabled)
	status, _, _, err = f.get(f.relayURL, canvas.Frame.URL, "", "null")
	if err != nil || status != http.StatusUnauthorized {
		t.Errorf("disabled HTTP API still serves Canvas through the relay: %d %v", status, err)
	}
}
