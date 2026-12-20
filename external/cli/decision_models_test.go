//go:build cli

package cli

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestConsoleModelIDsExcludeDecisionOnlyModels(t *testing.T) {
	cfg := &config.Config{Models: []config.ModelEntry{
		{Model: "local/chat"},
		{Model: "local/decision", Decisions: &config.DecisionsModelOptions{Enable: true, API: "systemone", Only: true}},
	}}
	a := &App{}
	a.cfgAt.Store(cfg)

	ids := a.modelIDs()
	if !slices.Equal(ids, []string{"local/chat"}) {
		t.Fatalf("modelIDs = %v, want only the chat model", ids)
	}
}

func TestConsoleAdvertisedModelsExcludeDecisionOnlyPreserveHybridAndRemote(t *testing.T) {
	cfg := &config.Config{Models: []config.ModelEntry{
		{Model: "local/decision", Decisions: &config.DecisionsModelOptions{Enable: true, API: "systemone", Only: true}},
		{Model: "local/hybrid", Decisions: &config.DecisionsModelOptions{Enable: true, API: "decisions"}},
	}}
	a := &App{configOpts: []acp.ConfigOption{{ID: "model", Options: []acp.ConfigOptionValue{
		{Value: "local/decision"}, {Value: "local/hybrid"}, {Value: "remote/chat"},
	}}}}
	a.cfgAt.Store(cfg)
	if got, want := a.modelIDs(), []string{"local/hybrid", "remote/chat"}; !slices.Equal(got, want) {
		t.Fatalf("modelIDs = %v, want %v", got, want)
	}
}

func TestProviderSetupPreservesDecisionsMetadata(t *testing.T) {
	run := &providerSetupRun{preset: preset(t, "compatible"), apiBase: "https://api.example.test/v1"}
	listed := &llm.ModelEntry{
		ID: "hybrid",
		Decisions: &config.DecisionsModelOptions{
			Enable: true,
			API:    "decisions",
		},
	}
	cmds, _ := providerSetupCommands(&config.Config{}, run, "custom/hybrid", listed)
	raw, ok := valueAt(cmds, "models[model=custom/hybrid]")
	if !ok {
		t.Fatalf("no model row staged: %v", paths(cmds))
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatal(err)
	}
	decisions, ok := row["decisions"].(map[string]any)
	if !ok || decisions["enable"] != true || decisions["api"] != "decisions" || decisions["detected"] != true {
		t.Fatalf("decisions metadata not preserved: %s", raw)
	}
	if model, ok := valueAt(cmds, "agent.model"); !ok || model != "custom/hybrid" {
		t.Fatalf("hybrid agent.model = %q, present %v", model, ok)
	}
}

func TestProviderSetupDoesNotChooseDecisionOnlyModelAsAgent(t *testing.T) {
	run := &providerSetupRun{preset: preset(t, "compatible"), apiBase: "https://api.example.test/v1"}
	listed := &llm.ModelEntry{
		ID: "decision",
		Decisions: &config.DecisionsModelOptions{
			Enable: true,
			API:    "systemone",
			Only:   true,
		},
	}
	cmds, _ := providerSetupCommands(&config.Config{}, run, "custom/decision", listed)
	if _, ok := valueAt(cmds, "agent.model"); ok {
		t.Fatalf("decision-only model became agent.model: %v", paths(cmds))
	}
	raw, ok := valueAt(cmds, "models[model=custom/decision]")
	if !ok {
		t.Fatalf("decision model row itself was not staged: %v", paths(cmds))
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatal(err)
	}
	decisions, ok := row["decisions"].(map[string]any)
	if !ok || decisions["only"] != true {
		t.Fatalf("decisions only metadata not preserved: %s", raw)
	}
}

func TestProviderSetupExistingDecisionOnlyDoesNotBecomeAgent(t *testing.T) {
	run := &providerSetupRun{preset: preset(t, "compatible"), apiBase: "https://api.example.test/v1"}
	cfg := &config.Config{Models: []config.ModelEntry{{Model: "custom/decision", Decisions: &config.DecisionsModelOptions{Enable: true, API: "systemone", Only: true}}}}
	cmds, _ := providerSetupCommands(cfg, run, "custom/decision", nil)
	if _, ok := valueAt(cmds, "agent.model"); ok {
		t.Fatalf("existing decision-only model became agent.model: %v", paths(cmds))
	}
	if _, ok := valueAt(cmds, "models[model=custom/decision]"); ok {
		t.Fatalf("existing model row was replaced: %v", paths(cmds))
	}
}

func TestProviderSetupDoesNotDefaultUnclassifiedDecisionSelection(t *testing.T) {
	run := &providerSetupRun{preset: preset(t, "compatible"), apiBase: "https://api.example.test/v1"}
	cfg := &config.Config{Decisions: config.DecisionsConfig{Model: "custom/decision"}}
	cmds, _ := providerSetupCommands(cfg, run, "custom/decision", nil)
	if _, ok := valueAt(cmds, "agent.model"); ok {
		t.Fatalf("unclassified decision selection became agent.model: %v", paths(cmds))
	}
}
