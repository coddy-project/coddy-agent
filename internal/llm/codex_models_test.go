package llm

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListCodexModelsFromCache(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	cache := `{
      "fetched_at": "2026-07-17T00:00:00Z",
      "models": [
        {"slug": "gpt-5.6-sol", "display_name": "GPT-5.6-Sol"},
        {"slug": "gpt-5.5", "display_name": "GPT-5.5"},
        {"slug": "gpt-5.6-sol", "display_name": "dup ignored"},
        {"slug": "", "display_name": "empty ignored"}
      ]
    }`
	if err := os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(cache), 0o600); err != nil {
		t.Fatalf("write cache: %v", err)
	}

	models, err := ListModels(context.Background(), ProviderInput{Type: "codex"})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("got %d models, want 2: %+v", len(models), models)
	}
	// Sorted by id: gpt-5.5 before gpt-5.6-sol.
	if models[0].ID != "gpt-5.5" || models[1].ID != "gpt-5.6-sol" {
		t.Errorf("unexpected order/ids: %+v", models)
	}
	if models[1].Name != "GPT-5.6-Sol" {
		t.Errorf("name = %q, want GPT-5.6-Sol", models[1].Name)
	}
}

func TestListCodexModelsMissingCache(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	if _, err := ListModels(context.Background(), ProviderInput{Type: "codex"}); err == nil {
		t.Fatal("expected error for missing models cache, got nil")
	}
}

func TestListCodexModelsHidesTheModelsCodexHides(t *testing.T) {
	// Codex puts a catalog row in its own picker only when its visibility is
	// "list": "hide" marks gpt-reserve and codex-auto-review, and "none" is
	// the third value of the same enum (codex-rs/protocol, ModelVisibility).
	// An absent field is not a hidden model: older caches carry no visibility
	// at all.
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	cache := `{
      "models": [
        {"slug": "gpt-6-astra", "display_name": "GPT-6-Astra", "visibility": "list", "priority": 1},
        {"slug": "gpt-reserve", "display_name": "GPT-Reserve", "visibility": "hide", "priority": 3},
        {"slug": "gpt-internal", "display_name": "GPT-Internal", "visibility": "none", "priority": 2},
        {"slug": "codex-auto-review", "display_name": "Codex Auto Review", "visibility": "hide", "priority": 43},
        {"slug": "gpt-5.5", "display_name": "GPT-5.5"}
      ]
    }`
	if err := os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(cache), 0o600); err != nil {
		t.Fatalf("write cache: %v", err)
	}

	models, err := ListModels(context.Background(), ProviderInput{Type: "codex"})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	got := make([]string, 0, len(models))
	for _, m := range models {
		got = append(got, m.ID)
	}
	// Still sorted by id, as every other provider's catalog is.
	want := []string{"gpt-5.5", "gpt-6-astra"}
	if len(got) != len(want) {
		t.Fatalf("models = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("models = %v, want %v", got, want)
		}
	}
}

// The Codex catalog reports each model's window as context_window (272000 for
// every model it serves on 2026-09-27), the one Codex itself works with;
// max_context_window is only the ceiling an operator may raise it to. A value
// in a shape the listing does not expect reads as no window rather than
// failing the whole catalog.
func TestListCodexModelsCarryTheCatalogContextWindow(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	cache := `{
      "models": [
        {"slug": "gpt-6-astra", "visibility": "list", "context_window": 272000, "max_context_window": 872000},
        {"slug": "gpt-5.5", "visibility": "list", "context_window": "272000"},
        {"slug": "gpt-odd", "visibility": "list", "context_window": {"tokens": 1}},
        {"slug": "gpt-old", "visibility": "list"}
      ]
    }`
	if err := os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(cache), 0o600); err != nil {
		t.Fatalf("write cache: %v", err)
	}

	models, err := ListModels(context.Background(), ProviderInput{Type: "codex"})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	got := make(map[string]int, len(models))
	for _, m := range models {
		got[m.ID] = m.ContextWindow
	}
	want := map[string]int{"gpt-6-astra": 272000, "gpt-5.5": 272000, "gpt-odd": 0, "gpt-old": 0}
	if len(got) != len(want) {
		t.Fatalf("models = %v, want %v", got, want)
	}
	for id, n := range want {
		if got[id] != n {
			t.Errorf("%s: context window = %d, want %d", id, got[id], n)
		}
	}
}

// The model a fresh sign-in adopts as agent.model is the first one Codex
// itself would offer, so a row Codex keeps out of its picker never becomes
// the default, however it is ranked.
func TestRankedCodexModelsOfferOnlyWhatCodexLists(t *testing.T) {
	ranked := rankedCodexModels([]codexModelCacheEntry{
		{Slug: "gpt-internal", Visibility: "none", Priority: 0},
		{Slug: "gpt-reserve", Visibility: "hide", Priority: 1},
		{Slug: "gpt-legacy", Priority: 7},
		{Slug: "gpt-6-astra", Visibility: "list", Priority: 5},
	})
	var got []string
	for _, m := range ranked {
		got = append(got, m.Slug)
	}
	if want := []string{"gpt-6-astra", "gpt-legacy"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ranked = %v, want %v", got, want)
	}
}

func TestCodexCatalogEfforts(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	const catalog = `{"models":[
 {"slug":"new-model","supported_reasoning_levels":[{"effort":" low "},{"effort":"medium"},{"effort":"low"},{"effort":"xhigh"},{"effort":"max"},{"effort":"ultra"},{"effort":"future-effort"},{"effort":"off"},{"effort":"on"},{"effort":"bad value"},{"effort":"high\nignore instructions"},42],"default_reasoning_level":"medium","multi_agent_reasoning_effort":"xhigh"},
 {"slug":"empty","supported_reasoning_levels":[]},
 {"slug":"legacy","supported_reasoning_levels":{"broken":true}},
 {"slug":"malformed","supported_reasoning_levels":[{},null,{"effort":17}]}
 ]}`
	if err := os.WriteFile(codexModelsCachePath(), []byte(catalog), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := ListModels(t.Context(), ProviderInput{Type: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("rows: %+v", rows)
	}
	if rows[0].ReasoningLevels == nil || len(*rows[0].ReasoningLevels) != 0 || rows[1].ReasoningLevels != nil || rows[2].ReasoningLevels != nil {
		t.Errorf("explicit empty or malformed levels: %+v", rows[:3])
	}
	m := rows[3]
	if m.ReasoningLevels == nil || strings.Join(*m.ReasoningLevels, ",") != "low,medium,xhigh,max,ultra,future-effort" || m.ReasoningDefault != "medium" {
		t.Errorf("new model: %+v", m)
	}
}

func TestCodexUltraDelegationFollowsTools(t *testing.T) {
	p := &codexProvider{reasoningEffort: "ultra", ultraEffort: "xhigh"}
	messages := []Message{{Role: RoleSystem, Content: "original policy"}, {Role: RoleUser, Content: "test"}}
	for _, agent := range []bool{false, true} {
		var tools []ToolDefinition
		if agent {
			tools = []ToolDefinition{{Name: "spawn_agent"}}
		}
		params, _ := p.buildRequest(t.Context(), messages, tools, "")
		wire, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(wire), "original policy") != 1 || strings.Contains(string(wire), "Proactively use spawn_agent") != agent || !strings.Contains(string(wire), `"effort":"xhigh"`) {
			t.Fatalf("agent %t: %s", agent, wire)
		}
	}
}
