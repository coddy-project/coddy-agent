//go:build http && swarm

package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	swarmserver "github.com/EvilFreelancer/coddy-agent/external/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	serveupdates "github.com/EvilFreelancer/coddy-agent/internal/serve/updates"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

type fakeHTTPUpdateService struct {
	mu       sync.Mutex
	status   update.Status
	checked  bool
	installs []string
}

func (f *fakeHTTPUpdateService) Status() update.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeHTTPUpdateService) Check(context.Context) (update.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = true
	return f.status, nil
}

func (f *fakeHTTPUpdateService) ReserveInstall(_ string) (update.InstallReservation, error) {
	f.mu.Lock()
	f.status.Phase = update.PhaseInstalling
	f.mu.Unlock()
	return func(_ context.Context, progress func(string, int)) error {
		f.mu.Lock()
		f.installs = append(f.installs, f.status.Latest)
		f.status.Phase = update.PhaseInstalled
		f.status.Percent = 100
		f.mu.Unlock()
		if progress != nil {
			progress(update.PhaseInstalled, 100)
		}
		return nil
	}, nil
}

func (f *fakeHTTPUpdateService) snapshot() (bool, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checked, append([]string(nil), f.installs...)
}

type httpUpdateState struct {
	t           *testing.T
	server      *Server
	ts          *httptest.Server
	fake        *fakeHTTPUpdateService
	base        string
	token       string
	relay       *swarmStatisticsState
	status      int
	body        map[string]any
	eventResp   *http.Response
	eventErr    error
	eventCancel context.CancelFunc
	restarted   bool
	restartErr  error
}

func (s *httpUpdateState) close() {
	if s.eventCancel != nil {
		s.eventCancel()
	}
	if s.eventResp != nil {
		_ = s.eventResp.Body.Close()
	}
	if s.ts != nil {
		s.ts.Close()
	}
	if s.relay != nil {
		s.relay.close()
	}
}

func newFakeHTTPUpdateService(version string) *fakeHTTPUpdateService {
	return &fakeHTTPUpdateService{status: update.Status{
		Current: "1.2.2", Latest: version, Notes: "Bug fixes", Phase: update.PhaseIdle,
		Available: true,
		Install:   update.InstallInfo{Route: update.RouteArchive, CanInstall: true},
	}}
}

func (s *httpUpdateState) attach(server *Server) {
	s.server = server
	server.updates = func() updateService { return s.fake }
	server.requestUpdateRestart = func() error {
		s.restarted = true
		return s.restartErr
	}
}

func (s *httpUpdateState) direct(version string) error {
	s.fake = newFakeHTTPUpdateService(version)
	cfg := &config.Config{Models: []config.ModelEntry{{Model: "fake/model"}}, Agent: config.Agent{Model: "fake/model"}}
	workspace := s.t.TempDir()
	mgr := session.NewManager(cfg, noopSender{}, func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), workspace, &session.FileStore{Root: filepath.Join(workspace, "sessions")})
	s.attach(New(cfg, mgr, nil, workspace))
	s.ts = httptest.NewServer(s.server.Handler())
	s.base = s.ts.URL
	return nil
}

