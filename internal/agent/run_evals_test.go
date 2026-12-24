package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks/hooktest"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestEvalComputerUsePermission(t *testing.T) {
	if !tools.ComputerUseBuilt {
		t.Skip("built without desktop support")
	}
	st := &session.State{ID: "sess_eval", CWD: t.TempDir(), Mode: session.ModeAgent}
	sender := &bddHTTPPermissionSender{answer: "reject"}
	a := NewAgent(&config.Config{ComputerUse: config.DefaultComputerUseConfig()}, st, sender, nil)
	calls := 0
	a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: tools.ToolComputerUse}, RequiresPermission: true,
		Execute: func(context.Context, string, *tools.Env) (string, error) { calls++; return "frame", nil }})
	const step = `await tools.call("computer_use",{action:"screenshot"});`
	env := a.buildToolEnv("agent", "")
	tc := llm.ToolCall{ID: "test", Name: tools.ToolRunEvals, InputJSON: `{"computer_use":true,"code":"return await tools.call('computer_use',{action:'screenshot'})"}`}
	if _, err := a.executeToolCall(t.Context(), tc, env, "agent", st.ID, false); err != nil || len(sender.requests) != 1 || calls != 0 {
		t.Fatalf("denied script: prompts=%d calls=%d err=%v", len(sender.requests), calls, err)
	}
	st.SetPermissionMode(config.PermModeBypass)
	for _, mode := range []string{"ask", "plan", "agent"} {
		limit := 1
		if mode == "agent" {
			limit = 0
		}
		if _, err := a.evalRunnerWithDesktop(mode, env, limit)(t.Context(), step, 10); err == nil || calls != 0 {
			t.Fatalf("unapproved access in %s: %v", mode, err)
		}
	}
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{tools.ToolRunEvals}})
	if _, err := a.evalRunnerWithDesktop("agent", env, 1)(t.Context(), step, 10); err == nil || calls != 0 {
		t.Fatal("escaped restricted turn")
	}
	st.SetTurnRestriction(nil)
	if _, err := a.evalRunnerWithDesktop("agent", env, 1)(t.Context(), step+step, 10); err == nil || calls != 1 {
		t.Fatalf("expected one action, got %d: %v", calls, err)
	}
	st.SetPermissionMode(config.PermModeAsk)
	extension, _ := a.registry.Get(tools.ToolComputerUse)
	extension.Execute = func(context.Context, string, *tools.Env) (string, error) {
		calls++
		return "", errors.New("lost focus")
	}
	const retry = `try {await computer.screenshot()} catch {} return await computer.click(2,3)`
	if _, err := a.evalRunnerWithDesktop("agent", env, 2)(t.Context(), retry, 10); err == nil || calls != 2 {
		t.Fatalf("continued after focus loss: calls=%d, %v", calls, err)
	}
	extension.Source = "custom"
	if _, err := a.evalRunnerWithDesktop("agent", env, 1)(t.Context(), step, 10); err == nil || calls != 2 || a.desktopLimit(tc) > 0 {
		t.Fatal("an extension inherited the desktop permission")
	}
}

func TestEvalComputerUseScriptsDisabledRejectToolsCall(t *testing.T) {
	if !tools.ComputerUseBuilt {
		t.Skip("built without desktop support")
	}
	cfg := &config.Config{ComputerUse: config.DefaultComputerUseConfig()}
	cfg.ComputerUse.Scripts.AllowScripts = false
	st := &session.State{ID: "sess_eval_scripts_disabled", CWD: t.TempDir(), Mode: session.ModeAgent}
	st.SetPermissionMode(config.PermModeBypass)
	sender := &bddHTTPPermissionSender{answer: "allow"}
	a := NewAgent(cfg, st, sender, nil)
	calls := 0
	a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: tools.ToolComputerUse}, RequiresPermission: true,
		Execute: func(context.Context, string, *tools.Env) (string, error) { calls++; return "frame", nil }})
	const script = `return await tools.call("computer_use",{action:"screenshot"})`
	if _, err := a.evalRunner("agent", a.buildToolEnv("agent", ""))(t.Context(), script, 10); err == nil {
		t.Fatal("raw tools.call bypassed disabled scripts")
	}
	if calls != 0 || len(sender.requests) != 0 {
		t.Fatalf("disabled scripts prompted or executed: calls=%d prompts=%d", calls, len(sender.requests))
	}
}

