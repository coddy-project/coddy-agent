package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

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
		if offered != (mode == "agent") {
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
	for _, tool := range []string{name, "run_command", "write", "demo__hidden", "http_request"} {
		if _, err := invoke(`return await tools.call('` + tool + `',{})`); err == nil || !strings.Contains(err.Error(), tool) {
			t.Errorf("expected refusal of %s, got %v", tool, err)
		}
	}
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