func (s *httpUpdateState) throughRelay(version string) error {
	s.fake = newFakeHTTPUpdateService(version)
	s.relay = &swarmStatisticsState{t: s.t, root: s.t.TempDir(), relayToken: "relay-client", pairToken: "pair"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	relay, err := swarmserver.New(&config.Config{Paths: config.Paths{Home: s.relay.root}, Swarm: config.SwarmConfig{Host: "127.0.0.1", AuthToken: s.relay.relayToken, PairingTokens: []string{s.relay.pairToken}}}, log)
	if err != nil {
		return err
	}
	s.relay.relay = httptest.NewServer(relay.Handler())
	node, err := s.relay.newNode("one")
	if err != nil {
		return err
	}
	s.relay.nodes = map[string]*swarmStatisticsNode{"one": node}
	if err := s.relay.register("one", node.server.URL, node.token); err != nil {
		return err
	}
	s.attach(node.http)
	s.base = s.relay.relay.URL + "/swarm/nodes/one"
	s.token = s.relay.relayToken
	return s.subscribe()
}

func (s *httpUpdateState) subscribe() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	s.eventCancel = cancel
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/coddy/events", nil)
	if err != nil {
		return err
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	s.eventResp, s.eventErr = http.DefaultClient.Do(req)
	return s.eventErr
}

func (s *httpUpdateState) request(method, path string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, s.base+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	s.status = resp.StatusCode
	s.body = nil
	if resp.Body != http.NoBody {
		_ = json.NewDecoder(resp.Body).Decode(&s.body)
	}
	return nil
}

func (s *httpUpdateState) readStatus() error {
	return s.request(http.MethodGet, "/coddy/update", nil)
}

func (s *httpUpdateState) check() error {
	return s.request(http.MethodPost, "/coddy/update/check", map[string]string{})
}

func (s *httpUpdateState) install(version string) error {
	return s.request(http.MethodPost, "/coddy/update", map[string]string{"version": version})
}

func (s *httpUpdateState) restart(version string) error {
	return s.request(http.MethodPost, "/coddy/update/restart", map[string]string{"version": version})
}

func (s *httpUpdateState) accepted() error {
	if s.status != http.StatusAccepted {
		return fmt.Errorf("status = %d, want 202; body = %#v", s.status, s.body)
	}
	return nil
}

func (s *httpUpdateState) statusDescribes(version string) error {
	if s.status != http.StatusOK {
		return fmt.Errorf("status = %d, want 200", s.status)
	}
	for key, want := range map[string]any{
		"current": "1.2.2", "latest": version, "notes": "Bug fixes", "phase": update.PhaseIdle,
		"available": true, "percent": float64(0), "active_sessions": float64(0), "background_tasks": float64(0),
	} {
		if got := s.body[key]; got != want {
			return fmt.Errorf("%s = %#v, want %#v", key, got, want)
		}
	}
	install, _ := s.body["install"].(map[string]any)
	if install["route"] != update.RouteArchive || install["can_install"] != true {
		return fmt.Errorf("install = %#v", install)
	}
	restart, _ := s.body["restart"].(map[string]any)
	if restart["route"] != serveupdates.RestartRoute() {
		return fmt.Errorf("restart = %#v", restart)
	}
	return nil
}

func (s *httpUpdateState) checked() error {
	checked, _ := s.fake.snapshot()
	if !checked {
		return fmt.Errorf("update service was not checked")
	}
	return nil
}

func (s *httpUpdateState) restartRequested() error {
	if !s.restarted {
		return fmt.Errorf("restart was not requested")
	}
	return nil
}

func (s *httpUpdateState) progressPhase(want string) error {
	if s.eventResp == nil {
		return fmt.Errorf("event stream: %v", s.eventErr)
	}
	scanner := bufio.NewScanner(s.eventResp.Body)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var data struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data) != nil || data.Type != "update_progress" {
			continue
		}
		if data.Data["phase"] == want {
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return fmt.Errorf("no update_progress event with phase %q", want)
}

func TestHTTPUpdateFeature(t *testing.T) {
	state := &httpUpdateState{t: t}
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Before(func(context.Context, *godog.Scenario) (context.Context, error) {
				state.close()
				*state = httpUpdateState{t: t}
				return context.Background(), nil
			})
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				state.close()
				return ctx, nil
			})
			sc.Step(`^an HTTP update service with release "([^"]*)"$`, state.direct)
			sc.Step(`^a client subscribed to server events$`, state.subscribe)
			sc.Step(`^the client reads the update status$`, state.readStatus)
			sc.Step(`^the update status describes release "([^"]*)"$`, state.statusDescribes)
			sc.Step(`^the client manually checks for updates$`, state.check)
			sc.Step(`^the update request is accepted$`, state.accepted)
			sc.Step(`^the update service checked for a release$`, state.checked)
			sc.Step(`^the client installs release "([^"]*)"$`, state.install)
			sc.Step(`^the client restarts into release "([^"]*)"$`, state.restart)
			sc.Step(`^the update restart was requested$`, state.restartRequested)
			sc.Step(`^an update progress event reports phase "([^"]*)"$`, state.progressPhase)
			sc.Step(`^a relay with an updateable node running release "([^"]*)"$`, state.throughRelay)
			sc.Step(`^the client installs release "([^"]*)" through the relay$`, state.install)
			sc.Step(`^the client restarts into release "([^"]*)" through the relay$`, state.restart)
			sc.Step(`^an update progress event reports phase "([^"]*)" through the relay$`, state.progressPhase)
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/http_update.feature"}},
	}
	if suite.Run() != 0 {
		t.Fatal("HTTP update feature failed")
	}
}
