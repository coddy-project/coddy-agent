package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws/gitwstest"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/shell"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
)

func TestPromptCacheAppendOnlyRuntimeTodoRevision(t *testing.T) {
	a := turnContextAgent(t, t.Name())
	st := sessionStatePtr(a.state)
	defs := []llm.ToolDefinition{{Name: todo.ToolNamePlanRead}}
	sys := a.buildSystemPromptParts("agent", nil, defs)
	state := func(a *Agent) llm.ResponsesRuntimeTodo {
		t.Helper()
		got := a.buildRequestRuntimeContext(context.Background(), sys, defs, true).appendOnly
		if got == nil {
			t.Fatal("append-only runtime is missing")
		}
		return got.Todo
	}
	if got := state(a); got != (llm.ResponsesRuntimeTodo{}) {
		t.Fatalf("empty plan has runtime state: %+v", got)
	}
	rows := []acp.PlanEntry{{Content: "first", Status: "pending"}, {Content: "second", Status: "pending"},
		{Content: "third", Status: "in_progress"}, {Content: "fourth", Status: "completed"}, {Content: "fifth", Status: "failed"}}
	st.SetPlan(rows)
	first := state(a)
	if first.Revision == "" || first.Pending != 2 || first.InProgress != 1 || first.Completed != 1 || first.Other != 1 {
		t.Fatalf("wrong plan state: %+v", first)
	}
	if again := state(a); again != first {
		t.Fatalf("unchanged plan got a new state: %+v -> %+v", first, again)
	}
	normalized := append([]acp.PlanEntry(nil), rows...)
	normalized[0].Content = " first "
	normalized[0].ProviderID = "provider-only-id"
	st.SetPlan(normalized)
	if got := state(a); got != first {
		t.Fatalf("normalization or provider metadata changed the plan state: %+v -> %+v", first, got)
	}
	changed := append([]acp.PlanEntry(nil), rows...)
	changed[0].Content = "edited first"
	st.SetPlan(changed)
	edited := state(a)
	changed = append([]acp.PlanEntry(nil), changed...)
	changed[0], changed[1] = changed[1], changed[0]
	st.SetPlan(changed)
	reordered := state(a)
	for _, next := range []llm.ResponsesRuntimeTodo{edited, reordered} {
		if next.Revision == "" || next.Revision == first.Revision || edited.Revision == reordered.Revision {
			t.Fatalf("an edit or reorder reused an opaque revision: %q, %q, %q", first.Revision, edited.Revision, reordered.Revision)
		}
		next.Revision = first.Revision
		if next != first {
			t.Fatalf("same-count edit or reorder changed the counts: %+v -> %+v", first, next)
		}
	}
	fresh := NewAgent(a.cfg, st, nil, nil)
	if got := state(fresh); got != reordered {
		t.Fatalf("fresh agent reannounced an unchanged live checklist: %+v", got)
	}
	st.SetPlan(nil)
	if got := state(a); got != (llm.ResponsesRuntimeTodo{}) {
		t.Fatalf("cleared plan still has runtime state: %+v", got)
	}
	st.SetPlan(changed)
	if got := state(a); got.Revision == reordered.Revision || got.Revision == "" {
		t.Fatalf("restored plan reused its revision: %+v", got)
	}
}