func TestEvalComputerUseConfiguredDefaultBudgetAndPermission(t *testing.T) {
	if !tools.ComputerUseBuilt {
		t.Skip("built without desktop support")
	}
	cfg := &config.Config{ComputerUse: config.DefaultComputerUseConfig()}
	cfg.ComputerUse.Scripts.MaxActions = 4
	cfg.ComputerUse.Scripts.DefaultActions = 3
	st := &session.State{ID: "sess_eval_budget", CWD: t.TempDir(), Mode: session.ModeAgent}
	sender := &bddHTTPPermissionSender{answer: "reject"}
	a := NewAgent(cfg, st, sender, nil)
	a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: tools.ToolComputerUse}, RequiresPermission: true,
		Execute: func(context.Context, string, *tools.Env) (string, error) {
			t.Fatal("rejected script executed")
			return "", nil
		}})
	call := llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals,
		InputJSON: `{"computer_use":true,"code":"return await computer.screenshot()"}`}
	if got := a.desktopLimit(call); got != 3 {
		t.Fatalf("default budget=%d, want 3", got)
	}
	call.InputJSON = `{"computer_use":true,"max_actions":4,"code":"return await computer.screenshot()"}`
	if got := a.desktopLimit(call); got != 4 {
		t.Fatalf("explicit budget=%d, want 4", got)
	}
	call.InputJSON = `{"computer_use":true,"max_actions":5,"code":"return await computer.screenshot()"}`
	if got := a.desktopLimit(call); got != 0 {
		t.Fatalf("over-budget call accepted with %d actions", got)
	}
	call.InputJSON = `{"computer_use":true,"code":"return await computer.screenshot()"}`
	if _, err := a.executeToolCall(t.Context(), call, a.buildToolEnv("agent", ""), "agent", st.ID, false); err != nil {
		t.Fatalf("rejected permission returned an execution error: %v", err)
	}
	if len(sender.requests) != 1 {
		t.Fatalf("permission prompts=%d, want 1", len(sender.requests))
	}
	prompt := sender.requests[0].ToolCall.Content[0].Content.Text
	if !strings.Contains(prompt, "Allow up to 3 desktop calls") {
		t.Fatalf("permission prompt %q does not use configured default budget", prompt)
	}
}

func TestEvalUnavailableComputerUseRejectsBeforePermission(t *testing.T) {
	if !tools.ComputerUseBuilt {
		t.Skip("built without desktop support")
	}
	for _, tc := range []struct {
		name     string
		mode     session.Mode
		toolset  bool
		subagent bool
	}{
		{name: "toolset", mode: session.ModeAgent, toolset: true},
		{name: "plan", mode: session.ModePlan},
		{name: "ask", mode: session.ModeAsk},
		{name: "subagent", mode: session.ModeAgent, subagent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &session.State{ID: "sess_eval_" + tc.name, CWD: t.TempDir(), Mode: tc.mode}
			// Availability is decided before approval, even in the strongest bypass mode.
			st.SetPermissionMode(config.PermModeBypass)
			cfg := &config.Config{ComputerUse: config.DefaultComputerUseConfig()}
			cfg.ComputerUse.Enable = true
			if tc.toolset {
				st.SetSelectedToolset("no-desktop")
				cfg.Toolsets = []config.Toolset{{Name: "no-desktop", Tools: []string{tools.ToolRunEvals}}}
			}
			if tc.subagent {
				st.SetSubagentMeta(session.SubagentMeta{Tools: []string{tools.ToolRunEvals}})
			}
			sender := &bddHTTPPermissionSender{answer: "allow"}
			a := NewAgent(cfg, st, sender, nil)
			calls := 0
			a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: tools.ToolComputerUse}, RequiresPermission: true,
				Execute: func(context.Context, string, *tools.Env) (string, error) { calls++; return "frame", nil }})
			call := llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals,
				InputJSON: `{"computer_use":true,"code":"return await tools.call('computer_use',{action:'screenshot'})"}`}
			result, err := a.executeToolCall(t.Context(), call, a.buildToolEnv(string(tc.mode), ""), string(tc.mode), st.ID, false)
			if err == nil || !strings.Contains(err.Error(), "unavailable") {
				t.Fatalf("expected unavailable desktop refusal, got %q, %v", result, err)
			}
			if len(sender.requests) != 0 {
				t.Fatalf("permission prompts = %d, want none before availability refusal", len(sender.requests))
			}
			if calls != 0 {
				t.Fatalf("approval bypassed desktop availability: %d calls", calls)
			}
		})
	}
}

