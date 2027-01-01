package agent

import (
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestGitToolPolicy(t *testing.T) {
	const name = "git_tool"
	tool, ok := tools.NewRegistry().Get(name)
	if !ok || !tool.RequiresPermission || tool.ReadOnly || !slices.Contains(tools.KnownToolNames(), name) {
		t.Fatal("expected a registered, permission-gated Git tool")
	}
	if ToolSetForMode("plan").Allows(name) || ToolSetForMode("ask").Allows(name) || session.NonAdminTurn().Allows(name) {
		t.Fatal("mixed Git tool available to read-only turns")
	}
	for _, d := range subagents.Bundled() {
		if d.Name == "explore" || d.Name == "general" {
			got := subagents.EffectiveTools([]string{name, "read"}, nil, d, subagentMandatoryExclusions)
			if slices.Contains(got, name) != (d.Name == "general") {
				t.Errorf("unexpected %s tools: %v", d.Name, got)
			}
		}
	}
}
