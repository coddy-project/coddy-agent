package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func backgroundEvalAgent(t *testing.T) (*Agent, *session.State, *tools.Env) {
	t.Helper()
	st := &session.State{ID: session.NewSessionID(), CWD: t.TempDir(), Mode: session.ModeAgent}
	st.SetPermissionMode(config.PermModeAsk)
	a := NewAgent(&config.Config{Paths: config.Paths{Home: t.TempDir(), CWD: st.CWD}}, st, resumePermissionSender{}, nil)
	env := a.buildToolEnv("agent", "")
	env.Background = bgtask.New(bgtask.Config{})
	t.Cleanup(env.Background.StopAll)
	return a, st, env
}

func TestBackgroundEvalNoDesktopPermission(t *testing.T) {
	if !tools.ComputerUseBuilt {
		t.Skip("built without desktop support")
	}
	st := &session.State{ID: session.NewSessionID(), CWD: t.TempDir(), Mode: session.ModeAgent}
	st.SetPermissionMode(config.PermModeAsk)
	cfg := &config.Config{ComputerUse: config.DefaultComputerUseConfig()}
	cfg.ComputerUse.Enable = true
	sender := &bddHTTPPermissionSender{answer: "allow"}
	a := NewAgent(cfg, st, sender, nil)
	call := llm.ToolCall{ID: "desktop", Name: tools.ToolRunEvals, InputJSON: `{"code":"return 42","computer_use":true,"background":true}`}
	_, err := a.executeToolCall(t.Context(), call, a.buildToolEnv("agent", ""), "agent", st.ID, false)
	if err == nil || len(sender.requests) != 0 {
		t.Fatalf("expected refusal before prompting, got %v and %d prompts", err, len(sender.requests))
	}
}

func TestBackgroundEvalKeepsLaunchHooks(t *testing.T) {
	var s hooksFeatureState
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.hookExitsTwo("PreToolUse", "read", "blocked detached read"); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSession(); err != nil {
		t.Fatal(err)
	}
	a := NewAgent(s.cfg, s.sess, resumePermissionSender{}, nil)
	run, err := a.prepareBackgroundEval("agent", a.buildToolEnv("agent", ""))
	if err != nil {
		t.Fatal(err)
	}
	a.resetHooks()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, err = run(ctx, `return await tools.call('read', {path:'note.txt'})`, 10)
	if err == nil || !strings.Contains(err.Error(), "blocked detached read") {
		t.Fatalf("expected the launch hook to deny the call, got %v", err)
	}
}

func TestBackgroundEvalMCPReload(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "same connection", true: "different endpoint"}[changed], func(t *testing.T) {
			a, st, env := backgroundEvalAgent(t)
			server := (&evalScenario{calls: make(map[string][]map[string]string)}).server("alpha", "profile")
			defer server.Close()
			pool := mcp.NewPool(slog.Default())
			defer pool.Close()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			connect := func(url string) *mcp.Client {
				srv := mcp.ManagedServer{Scope: mcp.ScopeGlobal, Origin: mcp.OriginHome, Config: config.MCPServerConfig{Name: "alpha", Type: "http", URL: url}}
				c, err := pool.Acquire(ctx, srv, st.CWD)
				if err != nil {
					t.Fatal(err)
				}
				st.AddSessionMCPClient(c)
				return c
			}
			original := connect(server.URL)
			run, err := a.prepareBackgroundEval("agent", env)
			if err != nil {
				t.Fatal(err)
			}
			url := server.URL
			if changed {
				url += "/replacement"
			}
			next := connect(url)
			defer func() {
				if err := next.Close(); err != nil {
					t.Error(err)
				}
			}()
			if err := original.Close(); err != nil {
				t.Fatal(err)
			}
			out, err := run(ctx, `return (await tools.call('alpha__profile', {})).id`, 60)
			if changed {
				if err == nil || !strings.Contains(err.Error(), "unavailable") {
					t.Fatalf("expected the new endpoint to be unavailable, got %q, %v", out, err)
				}
			} else if err != nil || out != `"u-12"` {
				t.Fatalf("same server after reload: %q, %v", out, err)
			}
		})
	}
}

func TestBackgroundEvalWakesAfterTurn(t *testing.T) {
	a, st, env := backgroundEvalAgent(t)
	runner := &recordingRunner{}
	NewBackgroundWaker(slog.Default(), runner.run).Attach(env.Background)
	env.WakeableSession = true
	ctx, cancel := context.WithCancel(t.Context())
	call := llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals, InputJSON: `{"background":true,"description":"Count files","code":"return 42"}`}
	_, err := a.executeToolCall(ctx, call, env, "agent", st.ID, false)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	jobs := env.Background.List(st.ID)
	if len(jobs) != 1 {
		t.Fatalf("jobs: %+v", jobs)
	}
	snap, err := env.Background.Wait(t.Context(), st.ID, jobs[0].ID, time.Minute)
	if err != nil || snap.Status != bgtask.StatusSucceeded {
		t.Fatalf("completion: %+v, %v", snap, err)
	}
	instructions := waitForCalls(t, runner, 1)
	if len(instructions) != 1 || !strings.Contains(instructions[0], snap.ID) || !strings.Contains(instructions[0], "Count files") {
		t.Fatalf("wake instructions: %v", instructions)
	}
}

