//go:build swarm

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func TestSwarmWorkerBackground(t *testing.T) {
	for _, tc := range []struct {
		name         string
		notify, stop bool
	}{
		{"wake", true, false}, {"wait", false, false}, {"cancel", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			release := make(chan struct{})
			called := make(chan struct{})
			withdraw := swarm.PublishDispatcher(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(swarm.DispatchDepthHeader) != "2" {
					t.Error("lost delegation depth")
				}
				close(called)
				select {
				case <-release:
					if _, err := fmt.Fprint(w, `{"id":"sess_worker","status":"completed","output":[{"type":"text","text":"report"}]}`); err != nil {
						t.Errorf("write worker response: %v", err)
					}
				case <-r.Context().Done():
				case <-ctx.Done():
					t.Error("worker was not stopped")
				}
			}))
			defer withdraw()
			pool := bgtask.New(bgtask.Config{})
			defer pool.StopAll()
			wake := make(chan bgtask.Snapshot, 1)
			pool.SubscribeKeyed(bgtask.WakeWatcherKey, func(s bgtask.Snapshot) {
				if s.Status.Finished() {
					wake <- s
				}
			})
			env := &Env{SessionID: "sess_parent", Background: pool, BackgroundEnabled: true, WakeableSession: true}
			args := `{"background":true,"tasks":[{"node":"lab","prompt":"do not store this prompt in the task label"}]}`
			if !tc.notify {
				args = strings.Replace(args, `"background":true`, `"background":true,"notify_on_finish":false`, 1)
			}
			client := NewRegistryFor(&config.Config{Swarm: config.SwarmConfig{Enabled: true}})
			turn, endTurn := context.WithCancel(ctx)
			req, _ := http.NewRequestWithContext(turn, http.MethodPost, "/v1/responses", nil)
			req.Header.Set(swarm.DispatchDepthHeader, "1")
			reply, err := client.Execute(swarm.DispatchContext(req), "swarm_dispatch", args, env)
			endTurn()
			var launch struct {
				Results []struct {
					ID   string `json:"task_id"`
					Wake bool   `json:"notify_on_finish"`
				}
			}
			if err != nil || json.Unmarshal([]byte(reply), &launch) != nil || len(launch.Results) != 1 || launch.Results[0].ID == "" || launch.Results[0].Wake != tc.notify {
				t.Fatalf("launch %s: %v", reply, err)
			}
			id := launch.Results[0].ID
			select {
			case <-called:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if tc.stop {
				if _, err := pool.Stop(env.SessionID, id); err != nil {
					t.Fatal(err)
				}
			} else {
				close(release)
			}
			snap, err := pool.Wait(ctx, env.SessionID, id, 4*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stop {
				if snap.Status != bgtask.StatusStopped {
					t.Fatal(snap.Status)
				}
				return
			}
			out, _, err := pool.Output(env.SessionID, id, 0)
			if err != nil || snap.Status != bgtask.StatusSucceeded || !strings.Contains(out, "report") || strings.Contains(snap.Label, "store") {
				t.Fatalf("output %q: %v, %v", out, snap, err)
			}
			select {
			case got := <-wake:
				if got.NotifyOnFinish != tc.notify || got.ID != id {
					t.Fatal(got)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
