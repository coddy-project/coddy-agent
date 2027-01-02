//go:build swarm

package swarmtools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestSwarmDispatchScript(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/swarm/info":
			_, _ = fmt.Fprint(w, `{"swarm":true}`)
		case "/swarm/nodes/lower/swarm/nodes/leaf/coddy/swarm/evals":
			var in map[string]any
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-token" || json.NewDecoder(r.Body).Decode(&in) != nil || len(in) != 2 || in["code"] != "return [1,2]" || in["timeout_seconds"] != float64(3) {
				t.Error("unexpected script body or headers")
			}
			_, _ = fmt.Fprint(w, `{"result":[1,2]}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer s.Close()
	c := clients{remotes: []config.HTTPRemote{{Name: "hub", URL: s.URL, Token: "test-token"}}}
	for _, args := range []string{
		`{"relay":"hub","join":"join:1","tasks":[{"node":"leaf","code":"return 42"}]}`,
		`{"relay":"hub","tasks":[{"node":"leaf","prompt":"ok"},{"node":"leaf","prompt":"bad","code":"return 0"}]}`,
		`{"relay":"hub","tasks":[{"node":"leaf","code":"return 0","session_id":"sess_abc"}]}`,
		`{"relay":"hub","tasks":[{"code":"return 42"}]}`,
		`{"relay":"hub","tasks":[{"node":"leaf","code":"return 0","timeout_seconds":0}]}`,
		`{"relay":"hub","tasks":[{"node":"leaf","Code":"return 1"}]}`,
		`{"relay":"hub","tasks":[{"node":"leaf","code":"return 1","code":"return 2"}]}`,
	} {
		if _, err := c.dispatch(t.Context(), args, &tooling.Env{}); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	if _, err := c.dispatch(t.Context(), `{"relay":"hub","tasks":[{"node":"lower/leaf","code":"return 42"}]}`, nil); err == nil {
		t.Fatal("dispatch without an agent environment")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid batch sent requests")
	}
	got, err := c.dispatch(t.Context(), `{"relay":"hub","tasks":[{"node":"lower/leaf","code":"return [1,2]","timeout_seconds":3}]}`, &tooling.Env{})
	if err != nil || got != `{"results":[{"node":"lower/leaf","text":"[1,2]"}]}` {
		t.Fatalf("dispatch: %s %v", got, err)
	}
}
