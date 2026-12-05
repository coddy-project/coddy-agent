package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestCompactSessionStandingInstructions(t *testing.T) {
	const once = "keep the failing test"
	for _, tc := range []struct{ name, settings, perCall, want string }{
		{"omitted", "{}", "", ""},
		{"empty", `instructions: ""`, once, once},
		{"whitespace", `instructions: " \t "`, once, once},
		{"standing only", `instructions: keep source dates`, "", "keep source dates"},
		{"standing and per-call", `instructions: keep source dates`, once, "keep source dates\n\nFor this compaction specifically:\n" + once},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var comp config.Compaction
			if err := yaml.Unmarshal([]byte(tc.settings), &comp); err != nil {
				t.Fatal(err)
			}
			st := seededCompactState(t, 3)
			// With two turns kept the original request summarizes the first exchange.
			want := buildCompactionRequest(st.GetMessages()[:2], tc.want)
			p := &compactCannedProvider{t: t, summary: "summary"}
			a := compactTestAgent(t, st, comp, p)
			if _, err := a.CompactSession(context.Background(), CompactOptions{Instructions: tc.perCall, Force: true}); err != nil {
				t.Fatal(err)
			}
			if len(p.requests) != 1 || !reflect.DeepEqual(p.requests[0], want) {
				t.Fatalf("got requests %#v, want one request %#v", p.requests, want)
			}
		})
	}
}

func TestStandingInstructionsStayOutOfPreCompactHook(t *testing.T) {
	record := filepath.Join(t.TempDir(), "event.json")
	p := &compactCannedProvider{t: t, summary: "summary"}
	a := hookedCompactAgent(t, seededCompactState(t, 3), p, record)
	a.cfg.Compaction.Instructions = "standing rule"
	if _, err := a.CompactSession(context.Background(), CompactOptions{Force: true, Instructions: "one-off"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var event struct {
		Instructions string `json:"custom_instructions"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	if event.Instructions != "one-off" {
		t.Fatalf("hook received custom_instructions %q", event.Instructions)
	}
}