func TestEvalToolAccess(t *testing.T) {
	st := &session.State{ID: "sess_eval", CWD: t.TempDir(), Mode: session.ModeAgent}
	if err := os.WriteFile(filepath.Join(st.CWD, "note.txt"), []byte("private text"), 0600); err != nil {
		t.Fatal(err)
	}
	st.MCPFilterFactory = func() func(string, string) bool { return func(string, string) bool { return false } }
	st.AddSessionMCPClient(mcp.NewStaticClient("demo", []mcp.ToolInfo{{Name: "hidden"}}))
	a := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
	const name = "run_evals_tool"
	if _, ok := a.registry.Get(name); !ok {
		t.Fatal("run_evals_tool missing from registry")
	}
	for _, mode := range []string{"agent", "ask", "plan"} {
		offered := slices.ContainsFunc(a.currentToolDefinitions(mode), func(def llm.ToolDefinition) bool { return def.Name == name })
		if !offered {
			t.Errorf("%s offered in %s: %t", name, mode, offered)
		}
	}
	ctx := context.WithValue(t.Context(), extensionToolCallStackKey{}, []string{name})
	tc := llm.ToolCall{ID: "extension", Name: name, InputJSON: `{"code":"return await tools.call('read',{path:'note.txt'})"}`}
	if _, err := a.executeToolCall(ctx, tc, a.buildToolEnv("agent", ""), "agent", st.ID, false); err == nil || !strings.Contains(err.Error(), "requires an agent turn") {
		t.Errorf("extension grant delegated to script: %v", err)
	}
	invoke := func(code string) (string, error) {
		b, err := json.Marshal(map[string]string{"code": code})
		if err != nil {
			t.Fatal(err)
		}
		return a.executeToolCall(t.Context(), llm.ToolCall{ID: "eval", Name: name, InputJSON: string(b)}, a.buildToolEnv("agent", ""), "agent", st.ID, false)
	}
	const read = `return (await tools.call('read',{path:'note.txt'})).includes('private text')`
	if out, err := invoke(read); err != nil || out != "true" {
		t.Fatalf("read: %q, %v", out, err)
	}
	for _, tool := range []string{name, "config_set", "worktree_open", "demo__hidden", "unknown"} {
		if _, err := invoke(`return await tools.call('` + tool + `',{})`); err == nil || !strings.Contains(err.Error(), tool) {
			t.Errorf("expected refusal of %s, got %v", tool, err)
		}
	}
	for _, call := range []string{
		`'run_command',{command:'echo hello'}`,
		`'write',{path:'note.txt',content:'changed'}`,
		`'http_request',{url:'http://localhost/'}`,
	} {
		if _, err := invoke(`return await tools.call(` + call + `)`); err == nil || !strings.Contains(err.Error(), "requires approval") {
			t.Errorf("expected approval gate for %s, got %v", call, err)
		}
	}
	if _, err := invoke(`return await tools.call('webfetch',{url:'http://localhost/'})`); err == nil || !strings.Contains(err.Error(), "localhost") {
		t.Errorf("webfetch did not apply its URL guard: %v", err)
	}
	a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: "sample_extension"}, Source: "sample",
		Execute: func(_ context.Context, _ string, env *tools.Env) (string, error) {
			return `{"value":42}`, nil
		},
	})
	if got, err := invoke(`return JSON.parse(await tools.call('sample_extension',{})).value`); err != nil || got != "42" {
		t.Errorf("extension: %q, %v", got, err)
	}
	st.AddCommandGrantIfNew("echo hello")
	const command = `return (await tools.call('run_command',{command:'echo hello'})).includes('hello')`
	if got, err := invoke(command); err != nil || got != "true" {
		t.Errorf("granted command: %q, %v", got, err)
	}
	st.SetTurnRestriction(&session.TurnRestriction{AskAlways: true, AllowedTools: []string{name, "run_command"}})
	if _, err := invoke(command); err == nil || !strings.Contains(err.Error(), "requires approval") {
		t.Errorf("restricted turn reused a command grant: %v", err)
	}
	st.SetTurnRestriction(nil)
	st.MCPFilterFactory = nil
	if _, err := invoke(`return await tools.call('demo__invented',{})`); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Errorf("unlisted method: %v", err)
	}
	a.offer = &toolOffer{toolset: &config.Toolset{Name: "eval-only", Tools: []string{name}}}
	if _, err := invoke(read); err == nil {
		t.Error("escaped toolset")
	}
	a.offer = nil
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{name}})
	if _, err := invoke(read); err == nil {
		t.Error("escaped restricted turn")
	}
	st.SetTurnRestriction(nil)
	a.subagent = &session.SubagentMeta{Tools: []string{name}}
	if _, err := invoke(read); err == nil {
		t.Error("escaped child tools")
	}
}

