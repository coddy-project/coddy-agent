package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
)

func TestPromptCacheAppendOnlyHookPolicy(t *testing.T) {
	a := turnContextAgent(t, t.Name())
	a.cfg.Paths.Home = t.TempDir()
	path := filepath.Join(a.cfg.Paths.Home, "hooks.json")
	a.cfg.Hooks.Files = []string{path}
	st := sessionStatePtr(a.state)
	st.SetPlan([]acp.PlanEntry{{Content: "todo fixture detail", Status: "pending"}})
	defs := []llm.ToolDefinition{{Name: todo.ToolNamePlanRead}}
	sys := a.buildSystemPromptParts("agent", nil, defs)
	load := func(body string) turnRuntimeContext {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		a.resetHooks()
		return a.buildRequestRuntimeContext(t.Context(), sys, defs, true, nil)
	}
	const policy = `{"hooks":{"PreToolUse":[{"matcher":"websearch|webfetch|spawn_agent","hooks":[{"type":"command","command":"not-a-real-fixture-executable","failClosed":true}]}]}}`
	first := load(policy)
	if first.appendOnly == nil || first.appendOnlyAuthority == "" {
		t.Fatal("an unrelated trusted hook prevented append-only runtime")
	}
	if again := load("\n" + policy + "\n"); again.appendOnlyAuthority != first.appendOnlyAuthority {
		t.Fatal("equivalent policy changed the replay scope")
	}
	if reordered := load(strings.Replace(policy, "websearch|webfetch|spawn_agent", "webfetch, spawn_agent, websearch", 1)); reordered.appendOnlyAuthority != first.appendOnlyAuthority {
		t.Fatal("equivalent matcher alternatives changed the replay scope")
	}
	if changed := load(`{"hooks":{"PreToolUse":[{"matcher":"websearch","hooks":[{"type":"command","command":"another-fixture-executable"}]}]}}`); changed.appendOnly == nil || changed.appendOnlyAuthority == first.appendOnlyAuthority {
		t.Fatal("changed policy did not establish a fresh replay scope")
	}
	if blocked := load(`{"hooks":{"ToolExecute":[{"matcher":"^coddy_todo_.*read$","hooks":[{"type":"command","command":"not-a-real-fixture-executable"}]}]}}`); blocked.appendOnly != nil || blocked.fallbackReason != "todo_reader_unavailable" {
		t.Fatal("a hook can intercept the only runtime reader")
	}
	if post := load(`{"hooks":{"PostToolUse":[{"hooks":[{"type":"command","command":"not-a-real-fixture-executable"}]}]}}`); post.appendOnly != nil || post.fallbackReason != "todo_reader_unavailable" {
		t.Fatal("a post-hook could stop the turn before sending the details")
	}
	if async := load(`{"hooks":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"not-a-real-fixture-executable","async":true}]}]}}`); async.appendOnly == nil {
		t.Fatal("an observational asynchronous hook blocked the runtime reader")
	}
	if invalid := load(`{"hooks":`); invalid.appendOnly != nil || invalid.fallbackReason != "hook_policy_unknown" {
		t.Fatal("invalid policy allowed append-only runtime")
	}
}
