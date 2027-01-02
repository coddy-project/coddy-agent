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

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func TestSwarmPeerBackgroundIntegration(t *testing.T) {
	for _, stop := range []bool{false, true} {
		name := "complete"
		if stop {
			name = "stop"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			entered := make(chan swarm.PeerEvalRequest, 1)
			canceled := make(chan struct{}, 1)
			release := make(chan struct{})
			unexpected := make(chan struct{}, 1)
			relay := func(label string, selected bool) *httptest.Server {
				return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
							case unexpected <- struct{}{}:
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
						entered <- req
						select {
						case <-release:
							_, _ = io.WriteString(w, `{"result":42}`)
						case <-r.Context().Done():
							canceled <- struct{}{}
						case <-ctx.Done():
						}
					default:
						http.NotFound(w, r)
					}
				}))
			}
			first := relay("first", true)
			defer first.Close()
			second := relay("second", false)
			defer second.Close()
			start := func(url string) *swarm.JoinSet {
				cfg := &config.Config{Swarm: config.SwarmConfig{Join: []config.SwarmJoin{{URL: url, Name: "agent", PairingToken: "pair", AdvertiseURL: "http://127.0.0.1:12345"}}}}
				set, err := swarm.StartJoins(ctx, cfg, swarm.StartJoinsOptions{Kind: swarm.KindAgent, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
				if err != nil {
					t.Fatal(err)
				}
				return set
			}
			one := start(first.URL)
			defer one.Stop()
			selector := ""
			for selector == "" {
				joins, _ := swarm.ListPeerJoins(ctx)
				for _, j := range joins {
					if j.Relay == "first" {
						selector = j.Join
					}
				}
				if selector == "" {
					select {
					case <-ctx.Done():
						t.Fatal("first registration did not become active")
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			pool := bgtask.New(bgtask.Config{})
			defer pool.StopAll()
			env := &Env{SessionID: "sess_peer", Background: pool, BackgroundEnabled: true, WakeableSession: true}
			cfg := &config.Config{Swarm: config.SwarmConfig{Join: []config.SwarmJoin{{Name: "agent", PairingToken: "pair"}}}}
			registry := NewRegistryFor(cfg)
			turn, endTurn := context.WithCancel(ctx)
			args := fmt.Sprintf(`{"join":%q,"tasks":[{"node":"lower/leaf","code":"return 42"}],"background":true,"notify_on_finish":false}`, selector)
			reply, err := registry.Execute(turn, "swarm_dispatch", args, env)
			endTurn()
			var launch struct {
				Results []struct {
					ID   string `json:"task_id"`
					Wake bool   `json:"notify_on_finish"`
				} `json:"results"`
			}
			if err != nil || json.Unmarshal([]byte(reply), &launch) != nil || len(launch.Results) != 1 || launch.Results[0].ID == "" || launch.Results[0].Wake {
				t.Fatalf("launch %s: %v", reply, err)
			}
			two := start(second.URL)
			defer two.Stop()
			secondOnline := false
			for !secondOnline {
				joins, _ := swarm.ListPeerJoins(ctx)
				for _, j := range joins {
					if j.Relay == "second" {
						secondOnline = true
						if j.Join == selector {
							t.Fatal("parents share a selector")
						}
					}
				}
				if !secondOnline {
					select {
					case <-ctx.Done():
						t.Fatal("second registration did not become active")
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			select {
			case req := <-entered:
				if req.To != "lower/leaf" || req.Code != "return 42" {
					t.Fatalf("unexpected request: %+v", req)
				}
			case <-ctx.Done():
				t.Fatal("evaluation did not reach selected parent")
			}
			id := launch.Results[0].ID
			if stop {
				if _, err := registry.Execute(ctx, "background_stop", fmt.Sprintf(`{"task_id":%q}`, id), env); err != nil {
					t.Fatal(err)
				}
				select {
				case <-canceled:
				case <-ctx.Done():
					t.Fatal("remote request context was not canceled")
				}
			} else {
				close(release)
			}
			snap, err := pool.Wait(ctx, env.SessionID, id, 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if stop {
				if snap.Status != bgtask.StatusStopped {
					t.Fatalf("status %v", snap.Status)
				}
			} else {
				out, _, err := pool.Output(env.SessionID, id, 0)
				if err != nil || snap.Status != bgtask.StatusSucceeded || !strings.Contains(out, "42") {
					t.Fatalf("output %q, status %v, error %v", out, snap.Status, err)
				}
			}
			select {
			case <-unexpected:
				t.Fatal("evaluation reached a different parent")
			default:
			}
		})
	}
}