func TestEvalRespectsSelectedToolset(t *testing.T) {
	for _, preset := range []config.Toolset{
		{Name: "explicit", Tools: []string{tools.ToolRunEvals, "touch"}},
		{Name: "excluded", DisallowedTools: []string{"write", "demo__hidden"}},
	} {
		t.Run(preset.Name, func(t *testing.T) {
			st := &session.State{ID: "sess_eval", CWD: t.TempDir(), Mode: session.ModeAgent}
			st.AddSessionMCPClient(mcp.NewStaticClient("demo", []mcp.ToolInfo{{Name: "hidden"}}))
			st.SetSelectedToolset(preset.Name)
			st.SetPermissionMode(config.PermModeBypass)
			a := NewAgent(&config.Config{Toolsets: []config.Toolset{preset}}, st, resumePermissionSender{}, nil)
			a.setToolOffer(llmTransport{model: "fake/model"})
			code := `
await tools.call('touch', {path:'allowed.txt'});
return await parallelMap(['write','demo__hidden'], 2, async name => {
  try { await tools.call(name, {path:'blocked.txt',content:'no'}); }
  catch (e) { return String(e); }
  return 'unexpected success';
});`
			got, err := a.evalRunner("agent", a.buildToolEnv("agent", ""))(t.Context(), code, 10)
			var refusals []string
			if err != nil || json.Unmarshal([]byte(got), &refusals) != nil || len(refusals) != 2 {
				t.Fatalf("eval: %s, %v", got, err)
			}
			for i, name := range []string{"write", "demo__hidden"} {
				if !strings.Contains(refusals[i], name) || !strings.Contains(refusals[i], `toolset "`+preset.Name+`"`) {
					t.Errorf("missing toolset refusal for %s: %s", name, refusals[i])
				}
			}
			if _, err := os.Stat(filepath.Join(st.CWD, "allowed.txt")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(st.CWD, "blocked.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("excluded write reached the workspace: %v", err)
			}
		})
	}
}

func TestEvalToolHooks(t *testing.T) {
	for _, decision := range []string{"deny", "ask"} {
		t.Run(decision, func(t *testing.T) {
			var s hooksFeatureState
			if err := s.reset(); err != nil {
				t.Fatal(err)
			}
			defer s.close()
			var err error
			want := "eval denied"
			if decision == "deny" {
				err = s.hookExitsTwo("PreToolUse", "read", want)
			} else {
				err = s.hookAsks("PreToolUse", "read")
				want = "requires approval"
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := s.agentSession(); err != nil {
				t.Fatal(err)
			}
			if err := s.runTurn(llm.ToolCall{ID: "eval", Name: "run_evals_tool", InputJSON: `{"code":"return await tools.call('read',{path:'note.txt'})"}`}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(s.results["eval"], want) {
				t.Fatalf("want %q, got %q", want, s.results["eval"])
			}
		})
	}
}

func TestEvalToolHookContextPreservesValues(t *testing.T) {
	var s hooksFeatureState
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		for _, name := range []string{"read", "beta__plan"} {
			if err := s.hookAddsContext(event, name, "operator note"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.agentSession(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.cwd, "note.txt"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := (&evalScenario{calls: make(map[string][]map[string]string)}).server("beta", "plan")
	defer srv.Close()
	client, err := mcp.NewHTTPClient(t.Context(), "beta", srv.URL, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	s.sess.AddSessionMCPClient(client)
	if err := s.runTurn(llm.ToolCall{ID: "eval", Name: "run_evals_tool", InputJSON: `{"code":"const plan = await tools.call('beta__plan',{}); return [plan.id,await tools.call('read',{path:'note.txt'})]"}`}); err != nil {
		t.Fatal(err)
	}
	if got := s.results["eval"]; got != `["gold","original"]` {
		t.Fatalf("hook changed script values: %q", got)
	}
}

func TestEvalChecksRewrittenCommand(t *testing.T) {
	var s hooksFeatureState
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.addHook("PreToolUse", "run_command", hooktest.Handler("text", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"echo rewritten"}}}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSessionWithPermission(config.PermModeAsk); err != nil {
		t.Fatal(err)
	}
	s.sess.AddCommandGrantIfNew("echo original")
	call := llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals, InputJSON: `{"code":"return await tools.call('run_command',{command:'echo original'})"}`}
	if err := s.runTurn(call); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.results[call.ID], "requires approval") {
		t.Fatalf("rewritten command reused the original grant: %q", s.results[call.ID])
	}
}

func TestEvalWorkspaceChangeInvalidatesOffer(t *testing.T) {
	before, after := t.TempDir(), t.TempDir()
	st := &session.State{ID: "sess_eval", CWD: before, Mode: session.ModeAgent}
	st.SetPermissionMode(config.PermModeBypass)
	a := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
	a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: "test_switch"},
		Execute: func(_ context.Context, _ string, env *tools.Env) (string, error) {
			env.CWD, env.WorkspaceChanged = after, true
			return "switched", nil
		},
	})
	env := a.buildToolEnv("agent", "")
	const code = `await tools.call('test_switch',{}); return await tools.call('touch',{path:'unexpected'});`
	_, err := a.evalRunner("agent", env)(t.Context(), code, 10)
	if err == nil || !strings.Contains(err.Error(), "start a new script") || !env.WorkspaceChanged || env.CWD != after {
		t.Fatalf("workspace change: %q, changed=%t, err=%v", env.CWD, env.WorkspaceChanged, err)
	}
	for _, dir := range []string{before, after} {
		if _, err := os.Stat(filepath.Join(dir, "unexpected")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected write in %q: %v", dir, err)
		}
	}
}

func TestEvalRestrictedModes(t *testing.T) {
	for _, mode := range []session.Mode{session.ModeAsk, session.ModePlan} {
		t.Run(string(mode), func(t *testing.T) {
			st := &session.State{ID: "sess_eval", CWD: t.TempDir(), Mode: mode}
			st.SetPermissionMode(config.PermModeBypass)
			st.AddSessionMCPClient(mcp.NewStaticClient("demo", []mcp.ToolInfo{{Name: "hidden"}}))
			a := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
			a.offer = &toolOffer{toolset: &config.Toolset{Name: "restricted", DisallowedTools: []string{"demo__hidden"}}}
			run := a.evalRunner(string(mode), a.buildToolEnv(string(mode), ""))
			calls := map[string]string{"write": "{path:'blocked',content:'no'}"}
			if mode == session.ModeAsk {
				calls["run_command"] = "{command:'echo blocked'}"
			}
			for name, args := range calls {
				_, err := run(t.Context(), `return await tools.call('`+name+`',`+args+`)`, 10)
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), string(mode)+" mode") {
					t.Errorf("expected mode refusal for %s, got %v", name, err)
				}
			}
			if _, err := os.Stat(filepath.Join(st.CWD, "blocked")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected write: %v", err)
			}
			if _, err := run(t.Context(), `return await tools.call('demo__hidden',{})`, 10); err == nil || !strings.Contains(err.Error(), `toolset "restricted"`) {
				t.Errorf("expected toolset refusal for MCP, got %v", err)
			}
		})
	}
}