func TestPromptCacheAppendOnlyRuntimeKeepsWorkspacePolicy(t *testing.T) {
	a := turnContextAgent(t, t.Name())
	st := sessionStatePtr(a.state)
	main, worktree := gitwstest.ProjectWithWorktree(t)
	gitwstest.Git(t, main, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	st.SetCWD(worktree)
	sys := a.buildSystemPromptParts("agent", nil, nil)
	ctx := context.Background()
	got := a.buildRequestRuntimeContext(ctx, sys, nil, true)
	if got.appendOnly == nil {
		t.Fatal("append-only runtime is missing for a linked checkout")
	}
	want := llm.ResponsesRuntimeWorkspace{UTC: sys.Clock.Format(time.RFC3339), CWD: worktree, Main: main, Branch: "main", Linked: true}
	if got.appendOnly.Workspace != want || !strings.Contains(got.instructions, worktreeGuidance) || got.appendOnlyInstructions != appendOnlyWorktreeGuidance {
		t.Fatalf("wrong linked workspace state or missing standing guidance: %+v", got)
	}
	st.SetSurfaceWorktree(true)
	if got := a.buildRequestRuntimeContext(ctx, sys, nil, true); got.appendOnly == nil || !strings.Contains(got.appendOnlyInstructions, webUIWorktreePrompt) || !strings.Contains(got.instructions, webUIWorktreePrompt) {
		t.Fatalf("explicit surface worktree policy was not preserved: %+v", got)
	}
	st.SetSurfaceWorktree(false)
	odd := filepath.Join(worktree, "odd path")
	if err := os.Mkdir(odd, 0o700); err != nil {
		t.Fatal(err)
	}
	st.SetCWD(odd)
	if got := a.buildRequestRuntimeContext(ctx, sys, nil, true); got.appendOnly == nil || got.appendOnly.Workspace.CWD != odd || !strings.Contains(got.userData, odd) || strings.Contains(got.instructions, odd) ||
		got.appendOnlyUserData == nil || *got.appendOnlyUserData != "" {
		t.Fatalf("workspace with spaces was not kept as a fact, or legacy authority changed: %+v", got)
	}
}

func TestPromptCacheAppendOnlyRuntimeUsesActualToolOffer(t *testing.T) {
	a := turnContextAgent(t, t.Name())
	st := sessionStatePtr(a.state)
	st.SetPlan([]acp.PlanEntry{{Content: "PLAN_DETAIL", Status: "pending"}})
	defs := []llm.ToolDefinition{{Name: todo.ToolNamePlanRead}}
	sys := a.buildSystemPromptParts("agent", nil, defs)
	ctx := context.Background()
	legacy := a.buildTurnRuntimeContext(sys, ctx)
	missing := a.buildRequestRuntimeContext(ctx, sys, nil, true)
	if missing.legacy != legacy.legacy || strings.Contains(missing.instructions, todo.ToolNamePlanRead) || !strings.Contains(missing.userData, "PLAN_DETAIL") ||
		missing.appendOnly != nil || missing.fallbackReason != "todo_reader_unavailable" || !strings.Contains(missing.legacy, "PLAN_DETAIL") {
		t.Fatalf("missing read tool did not preserve the legacy runtime: %+v", missing)
	}
	if got := a.buildRequestRuntimeContext(ctx, sys, defs, true); got.appendOnly == nil {
		t.Fatal("the actual request offered the checklist read tool but append-only runtime is missing")
	}

	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"read"}})
	if got := a.buildRequestRuntimeContext(ctx, sys, defs, true); got.appendOnly != nil || !strings.Contains(got.legacy, "PLAN_DETAIL") {
		t.Fatal("advertised but denied todo reader hid the checklist")
	}
	st.SetTurnRestriction(nil)
	withoutBuiltin := *sys
	withoutBuiltin.RuntimeCWD = false
	volatile := *sys
	volatile.Volatile = true
	for _, unsupported := range []*systemPromptBuild{&withoutBuiltin, &volatile} {
		if got := a.buildRequestRuntimeContext(ctx, unsupported, defs, true); got.appendOnly != nil {
			t.Fatalf("unsupported template enabled append-only runtime: %+v", got)
		}
	}
	st.SetPlan(nil)
	if got := a.buildRequestRuntimeContext(ctx, sys, nil, true); got.appendOnly == nil {
		t.Fatal("an empty checklist must not require its read tool")
	}
}

