package session

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestCodexColdSettings(t *testing.T) {
	for _, scope := range []string{"turn", "inline", "reload"} {
		t.Run(scope, func(t *testing.T) {
			t.Setenv("CODEX_HOME", t.TempDir())
			cfg := windowTestConfig(t.TempDir())
			cfg.Agent.Model = "oai/gpt-4o"
			m := newWindowTestManager(t, cfg, &windowListing{}, nil)
			ctx := t.Context()
			res, err := m.HandleSessionNew(ctx, acp.SessionNewParams{CWD: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			id := res.SessionID
			model, level := "cdx/gpt-5.6", "ultra"
			next := windowTestConfig(t.TempDir())
			next.Agent.Model = cfg.Agent.Model
			m.SetContextWindowLister(func(_ context.Context, in llm.ProviderInput) ([]llm.ModelEntry, error) {
				levels := []string{"high", "ultra"}
				if scope == "reload" && m.activeCfg() == cfg {
					// Simulate a reload while the old account's listing is in flight.
					m.ReplaceConfig(next)
					levels = []string{"high"}
				}
				return []llm.ModelEntry{{ID: "gpt-5.6", ReasoningLevels: &levels}}, nil
			}, nil)
			st := m.SessionByID(id)
			change := SettingsChange{Model: &model, Reasoning: &level}
			switch scope {
			case "turn":
				if _, err := m.ApplyTurnSettings(ctx, id, change); err != nil {
					t.Fatal(err)
				}
				if st.EffectiveReasoning(cfg) != level || st.SessionModelID(cfg) != cfg.Agent.Model {
					t.Fatal("turn switch lost the catalog choice or changed the session model")
				}
			case "inline":
				st.SetSelectedModelID(model)
				prompt := []acp.ContentBlock{{Type: "text", Text: "/reasoning ultra --once check"}}
				taken, err := m.TakeSettingsCommands(ctx, id, prompt, "command")
				if err != nil || len(taken.TurnChanges) != 1 || taken.TurnChanges[0].Reasoning == nil || *taken.TurnChanges[0].Reasoning != level {
					t.Fatalf("inline command: %+v, %v", taken, err)
				}
			case "reload":
				snap, err := m.ApplySessionSettings(ctx, id, change)
				if err != nil || snap.Reasoning != level {
					t.Fatalf("new account selection = %q, %v", snap.Reasoning, err)
				}
			}
		})
	}
}
