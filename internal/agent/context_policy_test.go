package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type catalogProvider struct {
	pairingProvider
	offers  [][]llm.ToolDefinition
	prompts []string
}

func (p *catalogProvider) Stream(_ context.Context, messages []llm.Message, defs []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	p.offers = append(p.offers, defs)
	p.prompts = append(p.prompts, messages[0].Content)
	if len(p.offers) == 1 {
		call := llm.ToolCall{ID: "discover", Name: "tool_search", InputJSON: `{"query":"grep"}`}
		onChunk(llm.StreamChunk{ToolCall: &call})
		return &llm.Response{ToolCalls: []llm.ToolCall{call}, StopReason: "tool_use"}, nil
	}
	onChunk(llm.StreamChunk{TextDelta: "done"})
	return &llm.Response{Content: "done", StopReason: "end_turn"}, nil
}

func TestContextPolicyDiscoveryAndReset(t *testing.T) {
	st := &session.State{ID: "sess_catalog", Mode: session.ModeAgent, CWD: t.TempDir(), SessionDir: t.TempDir()}
	p := &catalogProvider{}
	a := newPairingAgent(p, st, resumePermissionSender{})
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"read", "grep", "glob", "tool_search"}})
	off := false
	ctx := WithContextPolicy(t.Context(), st.ID, ContextPolicy{
		Catalog:      &CatalogOptions{Strategy: "lazy", AlwaysInclude: []string{"read", "write"}},
		Profile:      &PromptProfile{ID: "demo", Inherit: &off, IncludeSkills: &off, System: "Profile marker."},
		Descriptions: map[string]ToolPresentation{"read": {Description: "Short read", CompactSchema: true}},
	})
	run := func(ctx context.Context) {
		t.Helper()
		if _, err := a.Run(ctx, []acp.ContentBlock{{Type: "text", Text: "test"}}); err != nil {
			t.Fatal(err)
		}
	}
	run(ctx)
	if len(p.offers) != 2 || len(p.offers[0]) != 2 || !offersTool(p.offers[0], "tool_search") || !offersTool(p.offers[0], "read") || len(p.offers[1]) != 3 || !offersTool(p.offers[1], "grep") {
		t.Fatalf("offers: %v", p.offers)
	}
	for _, d := range p.offers[0] {
		if d.Name == "read" && d.Description != "Short read" {
			t.Fatal(d.Description)
		}
	}
	if !strings.Contains(p.prompts[0], "Profile marker.") || strings.Contains(p.prompts[0], "### File operations") || !strings.Contains(p.prompts[0], "You are Coddy") {
		t.Fatal(p.prompts[0])
	}
	st.SetTurnRestriction(nil)
	run(t.Context())
	if len(p.offers) != 3 || !offersTool(p.offers[2], "write") || offersTool(p.offers[2], "tool_search") || strings.Contains(p.prompts[2], "Profile marker.") || !strings.Contains(p.prompts[2], "### File operations") {
		t.Fatal("policy leaked into a later turn")
	}
}

func TestContextPolicySchemaIsACopy(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","maximum":9007199254740993,"description":"verbose","required":["description"],"properties":{"description":{"type":"string","description":"annotation","enum":["a"]}}}`)
	projected, _ := json.Marshal(compactToolSchema(schema))
	if string(projected) != `{"maximum":9007199254740993,"properties":{"description":{"enum":["a"],"type":"string"}},"required":["description"],"type":"object"}` || !strings.Contains(string(schema), "annotation") {
		t.Fatalf("schema: %s, original: %s", projected, schema)
	}
}

func TestContextPolicyNoToolsNoDiscovery(t *testing.T) {
	a := newModeToolsAgent(t, session.ModeAgent)
	st := sessionStatePtr(a.state)
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{}})
	a.startCatalog(WithContextPolicy(t.Context(), st.ID, ContextPolicy{Catalog: &CatalogOptions{Strategy: "lazy"}}))
	if defs := a.currentToolDefinitions("agent"); len(defs) > 0 {
		t.Fatal(defs)
	}
	if a.catalog.discovery("tool_search") {
		t.Fatal("empty catalog allows discovery")
	}
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"read"}})
	if defs := a.currentToolDefinitions("agent"); len(defs) != 1 || defs[0].Name != "read" {
		t.Fatal("discovery cannot override an explicit tool list", defs)
	}
}
