//go:build swarm

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func swarmClient(url string) *Registry {
	cfg := &config.Config{}
	cfg.HTTPServer.Remotes = []config.HTTPRemote{{Name: "office", URL: url, Token: "client-token"}}
	return NewRegistryFor(cfg)
}

func TestSwarmDispatchFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "swarm_dispatch",
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/swarm_dispatch.feature"}, TestingT: t, Strict: true},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var registry *Registry
			var reply string
			var eastOffline atomic.Bool
			pool := bgtask.New(bgtask.Config{})
			t.Cleanup(pool.StopAll)
			env := &Env{SessionID: "sess_controller", Background: pool, BackgroundEnabled: true}
			call := func(name, args string) error {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				var err error
				reply, err = registry.Execute(ctx, name, args, env)
				return err
			}
			sc.Step(`^a configured relay named "office" with two workers$`, func() {
				west := make(chan struct{})
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "Bearer client-token" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					var in struct {
						Model, Input string
						Stream       bool
					}
					if r.Method == http.MethodPost && (r.Header.Get(swarm.DispatchDepthHeader) != "1" ||
						json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "agent" || in.Stream) {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					switch r.Method + " " + r.URL.Path {
					case "GET /root/swarm/info":
						_, _ = fmt.Fprint(w, `{"swarm":true,"agent":true,"name":"office"}`)
						return
					case "GET /root/swarm/topology":
						_, _ = fmt.Fprint(w, `{"nodes":[{"uuid":"1","online":true,"kind":"agent"},{"uuid":"2","online":true,"kind":"agent"}],"routes":{"1":{"path":["east"]},"2":{"path":["inner","west"]}}}`)
						return
					case "POST /root/swarm/nodes/east/v1/responses":
						if eastOffline.Load() {
							w.WriteHeader(http.StatusBadGateway)
							return
						}
						select {
						case <-west:
						case <-r.Context().Done():
							return
						}
					case "POST /root/swarm/nodes/inner/swarm/nodes/west/v1/responses":
						if in.Input == "second" {
							close(west)
						} else if r.Header.Get("X-Coddy-Session-ID") != "sess_second" {
							w.WriteHeader(http.StatusBadRequest)
							return
						}
					case "POST /root/v1/responses":
						in.Input = "coordinator"
					default:
						w.WriteHeader(http.StatusNotFound)
						return
					}
					id := r.Header.Get("X-Coddy-Session-ID")
					if id == "" {
						id = "sess_" + in.Input
					}
					_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed","output":[{"type":"text","text":%q}]}`, id, in.Input)
				}))
				t.Cleanup(srv.Close)
				registry = swarmClient(srv.URL + "/root")
			})
			sc.Step(`^the east worker is offline$`, func() { eastOffline.Store(true) })
			sc.Step(`^the agent discovers the workers through "office"$`, func() error {
				return call("swarm_nodes", `{"relay":"office"}`)
			})
			sc.Step(`^it can see the routes "east" and "inner/west"$`, func() error {
				if !strings.Contains(reply, `"east"`) || !strings.Contains(reply, `"inner/west"`) {
					return fmt.Errorf("routes: %s", reply)
				}
				return nil
			})
			sc.Step(`^it delegates a different task to each worker in parallel$`, func() error {
				return call("swarm_dispatch", `{"relay":"office","tasks":[{"node":"east","prompt":"first"},{"node":"inner/west","prompt":"second"}]}`)
			})
			sc.Step(`^the controller sees an error for east and the answer and session for inner/west$`, func() error {
				var got struct {
					Results []struct {
						Node, Text, Error string
						ID                string `json:"session_id"`
					}
				}
				if err := json.Unmarshal([]byte(reply), &got); err != nil || len(got.Results) != 2 {
					return fmt.Errorf("expected two results, got %s", reply)
				}
				east, west := got.Results[0], got.Results[1]
				if east.Node != "east" || !strings.Contains(east.Error, "502") || east.Text != "" || east.ID != "" ||
					west.Node != "inner/west" || west.Error != "" || west.Text != "second" || west.ID != "sess_second" {
					return fmt.Errorf("partial results: %s", reply)
				}
				return nil
			})
			sc.Step(`^the answers identify each worker and its session in request order$`, func() error {
				var got struct {
					Results []struct {
						Node, Text string
						ID         string `json:"session_id"`
					}
				}
				if json.Unmarshal([]byte(reply), &got) != nil || len(got.Results) != 2 || got.Results[0].Node != "east" || got.Results[0].ID != "sess_first" || got.Results[0].Text != "first" || got.Results[1].Node != "inner/west" || got.Results[1].ID != "sess_second" || got.Results[1].Text != "second" {
					return fmt.Errorf("answers: %s", reply)
				}
				return nil
			})
			sc.Step(`^it can send a follow-up to the second session$`, func() error {
				if err := call("swarm_dispatch", `{"relay":"office","tasks":[{"node":"inner/west","session_id":"sess_second","prompt":"followup"}]}`); err != nil {
					return err
				}
				if !strings.Contains(reply, `"text":"followup"`) {
					return fmt.Errorf("continuation: %s", reply)
				}
				return nil
			})
			sc.Step(`^the agent sends a task to "office" without naming a worker$`, func() error {
				return call("swarm_dispatch", `{"relay":"office","tasks":[{"prompt":"summarize"}]}`)
			})
			sc.Step(`^the answer comes from the relay's own agent$`, func() error {
				if !strings.Contains(reply, `"text":"coordinator"`) {
					return fmt.Errorf("coordinator: %s", reply)
				}
				return nil
			})
			sc.Step(`^the controller delegates in the background without requesting a wake$`, func() error {
				return call("swarm_dispatch", `{"relay":"office","tasks":[{"node":"inner/west","prompt":"second"}],"background":true,"notify_on_finish":false}`)
			})
			sc.Step(`^the next turn can collect the worker's answer by task ID$`, func() error {
				var got struct {
					Results []struct {
						ID string `json:"task_id"`
					}
				}
				if json.Unmarshal([]byte(reply), &got) != nil || len(got.Results) != 1 || got.Results[0].ID == "" {
					return fmt.Errorf("background launch: %s", reply)
				}
				if err := call("background_wait", fmt.Sprintf(`{"task_id":%q}`, got.Results[0].ID)); err != nil {
					return err
				}
				if !strings.Contains(reply, `"text":"second"`) {
					return fmt.Errorf("worker answer: %s", reply)
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("swarm dispatch feature failed")
	}
}
