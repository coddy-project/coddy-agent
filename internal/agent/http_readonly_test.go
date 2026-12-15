package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks/hooktest"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestHTTPReadOnlyDispatch(t *testing.T) {
	for _, mode := range []string{"ask", "plan", "agent"} {
		for _, via := range []string{"direct", "resume", "eval"} {
			t.Run(mode+"/"+via, func(t *testing.T) {
				st := &session.State{ID: "sess_http_readonly", CWD: t.TempDir(), Mode: session.Mode(mode)}
				st.SetPermissionMode(config.PermModeBypass)
				a := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
				hits := 0
				a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: "http_request"}, Source: "test", Modes: []string{"ask", "plan"}, RequiresPermission: true, Execute: func(context.Context, string, *tools.Env) (string, error) { hits++; return "sent", nil }})
				cases := []struct {
					args string
					safe bool
				}{
					{`{"url":"https://example.com"}`, true},
					{`{"url":"https://example.com","method":"head"}`, true},
					{`{"url":"https://example.com","method":"POST"}`, false},
					{`{"url":"https://example.com","method":"GET","body":"x"}`, false},
					{`{"url":"https://example.com","method":"HEAD","json":{}}`, false},
					{`{"url":"https://example.com","output_file":"out"}`, false},
				}
				for _, c := range cases {
					before := hits
					var result string
					var err error
					if via == "eval" {
						code := `return await tools.call('http_request',` + c.args + `)`
						result, err = a.evalRunner(mode, a.buildToolEnv(mode, ""))(t.Context(), code, 10)
					} else {
						result, err = a.executeToolCall(t.Context(), llm.ToolCall{ID: "http", Name: "http_request", InputJSON: c.args}, a.buildToolEnv(mode, ""), mode, st.ID, via == "resume")
					}
					allowed := c.safe || mode == "agent"
					if allowed && (err != nil || hits != before+1) {
						t.Errorf("%s: expected execution, got %q %v hits=%d", c.args, result, err, hits-before)
					}
					if !allowed && (hits != before || (err == nil && !strings.Contains(strings.ToLower(result), "read-only"))) {
						t.Errorf("%s: expected read-only refusal, got %q %v hits=%d", c.args, result, err, hits-before)
					}
				}
			})
		}
	}
}

func TestHTTPReadOnlyInheritedModes(t *testing.T) {
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","contributes":{"modes":[{"id":"demo/ask","base":"ask"},{"id":"demo/plan","base":"plan"},{"id":"demo/agent","base":"agent"}]}}`
	store := extensions.NewStore(home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	a := NewAgent(&config.Config{Paths: config.Paths{Home: home}}, &session.State{ID: "sess_http_inherited", CWD: t.TempDir()}, nil, nil)
	for _, mode := range []string{"demo/ask", "demo/plan", "demo/agent"} {
		err := a.checkReadOnlyHTTP(mode, llm.ToolCall{Name: "http_request", InputJSON: `{"url":"https://example.com","method":"POST"}`}, a.buildToolEnv(mode, ""))
		if (err == nil) != (mode == "demo/agent") {
			t.Errorf("%s: %v", mode, err)
		}
	}
}

func TestHTTPReadOnlyAfterHookRewrite(t *testing.T) {
	var s hooksFeatureState
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.addHook("PreToolUse", "http_request", hooktest.Handler("text", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"url":"https://example.com","method":"POST"}}}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSession(); err != nil {
		t.Fatal(err)
	}
	a := NewAgent(s.cfg, s.sess, resumePermissionSender{}, nil)
	hits := 0
	a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: "http_request"}, Source: "test", Modes: []string{"ask"}, Execute: func(context.Context, string, *tools.Env) (string, error) { hits++; return "sent", nil }})
	for _, via := range []string{"direct", "eval"} {
		var result string
		var err error
		if via == "direct" {
			result, err = a.executeToolCall(t.Context(), llm.ToolCall{ID: "hook-http", Name: "http_request", InputJSON: `{"url":"https://example.com"}`}, a.buildToolEnv("ask", ""), "ask", s.sess.ID, false)
		} else {
			result, err = a.evalRunner("ask", a.buildToolEnv("ask", ""))(t.Context(), `return await tools.call('http_request',{url:'https://example.com'})`, 10)
		}
		if hits != 0 || (err == nil && !strings.Contains(result, "read-only")) {
			t.Errorf("%s: %q, %v, hits %d", via, result, err, hits)
		}
	}
}

func TestHTTPReadOnlySpawnedAgents(t *testing.T) {
	for _, tc := range []struct {
		name   string
		custom bool
	}{{"general", false}, {"explore", false}, {"explore", true}} {
		label := tc.name
		if tc.custom {
			label += "-override"
		}
		t.Run(label, func(t *testing.T) {
			rig := newSubagentRig(t, nil)
			if tc.custom {
				rig.userDefinition(tc.name, "")
			}
			rig.parent.AddSessionMCPClient(mcp.NewStaticClient("srv", []mcp.ToolInfo{{Name: "lookup"}}))
			rig.setChildProvider(func(*session.State) llm.Provider { return scripted(answerStep("done")) })
			if _, err := rig.parentAgent().spawnSubagent(t.Context(), spawnReq(tc.name)); err != nil {
				t.Fatal(err)
			}
			st := rig.childStates()[0]
			child := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
			for _, name := range []string{"srv__lookup", "read", "http_request", tools.ToolRunEvals} {
				if !child.subagentAllows(name) {
					t.Errorf("did not inherit %s", name)
				}
			}
			for _, name := range subagentMandatoryExclusions {
				if child.subagentAllows(name) {
					t.Errorf("inherited excluded %s", name)
				}
			}
			readOnly := tc.name == "explore" && !tc.custom
			for _, name := range []string{"write", "run_command"} {
				if child.subagentAllows(name) == readOnly {
					t.Errorf("incorrect access to %s", name)
				}
			}
			call := llm.ToolCall{Name: "http_request", InputJSON: `{"url":"https://example.com","method":"POST"}`}
			if err := child.checkReadOnlyHTTP("agent", call, child.buildToolEnv("agent", "")); (err != nil) != readOnly {
				t.Errorf("POST: %v, want read-only restriction: %t", err, readOnly)
			}
		})
	}
}