func TestBackgroundEvalHonorsLiveMCPSwitch(t *testing.T) {
	a, st, env := backgroundEvalAgent(t)
	enabled := true
	st.MCPFilterFactory = func() func(string, string) bool {
		allowed := enabled
		return func(string, string) bool { return allowed }
	}
	st.AddSessionMCPClient(mcp.NewStaticClient("demo", []mcp.ToolInfo{{Name: "lookup"}}))
	run, err := a.prepareBackgroundEval("agent", env)
	if err != nil {
		t.Fatal(err)
	}
	enabled = false
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, err = run(ctx, `return await tools.call('demo__lookup', {})`, 10)
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected refusal after disable, got %v", err)
	}
}

func TestBackgroundEvalUnauthorizedTurn(t *testing.T) {
	for _, tc := range []string{"ask", "plan", "restricted", "extension", "child"} {
		t.Run(tc, func(t *testing.T) {
			a, st, env := backgroundEvalAgent(t)
			mode := "agent"
			ctx := t.Context()
			switch tc {
			case "restricted":
				st.SetTurnRestriction(&session.TurnRestriction{AskAlways: true})
			case "extension":
				ctx = context.WithValue(ctx, extensionToolCallStackKey{}, []string{"extension"})
			case "child":
				st.SetSubagentMeta(session.SubagentMeta{Tools: []string{tools.ToolRunEvals}})
				a = NewAgent(a.cfg, st, resumePermissionSender{}, nil)
			default:
				mode = tc
			}
			call := llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals, InputJSON: `{"background":true,"code":"return 42"}`}
			if result, err := a.executeToolCall(ctx, call, env, mode, st.ID, false); err == nil || len(env.Background.List(st.ID)) != 0 {
				t.Fatalf("unexpected launch %q: %v", result, err)
			}
		})
	}
}

func TestBackgroundEvalTimeout(t *testing.T) {
	a, st, env := backgroundEvalAgent(t)
	call := llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals, InputJSON: `{"background":true,"timeout_seconds":1,"code":"for (;;) {}"}`}
	result, err := a.executeToolCall(t.Context(), call, env, "agent", st.ID, false)
	tasks := env.Background.List(st.ID)
	if err != nil || len(tasks) != 1 || env.RunEvals != nil || env.PrepareBackgroundEval != nil {
		t.Fatalf("launch %q: %v, tasks %v", result, err, tasks)
	}
	snap, err := env.Background.Wait(t.Context(), st.ID, tasks[0].ID, 10*time.Second)
	if err != nil || snap.Status != bgtask.StatusTimedOut || snap.ExitCode != nil {
		t.Fatalf("timeout: %+v, %v", snap, err)
	}
}

func TestBackgroundEvalPolicy(t *testing.T) {
	a, st, env := backgroundEvalAgent(t)
	if err := os.WriteFile(filepath.Join(st.CWD, "note.txt"), []byte("launch workspace"), 0600); err != nil {
		t.Fatal(err)
	}
	a.cfg.Toolsets = []config.Toolset{{Name: "limited", DisallowedTools: []string{"glob"}}}
	st.SetSelectedToolset("limited")
	a.setToolOffer(llmTransport{model: "fake/model"})
	st.AddCommandGrantIfNew("echo approved")
	run, err := a.prepareBackgroundEval("agent", env)
	if err != nil {
		t.Fatal(err)
	}
	env.CWD = t.TempDir()
	st.SetPermissionMode(config.PermModeBypass)
	st.SetSelectedToolset("default")
	a.setToolOffer(llmTransport{})
	code := `const tryCall = async (name, args) => {
  try { return await tools.call(name, args) } catch (e) { return String(e) }
};
return [await tryCall('read', {path:'note.txt'}), await tryCall('glob', {pattern:'*'}),
  await tryCall('run_command', {command:'echo denied'}), await tryCall('question', {}),
  await tryCall('run_command', {command:'echo approved', background:true}),
  await tryCall('background_list', {})];`
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	out, err := run(ctx, code, 10)
	var results []string
	if err != nil || json.Unmarshal([]byte(out), &results) != nil || len(results) != 6 {
		t.Fatalf("script: %s (%v)", out, err)
	}
	for i, want := range []string{"launch workspace", `toolset "limited"`, "requires approval", "unavailable", "background tasks are not available"} {
		if !strings.Contains(results[i], want) {
			t.Errorf("call %d: want %q in %q", i, want, results[i])
		}
	}
	if results[5] != "No background tasks in this session." {
		t.Errorf("unexpected background_list result: %q", results[5])
	}
	if len(env.Background.List(st.ID)) != 0 {
		t.Error("nested task outlived script")
	}
}
