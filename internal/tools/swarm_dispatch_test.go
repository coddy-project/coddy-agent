//go:build swarm

package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func TestSwarmLocalDispatchDepthAndReload(t *testing.T) {
	old := swarm.PublishDispatcher(http.NotFoundHandler())
	var calls atomic.Int32
	stop := swarm.PublishDispatcher(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/swarm/nodes/west/v1/responses" || r.Header.Get(swarm.DispatchDepthHeader) != "2" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected mount request: %s %v", r.URL.Path, r.Header)
		}
		_, _ = w.Write([]byte(`{"id":"sess_west","status":"completed","output":[{"type":"text","text":"done"}]}`))
	}))
	defer stop()
	old()
	client := NewRegistryFor(&config.Config{Swarm: config.SwarmConfig{Enabled: true}})
	send := func(depth string) (string, error) {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		req.Header.Set(swarm.DispatchDepthHeader, depth)
		return client.Execute(swarm.DispatchContext(req), "swarm_dispatch", `{"tasks":[{"node":"west","prompt":"run"}]}`, &Env{})
	}
	if out, err := send("1"); err != nil || !strings.Contains(out, "sess_west") {
		t.Fatalf("remote coordinator: %s, %v", out, err)
	}
	for _, depth := range []string{"2", "-1", "garbage"} {
		if _, err := send(depth); err == nil {
			t.Fatalf("delegated again at depth %s", depth)
		}
	}
	stop()
	if _, err := send("1"); err == nil || calls.Load() != 1 {
		t.Fatalf("called a stopped relay: %v, %d calls", err, calls.Load())
	}
}

func TestSwarmToolPolicy(t *testing.T) {
	cfg := &config.Config{}
	cfg.Swarm.Join = []config.SwarmJoin{{Name: "local", PairingToken: "pair-only"}}
	plain := NewRegistryFor(cfg)
	for _, name := range []string{"swarm_peers", "swarm_message", "swarm_inbox"} {
		if _, ok := plain.Get(name); !ok || !slices.Contains(KnownToolNames(), name) {
			t.Errorf("missing peer tool: %s", name)
		}
	}
	cfg.Swarm.Enabled = true
	relay := NewRegistryFor(cfg)
	for _, name := range []string{"swarm_nodes", "swarm_dispatch"} {
		if _, ok := plain.Get(name); ok != (name == "swarm_dispatch") {
			t.Fatalf("unexpected join-only access to %s", name)
		}
		if _, err := plain.Execute(t.Context(), "swarm_dispatch", `{"join":"join:1","tasks":[{"node":"peer","prompt":"run"}]}`, &Env{}); err == nil || !strings.Contains(err.Error(), "scripts only") {
			t.Fatalf("join cannot start an agent turn: %v", err)
		}
		tool, ok := relay.Get(name)
		if !ok || !slices.Contains(KnownToolNames(), name) {
			t.Fatalf("not registered: %s", name)
		}
		if name == "swarm_dispatch" && (!tool.RequiresPermission || tool.ReadOnly) {
			t.Fatal("dispatch bypasses approval")
		}
	}
}

func TestSwarmRejectsUnsafeBatchBeforeSending(t *testing.T) {
	var called atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called.Store(true) }))
	defer srv.Close()
	client := swarmClient(srv.URL)
	for _, args := range []string{
		`{"relay":"http://attacker","tasks":[{"prompt":"task"}]}`,
		`{"relay":"office","tasks":[]}`,
		`{"relay":"office","tasks":[{"prompt":"task","node":"one"},{"prompt":"task","node":"x/../y"}]}`,
		`{"relay":"office","tasks":[{"prompt":"task","node":"x%2fy"}]}`,
		`{"relay":"office","tasks":[{"prompt":"task","session_id":"bad?id"}]}`,
		`{"relay":"office","tasks":[{"prompt":"  "}]}`,
		`{"relay":"office","tasks":[{"prompt":"task","nod":"typo"}]}`,
	} {
		if _, err := client.Execute(t.Context(), "swarm_dispatch", args, &Env{}); err == nil || called.Load() {
			t.Fatalf("sent invalid batch %s: %v", args, err)
		}
	}
	if _, err := client.Execute(t.Context(), "swarm_dispatch", `{"relay":"office","tasks":[{"prompt":"task"}]}`, &Env{SubagentDepth: 1}); err == nil || called.Load() {
		t.Fatalf("child dispatched: %v", err)
	}
}

func TestSwarmPartialFailureAndRedirect(t *testing.T) {
	var redirected atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/swarm/info":
			_, _ = w.Write([]byte(`{"swarm":true}`))
		case "/swarm/nodes/ok/v1/responses":
			_, _ = w.Write([]byte(`{"id":"sess_ok","status":"completed","output":[{"type":"text","text":"done"}]}`))
		case "/swarm/nodes/redirect/v1/responses":
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		case "/swarm/nodes/offline/v1/responses":
			http.Error(w, "sensitive error: client-token", http.StatusBadGateway)
		default:
			redirected.Store(true)
		}
	}))
	defer srv.Close()
	reply, err := swarmClient(srv.URL).Execute(t.Context(), "swarm_dispatch", `{"relay":"office","tasks":[{"node":"offline","prompt":"a"},{"node":"ok","prompt":"b"},{"node":"redirect","prompt":"c"}]}`, &Env{})
	if err != nil || redirected.Load() || !strings.Contains(reply, "done") || strings.Count(reply, `"error"`) != 2 || strings.Contains(reply, "client-token") {
		t.Fatalf("reply %s, error %v, redirected=%v", reply, err, redirected.Load())
	}
}

func TestSwarmDispatchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := swarmClient("http://127.0.0.1:1").Execute(ctx, "swarm_dispatch", `{"relay":"office","tasks":[{"prompt":"task"}]}`, &Env{}); err == nil {
		t.Fatal("ignored cancellation")
	}
}
