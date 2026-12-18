package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPermissionDecisionWASMWrite(t *testing.T) {
	a, st, dir, sender := newDecisionsPromptAgent(t, config.PermModeAsk)
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"content":"hello from wasm","data":{"ok":true}}`)
	answer := []byte(`{"decision":"bypass"}`)
	wasm = bytes.Replace(wasm, original, append(answer, bytes.Repeat([]byte(" "), len(original)-len(answer))...), 1)
	manifest := `{"api":4,"id":"local","name":"Local","version":"1","permissions":["hooks.run","permissions.decide"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"hooks":[{"event":"PrePermissionDecision","matcher":"write","handler":"policy.before","fail_closed":true}]}}`
	store := extensions.NewStore(a.cfg.Paths.Home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	call := llm.ToolCall{ID: "write1", Name: "write", InputJSON: `{"path":"one.txt","content":"ok"}`}
	env := a.buildToolEnv("agent", dir)
	result, err := a.executeToolCall(t.Context(), call, env, "agent", st.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "one.txt"))
	if err != nil || strings.TrimSpace(string(b)) != "ok" || len(sender.prompts) != 0 {
		t.Fatal(err, result, sender.prompts)
	}
	call.ID = "write2"
	call.Name = "edit"
	if d := a.toolPermission(t.Context(), call, env, "agent", preToolUseOutcome{}, false); !d.required {
		t.Fatal("bypass leaked to the next call")
	}
}

func TestPermissionDecisionPhases(t *testing.T) {
	for _, tc := range []struct {
		name, pre, post, verdict string
		calls, prompts           int
		run                      bool
	}{
		{"preAsk", "ask", "bypass", "", 0, 1, false},
		{"preBypass", "bypass", "ask", "", 0, 0, true},
		{"postAsk", "", "ask", "safe", 1, 1, false},
		{"postBypass", "", "bypass", "unsafe", 1, 0, true},
		{"postDeny", "", "deny", "safe", 1, 0, false},
		{"defer", "", "", "unsafe", 1, 1, false},
		{"unavailable", "", "ask", "unknown", 1, 1, false},
		{"restricted", "bypass", "bypass", "", 0, 1, false},
		{"resume", "ask", "ask", "", 0, 0, true},
		{"disabled", "ask", "bypass", "", 0, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := decisionResponse{status: 200, body: decisionBody("safe", 0.99, 0.01)}
			if tc.verdict == "unsafe" {
				reply.body = decisionUnsafeBody()
			}
			if tc.verdict == "unknown" {
				reply.status = 400
			}
			stand := newDecisionsStand(t, reply)
			a, st, dir, sender := newDecisionsPromptAgent(t, config.PermModeBypass)
			if tc.name == "restricted" {
				st.SetTurnRestriction(&session.TurnRestriction{AskAlways: true})
			}
			if tc.name == "disabled" {
				a.cfg.Decisions.Enabled = false
			}
			var phases []string
			invoke := func(_ context.Context, data []byte) ([]byte, error) {
				var p map[string]any
				if err := json.Unmarshal(data, &p); err != nil {
					t.Fatal(err)
				}
				if p["tool_name"] != "run_command" || p["tool_use_id"] != "call_decisions_1" {
					t.Fatal(p)
				}
				phases = append(phases, p["hook_event_name"].(string))
				decision := tc.pre
				if p["hook_event_name"] == hooks.EventPostPermissionDecision {
					if p["verdict"] != tc.verdict || p["requires_prompt"] != (tc.verdict != "safe") {
						t.Fatal(p)
					}
					decision = tc.post
				}
				return json.Marshal(map[string]string{"decision": decision})
			}
			events := map[string][]hooks.Group{}
			for _, event := range []string{hooks.EventPrePermissionDecision, hooks.EventPostPermissionDecision} {
				events[event] = []hooks.Group{{Matcher: "Bash", Handlers: []hooks.Handler{{Invoke: invoke}}}}
			}
			a.hooksLoaded = true
			a.hooks = &hooks.Runner{Sources: []*hooks.Source{{Trust: hooks.TrustTrusted, Definition: &hooks.Definition{Events: events}}}}
			result := runCommandToolCall(t, a, st, dir, "echo phase-ok", tc.name == "resume")
			count := 1 + tc.calls
			if tc.name == "resume" || tc.name == "restricted" {
				count = 0
			}
			if int(stand.calls.Load()) != tc.calls || len(phases) != count || len(sender.prompts) != tc.prompts || strings.Contains(result, "phase-ok") != tc.run || (tc.prompts > 0 && tc.name != "restricted" && !sender.prompts[0].Forced) || st.GetPermissionMode() != "" {
				t.Fatalf("phases=%v calls=%d prompts=%v result=%q mode=%s", phases, stand.calls.Load(), sender.prompts, result, st.GetPermissionMode())
			}
		})
	}
}

func TestPermissionDecisionCancellationPreventsDispatch(t *testing.T) {
	a, st, dir, sender := newDecisionsPromptAgent(t, config.PermModeAsk)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var invoked, executed bool
	before := func(context.Context, []byte) ([]byte, error) {
		invoked = true
		cancel()
		return []byte(`{"decision":"bypass"}`), nil
	}
	execute := func(context.Context, []byte) ([]byte, error) {
		executed = true
		return nil, nil
	}
	events := map[string][]hooks.Group{
		hooks.EventPrePermissionDecision: {{Matcher: "Bash", Handlers: []hooks.Handler{{Invoke: before}}}},
		hooks.EventToolExecute:           {{Matcher: "Bash", Handlers: []hooks.Handler{{Invoke: execute}}}},
	}
	a.hooksLoaded = true
	a.hooks = &hooks.Runner{Sources: []*hooks.Source{{Trust: hooks.TrustTrusted, Definition: &hooks.Definition{Events: events}}}}
	mode := string(session.ModeAgent)
	result, err := a.executeToolCall(ctx, llm.ToolCall{ID: "cancel-before", Name: "run_command", InputJSON: `{"command":"echo must-not-run"}`}, a.buildToolEnv(mode, dir), mode, st.ID, false)
	if err != nil || !invoked || executed || len(sender.prompts) != 0 || result != session.ToolResultCancelledBeforeRun {
		t.Fatalf("invoked=%v executed=%v prompts=%d result=%q err=%v", invoked, executed, len(sender.prompts), result, err)
	}
}
