package session

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// offRow is a provider row switched off with providers[].enable: false.
func offRow() *bool {
	off := false
	return &off
}

// A switched-off provider keeps its models[] entries configured and offers none
// of them: the model lists of the session leave them out and a selection naming
// one of them falls back to the first model of an enabled row, the same place a
// selection the configuration no longer knows lands on.
func TestResolveModelIDSkipsDisabledProvider(t *testing.T) {
	cfg := &config.Config{
		Agent: config.Agent{Model: "paused/qwen"},
		Providers: []config.ProviderConfig{
			{Name: "live", Type: "openai"},
			{Name: "paused", Type: "openai", Enable: offRow()},
		},
		Models: []config.ModelEntry{
			{Model: "paused/qwen"},
			{Model: "live/qwen"},
		},
	}
	for _, tc := range []struct{ name, selected, want string }{
		{"an empty selection steps off the paused agent model", "", "live/qwen"},
		{"a selection of the paused row falls back to the first enabled row", "paused/qwen", "live/qwen"},
		{"a selection of an enabled row stays", "live/qwen", "live/qwen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveModelID(cfg, tc.selected); got != tc.want {
				t.Fatalf("ResolveModelID(%q) = %q, want %q", tc.selected, got, tc.want)
			}
		})
	}
	if got := configuredModelIDs(cfg); strings.Join(got, ",") != "live/qwen" {
		t.Fatalf("configuredModelIDs = %v, want the enabled row only", got)
	}

	// The session's own model selector reports what a chat runs on, which is
	// never a model of a switched-off row.
	state := &State{ID: "sess_1", CWD: "/tmp", Mode: ModeAgent, SelectedModelID: "paused/qwen"}
	if got := state.SessionModelID(cfg); got != "live/qwen" {
		t.Fatalf("SessionModelID = %q, want the first enabled row", got)
	}

	// With every row switched off there is no model to fall back to.
	cfg.Providers[0].Enable = offRow()
	if got := ResolveModelID(cfg, "live/qwen"); got != "" {
		t.Fatalf("ResolveModelID with every row off = %q, want empty", got)
	}
	if got := configuredModelIDs(cfg); len(got) != 0 {
		t.Fatalf("configuredModelIDs with every row off = %v, want none", got)
	}
}