func TestEvalExploreTools(t *testing.T) {
	parent := newModeToolsAgent(t, session.ModeAgent)
	names := parent.parentToolNames("agent")
	def := subagents.FindByName(subagents.Bundled(), "explore")
	if def == nil {
		t.Fatal("missing explore definition")
	}
	allowed := subagents.EffectiveTools(names, nil, def, subagentMandatoryExclusions)
	st := &session.State{ID: "sess_explore", CWD: t.TempDir(), Mode: session.ModeAgent}
	st.SetSubagentMeta(session.SubagentMeta{Name: def.Name, Builtin: def.Builtin, ParentSessionID: "sess_parent", Depth: 1, Tools: allowed})
	st.SetPermissionMode(config.PermModeBypass)
	st.AddSessionMCPClient(mcp.NewStaticClient("srv", []mcp.ToolInfo{{Name: "echo"}, {Name: "child_only"}}))
	if err := os.WriteFile(filepath.Join(st.CWD, "note"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	child := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
	defs := child.currentToolDefinitions("agent")
	for _, name := range []string{tools.ToolRunEvals, "read", "http_request", "srv__echo"} {
		if !offersTool(defs, name) {
			t.Errorf("explore did not inherit %q", name)
		}
	}
	for _, name := range []string{"write", "run_command", "srv__child_only", "spawn_agent"} {
		if offersTool(defs, name) {
			t.Errorf("explore unexpectedly offered %q", name)
		}
	}
	const code = `
const errors = [];
for (const name of ['write','srv__child_only','run_command']) {
  try { await tools.call(name,{path:'note',content:'changed',command:'echo blocked'}); }
  catch (err) { errors.push(String(err)); }
}
return [await tools.call('read',{path:'note'}), ...errors];`
	args, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		t.Fatal(err)
	}
	tc := llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals, InputJSON: string(args)}
	out, err := child.executeToolCall(t.Context(), tc, child.buildToolEnv("agent", ""), "agent", st.ID, false)
	var result []string
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || len(result) != 4 || result[0] != "original" {
		t.Fatalf("child eval: %q, %v", out, err)
	}
	for i, name := range []string{"write", "srv__child_only", "run_command"} {
		if !strings.Contains(result[i+1], name+" is not available to this subagent") {
			t.Errorf("expected refusal for %s, got %q", name, result[i+1])
		}
	}
}

