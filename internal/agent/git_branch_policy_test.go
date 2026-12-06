package agent

import (
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestGitBranchSubagentPolicy(t *testing.T) {
	registry := tools.NewRegistry()
	list := tools.GitBranchListTool()
	create := tools.GitBranchCreateTool()
	if list.RequiresPermission || !create.RequiresPermission {
		t.Fatal("incorrect branch tool permission requirements")
	}
	names := []string{"git_branch_list", "git_branch_create", "worktree_open", "worktree_exit"}
	for _, n := range names {
		if _, ok := registry.Get(n); !ok {
			t.Fatalf("missing tool %s", n)
		}
	}
	general := &subagents.Definition{}
	for _, mode := range []string{"agent", "plan", "ask"} {
		got := subagents.EffectiveTools(names, modeToolNames(mode, names), general, subagentMandatoryExclusions)
		if !slices.Contains(got, "git_branch_list") || slices.Contains(got, "git_branch_create") != (mode == "agent") || slices.Contains(got, "worktree_open") || slices.Contains(got, "worktree_exit") {
			t.Errorf("%s child tools: %v", mode, got)
		}
	}
	got := subagents.EffectiveTools([]string{"git_branch_list"}, nil, general, subagentMandatoryExclusions)
	if slices.Contains(got, "git_branch_create") {
		t.Fatal("child widened parent tool set")
	}
}