func TestPromptCacheAppendOnlyRuntimeSeparatesTransientData(t *testing.T) {
	a := turnContextAgent(t, t.Name())
	st := sessionStatePtr(a.state)
	st.SetSurfaceTurnContext("SURFACE_TEXT")
	a.firstPromptContext = []string{"HOOK_TEXT"}
	pool := bgtask.Default()
	t.Cleanup(func() {
		pool.StopSession(st.GetID())
		pool.ReleaseSession(st.GetID())
	})
	launch := func(label string, system bool) bgtask.Snapshot {
		t.Helper()
		row, err := pool.Launch(bgtask.Spec{SessionID: st.GetID(), Kind: bgtask.KindAgent, Label: label,
			ExpectedSeconds: 1, NotifyOnFinish: true, Agent: &bgtask.AgentInfo{Name: label, System: system}}, heldLaunch(t))
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	task := launch("TASK_LABEL", false)
	launch("SYSTEM_TASK", true)
	a.clock = func() time.Time { return task.StartedAt.Add(2 * time.Second) }
	defs := []llm.ToolDefinition{{Name: shell.ToolBackgroundList}}
	sys := a.buildSystemPromptParts("agent", nil, defs)
	ctx := context.Background()
	got := a.buildRequestRuntimeContext(ctx, sys, defs, true)
	if got.appendOnly == nil || len(got.appendOnly.Background) != 1 {
		t.Fatalf("expected only the running non-system task: %+v", got.appendOnly)
	}
	row := got.appendOnly.Background[0]
	if row != (llm.ResponsesRuntimeTask{ID: task.ID, Kind: string(bgtask.KindAgent), Status: string(bgtask.StatusRunning), NotifyOnFinish: true, Overdue: true}) {
		t.Fatalf("wrong task state: %+v", row)
	}
	data, err := json.Marshal(got.appendOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"SURFACE_TEXT", "HOOK_TEXT"} {
		if got.appendOnlyUserData == nil || strings.Count(*got.appendOnlyUserData, text) != 1 || strings.Count(got.userData, text) != 1 || strings.Contains(string(data), text) || strings.Contains(got.instructions, text) {
			t.Errorf("%q not confined to user data: %+v", text, got)
		}
	}
	for _, text := range []string{"TASK_LABEL", "SYSTEM_TASK", "elapsed", "wakes you"} {
		if strings.Contains(string(data)+got.userData, text) {
			t.Errorf("%q leaked into append-only runtime: %s %s", text, data, got.userData)
		}
	}
	if !strings.Contains(got.legacy, "TASK_LABEL") {
		t.Fatalf("legacy task details or external contributions changed: %+v", got)
	}
	if withoutList := a.buildRequestRuntimeContext(ctx, sys, nil, true); withoutList.appendOnly != nil {
		t.Fatalf("missing background_list did not preserve the existing lanes: %+v", withoutList)
	}
	output := []llm.ToolDefinition{{Name: shell.ToolBackgroundOutput}}
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{shell.ToolBackgroundOutput}})
	if got := a.buildRequestRuntimeContext(ctx, sys, append(defs, output...), true); got.appendOnly == nil || len(got.appendOnly.Background) != 1 {
		t.Fatal("authorized background_output must suffice even if background_list is denied")
	}
	if got := a.buildRequestRuntimeContext(ctx, sys, output, true); got.appendOnly == nil || len(got.appendOnly.Background) != 1 {
		t.Fatal("background_output alone can read details by task ID")
	}
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"read"}})
	if got := a.buildRequestRuntimeContext(ctx, sys, append(defs, output...), true); got.appendOnly != nil || !strings.Contains(got.legacy, "TASK_LABEL") {
		t.Fatal("advertised but denied task readers hid the task details")
	}
	st.SetTurnRestriction(nil)
	a.cfg.Paths.Home = t.TempDir()
	path := filepath.Join(a.cfg.Paths.Home, "hooks.json")
	a.cfg.Hooks.Files = []string{path}
	if err := os.WriteFile(path, []byte(`{"hooks":{"PreToolUse":[{"matcher":"background_list","hooks":[{"type":"command","command":"fixture-executable"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.resetHooks()
	if got := a.buildRequestRuntimeContext(ctx, sys, defs, true); got.appendOnly != nil || got.fallbackReason != "background_reader_unavailable" {
		t.Fatal("a hook can intercept the only offered task reader")
	}
	if got := a.buildRequestRuntimeContext(ctx, sys, append(defs, output...), true); got.appendOnly == nil {
		t.Fatal("an unaffected background_output should keep runtime details available")
	}
}