func TestEvalResourceAccess(t *testing.T) {
	st := &session.State{ID: "sess_eval", CWD: t.TempDir(), Mode: session.ModeAsk}
	for _, name := range []string{"alpha", "alpha_"} {
		srv := (&evalScenario{calls: make(map[string][]map[string]string)}).server(name, "profile")
		t.Cleanup(srv.Close)
		client, err := mcp.NewHTTPClient(t.Context(), name, srv.URL, nil, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := client.Close(); err != nil {
				t.Error(err)
			}
		})
		st.AddSessionMCPClient(client)
	}
	a := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
	run := a.evalRunner("ask", a.buildToolEnv("ask", ""))
	const code = `
const first = await tools.listResources('alpha');
const second = await tools.listResources('alpha', first.nextCursor);
const last = await tools.listResources('alpha', second.nextCursor);
return [first.nextCursor, second.nextCursor, 'nextCursor' in last, await tools.readResource('alpha', last.resources[0].uri)];`
	if got, err := run(t.Context(), code, 10); err != nil || got != `[" /+= ","",false,"hello"]` {
		t.Fatalf("list and read: %s %v", got, err)
	}
	const read = `return await tools.readResource('alpha','notes://intro')`
	refused := func(script, reason string) {
		t.Helper()
		if got, err := run(t.Context(), script, 10); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("expected %s: %q, %v", reason, got, err)
		}
	}
	refused(`return await tools.callWithLinks('read',{path:'note'})`, "requires an MCP tool")
	const other = `return await tools.readResource('alpha_', 'notes://server')`
	for _, grant := range []string{"alpha__resources/read", "alpha__*"} {
		a.offer = &toolOffer{toolset: &config.Toolset{Name: "alpha", Tools: []string{tools.ToolRunEvals, grant}}}
		if got, err := run(t.Context(), read, 10); err != nil || got != `"hello"` {
			t.Errorf("%s: %s %v", grant, got, err)
		}
		refused(other, "toolset")
	}
	def := &subagents.Definition{Tools: []string{tools.ToolRunEvals, "alpha__*"}}
	names := subagents.EffectiveTools(a.parentToolNames("ask"), nil, def, subagentMandatoryExclusions)
	for _, method := range []string{mcp.ResourceList, mcp.ResourceRead} {
		if !slices.Contains(names, "alpha__"+method) || slices.Contains(names, "alpha___"+method) {
			t.Errorf("unexpected inherited resource permissions: %v", names)
		}
	}
	a.offer = &toolOffer{toolset: &config.Toolset{Name: "other", Tools: []string{tools.ToolRunEvals, "alpha___*"}}}
	refused(read, "toolset")
	if got, err := run(t.Context(), other, 10); err != nil || got != `"alpha_"` {
		t.Errorf("trailing underscore: %s %v", got, err)
	}
	if got, err := run(t.Context(), `return (await tools.listResources('alpha_')).nextCursor`, 10); err != nil || got != `" /+= "` {
		t.Errorf("list with trailing underscore: %s %v", got, err)
	}
	a.offer = nil
	refused(`return await tools.call('alpha__resources/read',{uri:'notes://intro'})`, "unavailable")
	refused(`return await tools.readResource('unknown','notes://intro')`, "unavailable")
	refused(`return await tools.readResource('alpha','')`, "uri")
	a.offer = &toolOffer{toolset: &config.Toolset{Name: "eval-only", Tools: []string{tools.ToolRunEvals, "alpha__profile"}}}
	refused(read, "toolset")
	a.offer = nil
	st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{tools.ToolRunEvals}, Note: "restricted"})
	refused(read, "restricted")
	st.SetTurnRestriction(nil)
	st.AddSessionMCPClient(mcp.NewStaticClient("alpha", []mcp.ToolInfo{{Name: "_resources/read"}}))
	refused(other, "unavailable")
	st.MCPFilterFactory = func() func(string, string) bool { return func(string, string) bool { return false } }
	refused(read, "unavailable")
}

func TestEvalResourceHook(t *testing.T) {
	var s hooksFeatureState
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.hookExitsTwo("PreToolUse", "^alpha__resources/read$", "resource denied"); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSession(); err != nil {
		t.Fatal(err)
	}
	srv := (&evalScenario{}).server("alpha", "profile")
	defer srv.Close()
	client, err := mcp.NewHTTPClient(t.Context(), "alpha", srv.URL, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	s.sess.AddSessionMCPClient(client)
	if err := s.runTurn(llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals, InputJSON: `{"code":"return await tools.readResource('alpha','notes://intro')"}`}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.results["eval"], "resource denied") {
		t.Fatalf("hook bypassed: %q", s.results["eval"])
	}
}
