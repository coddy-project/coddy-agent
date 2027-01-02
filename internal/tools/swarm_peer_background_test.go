//go:build swarm

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

type peerBackgroundScenario struct {
	ctx        context.Context
	cancel     context.CancelFunc
	entered    chan swarm.PeerEvalRequest
	canceled   chan struct{}
	release    chan struct{}
	unexpected chan struct{}
	servers    []*httptest.Server
	joins      []*swarm.JoinSet
	pool       *bgtask.Pool
	env        *Env
	registry   *Registry
	selector   string
	id         string
	launch     string
}

func (s *peerBackgroundScenario) relay(label string, selected bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/swarm/register":
			if r.Header.Get("Authorization") != "Bearer pair" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(swarm.RegisterResponse{NodeID: "agent", LeaseSecret: "lease-" + label, TTLSeconds: 90, Generation: 1})
		case swarm.PeerListPath:
			_ = json.NewEncoder(w).Encode(swarm.PeerList{Relay: label, Peers: []swarm.Peer{{Name: "lower/leaf", Kind: swarm.KindAgent}}})
		case swarm.PeerEvalPath:
			if !selected {
				select {
				case s.unexpected <- struct{}{}:
				default:
				}
				http.Error(w, "wrong parent", http.StatusInternalServerError)
				return
			}
			if r.Header.Get("Authorization") != "Bearer lease-"+label {
				http.Error(w, "wrong lease", http.StatusUnauthorized)
				return
			}
			var req swarm.PeerEvalRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			s.entered <- req
			select {
			case <-s.release:
				_, _ = io.WriteString(w, `{"result":42}`)
			case <-r.Context().Done():
				s.canceled <- struct{}{}
			case <-s.ctx.Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	s.servers = append(s.servers, srv)
	return srv
}

func (s *peerBackgroundScenario) startParent(label string, selected bool) (string, error) {
	srv := s.relay(label, selected)
	cfg := &config.Config{Swarm: config.SwarmConfig{Join: []config.SwarmJoin{{URL: srv.URL, Name: "agent", PairingToken: "pair", AdvertiseURL: "http://127.0.0.1:12345"}}}}
	set, err := swarm.StartJoins(s.ctx, cfg, swarm.StartJoinsOptions{Kind: swarm.KindAgent, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		return "", err
	}
	s.joins = append(s.joins, set)
	for {
		joins, err := swarm.ListPeerJoins(s.ctx)
		if err != nil {
			return "", err
		}
		for _, j := range joins {
			if j.Relay == label {
				return j.Join, nil
			}
		}
		select {
		case <-s.ctx.Done():
			return "", fmt.Errorf("%s registration did not become active: %w", label, s.ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestSwarmPeerBackgroundIntegration(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "swarm_peer_background",
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/swarm_peer_background.feature"}, TestingT: t, Strict: true},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var s *peerBackgroundScenario
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
				ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				s = &peerBackgroundScenario{
					ctx: ctx, cancel: cancel,
					entered: make(chan swarm.PeerEvalRequest, 1), canceled: make(chan struct{}, 1),
					release: make(chan struct{}), unexpected: make(chan struct{}, 1),
				}
				return ctx, nil
			})
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				s.cancel()
				if s.pool != nil {
					s.pool.StopAll()
				}
				for _, join := range s.joins {
					join.Stop()
				}
				for _, srv := range s.servers {
					srv.Close()
				}
				return ctx, nil
			})
			sc.Step(`^an agent joined to a first parent relay$`, func() error {
				var err error
				s.selector, err = s.startParent("first", true)
				if err != nil {
					return err
				}
				s.pool = bgtask.New(bgtask.Config{})
				s.env = &Env{SessionID: "sess_peer", Background: s.pool, BackgroundEnabled: true, WakeableSession: true}
				cfg := &config.Config{Swarm: config.SwarmConfig{Join: []config.SwarmJoin{{Name: "agent", PairingToken: "pair"}}}}
				s.registry = NewRegistryFor(cfg)
				return nil
			})
			sc.Step(`^the agent dispatches a remote script in the background without a wake$`, func() error {
				turn, endTurn := context.WithCancel(s.ctx)
				args := fmt.Sprintf(`{"join":%q,"tasks":[{"node":"lower/leaf","code":"return 42"}],"background":true,"notify_on_finish":false}`, s.selector)
				reply, err := s.registry.Execute(turn, "swarm_dispatch", args, s.env)
				endTurn()
				if err != nil {
					return err
				}
				s.launch = reply
				var launch struct {
					Results []struct {
						ID   string `json:"task_id"`
						Wake bool   `json:"notify_on_finish"`
					} `json:"results"`
				}
				if err := json.Unmarshal([]byte(reply), &launch); err != nil {
					return fmt.Errorf("launch %s: %w", reply, err)
				}
				if len(launch.Results) != 1 || launch.Results[0].ID == "" || launch.Results[0].Wake {
					return fmt.Errorf("unexpected launch: %s", reply)
				}
				s.id = launch.Results[0].ID
				return nil
			})
			sc.Step(`^a second parent becomes available$`, func() error {
				selector, err := s.startParent("second", false)
				if err != nil {
					return err
				}
				if selector == s.selector {
					return fmt.Errorf("parents share selector %q", selector)
				}
				return nil
			})
			sc.Step(`^the script reaches only the originally selected parent$`, func() error {
				select {
				case req := <-s.entered:
					if req.To != "lower/leaf" || req.Code != "return 42" {
						return fmt.Errorf("unexpected request: %+v", req)
					}
					return nil
				case <-s.ctx.Done():
					return fmt.Errorf("evaluation did not reach selected parent: %w", s.ctx.Err())
				}
			})
			sc.Step(`^the background task hides the script code$`, func() error {
				snap, err := s.pool.Get(s.env.SessionID, s.id)
				if err != nil {
					return err
				}
				listing, err := s.registry.Execute(s.ctx, "background_list", `{}`, s.env)
				if err != nil {
					return err
				}
				if !strings.Contains(listing, s.id) || strings.Contains(s.launch, "return 42") || strings.Contains(listing, "return 42") || strings.Contains(snap.Command, "return 42") || strings.Contains(snap.Label, "return 42") {
					return fmt.Errorf("code exposed or task missing: launch=%s listing=%s snapshot=%+v", s.launch, listing, snap)
				}
				return nil
			})
			sc.Step(`^the next turn chooses to "(collect|stop)" the task by ID$`, func(action string) error {
				args := fmt.Sprintf(`{"task_id":%q}`, s.id)
				if action == "stop" {
					if _, err := s.registry.Execute(s.ctx, "background_stop", args, s.env); err != nil {
						return err
					}
					select {
					case <-s.canceled:
						return nil
					case <-s.ctx.Done():
						return fmt.Errorf("remote request context was not canceled: %w", s.ctx.Err())
					}
				}
				close(s.release)
				reply, err := s.registry.Execute(s.ctx, "background_wait", args, s.env)
				if err != nil {
					return err
				}
				if !strings.Contains(reply, "42") || !strings.Contains(reply, s.id) {
					return fmt.Errorf("background result: %s", reply)
				}
				return nil
			})
			sc.Step(`^the pool records the task as "(succeeded|stopped)"$`, func(status string) error {
				snap, err := s.pool.Wait(s.ctx, s.env.SessionID, s.id, 10*time.Second)
				if err != nil {
					return err
				}
				if string(snap.Status) != status {
					return fmt.Errorf("status %v, want %s", snap.Status, status)
				}
				if status == "succeeded" {
					out, _, err := s.pool.Output(s.env.SessionID, s.id, 0)
					if err != nil || !strings.Contains(out, "42") {
						return fmt.Errorf("output %q: %v", out, err)
					}
				}
				return nil
			})
			sc.Step(`^the evaluation never reaches the second parent$`, func() error {
				select {
				case <-s.unexpected:
					return fmt.Errorf("evaluation reached a different parent")
				default:
					return nil
				}
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("swarm peer background feature failed")
	}
}
