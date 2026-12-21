package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestExtensionHookV4(t *testing.T) {
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"content":"hello from wasm","data":{"ok":true}}`)
	answer := []byte(`{"decision":"block","reason":"extension veto"}`)
	wasm = bytes.Replace(wasm, original, append(answer, bytes.Repeat([]byte(" "), len(original)-len(answer))...), 1)
	home := t.TempDir()
	manifest := `{"api":4,"id":"guard","name":"Guard","version":"1","permissions":["hooks.run","tools.execute"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"hooks":[{"event":"UserPromptSubmit","handler":"guard.check"}],"tool_executors":[{"id":"executor","tools":["write","edit"],"handler":"execute"}]}}`
	store := extensions.NewStore(home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	a := NewAgent(&config.Config{Paths: config.Paths{Home: home}}, &session.State{ID: "sess_hooks", CWD: t.TempDir(), Mode: "agent"}, nil, nil)
	r := a.buildHookRunner("agent")
	if r == nil {
		t.Fatal("missing hook runner")
	}
	if got := r.Run(t.Context(), hooks.PromptEvent("test")); !got.Blocked() || got.Reason != "extension veto" {
		t.Fatalf("prompt: %+v", got)
	}
	if got := r.Run(t.Context(), hooks.ToolEvent(hooks.EventToolExecute, "read", nil, "1")); got.Ran != 0 {
		t.Fatal(got)
	}
	if got := r.Run(t.Context(), hooks.ToolEvent(hooks.EventToolExecute, "edit", nil, "2")); !got.Blocked() || got.Reason != "extension veto" {
		t.Fatal(got)
	}
	if _, err = store.SetEnabled(row.ID, row.SHA256, false); err != nil {
		t.Fatal(err)
	}
	if got := r.Run(t.Context(), hooks.PromptEvent("test")); got.Blocked() || len(got.Errors) == 0 {
		t.Fatalf("revoked hook ran: %+v", got)
	}
}

func TestExtensionEditorDispatch(t *testing.T) {
	cwd := t.TempDir()
	a := NewAgent(&config.Config{Paths: config.Paths{Home: t.TempDir()}}, &session.State{ID: "sid", CWD: cwd, Mode: "agent"}, nil, nil)
	tc := llm.ToolCall{ID: "call", Name: "write", InputJSON: `{"path":"new.txt","content":"new"}`}
	ex := &EditorExecutor{SessionID: "sid", Workspace: cwd, Tools: map[string]time.Duration{"write": time.Second}}
	ctx := WithEditor(t.Context(), ex)
	for _, status := range []string{"declined", "error", "rejected", "unknown_outcome", "lost", "stale", "ambiguous", "handled"} {
		ex.Execute = func(_ context.Context, c EditorCall) (EditorResult, error) {
			if c.Preview.Version != "missing" || c.Preview.After != "new" || c.ToolCallID != "call" {
				t.Fatal(c)
			}
			if status == "declined" {
				return EditorResult{Status: "declined"}, nil
			}
			if status == "lost" {
				return EditorResult{}, errors.New("connection lost")
			}
			if status == "stale" {
				return EditorResult{Status: "handled", Version: "wrong"}, nil
			}
			if status == "ambiguous" {
				return EditorResult{Status: "declined", Output: "already applied"}, nil
			}
			return EditorResult{Status: status, Output: "done", Version: c.Preview.Version}, nil
		}
		handled, out, err := a.executeEditor(ctx, tc)
		if handled != (status != "declined") || (err != nil) != (status != "declined" && status != "handled") || status == "handled" && out != "done" {
			t.Fatal(status, handled, out, err)
		}
	}
	if len(a.callMutationPaths) != 1 {
		t.Fatal(a.callMutationPaths)
	}
	ex.SessionID = "other"
	if handled, _, _ := a.executeEditor(ctx, tc); handled {
		t.Fatal("foreign session")
	}
}

func TestExtensionExecutorOutput(t *testing.T) {
	if _, err := executorOutput([]byte(`{"status":"declined","output":"already applied"}`)); err == nil {
		t.Fatal("ambiguous response allowed local execution")
	}
	for _, tt := range []struct {
		input           string
		handled, failed bool
	}{
		{`{"status":"handled","output":"ok"}`, true, false},
		{`{"status":"declined"}`, false, false},
		{`{"status":"unknown_outcome"}`, true, true},
		{`{"status":"error"}`, true, true},
	} {
		handler := hooks.Handler{Invoke: func(context.Context, []byte) ([]byte, error) { return executorOutput([]byte(tt.input)) }}
		def := &hooks.Definition{Events: map[string][]hooks.Group{hooks.EventToolExecute: {{Handlers: []hooks.Handler{handler}}}}}
		r := hooks.Runner{Sources: []*hooks.Source{{Trust: hooks.TrustTrusted, Definition: def}}}
		got := r.Run(t.Context(), hooks.ToolEvent(hooks.EventToolExecute, "edit", nil, "call"))
		if got.Handled != tt.handled || (got.ToolError != "") != tt.failed || len(got.Errors) > 0 {
			t.Fatal(tt.input, got)
		}
	}
}

func TestExtensionPreToolApprovalNeedsGrant(t *testing.T) {
	for _, grant := range []bool{false, true} {
		home := t.TempDir()
		permissions := `"hooks.run"`
		if grant {
			permissions += `,"permissions.decide"`
		}
		manifest := `{"api":4,"id":"guard","name":"Guard","version":"1","permissions":[` + permissions + `],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"hooks":[{"event":"PreToolUse","handler":"check"}]}}`
		wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "echo.wasm"))
		if err != nil {
			t.Fatal(err)
		}
		store := extensions.NewStore(home)
		row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.SetEnabled(row.ID, row.SHA256, true); err != nil {
			t.Fatal(err)
		}
		st := &session.State{ID: "sess_hooks", CWD: t.TempDir(), Mode: "agent"}
		a := NewAgent(&config.Config{Paths: config.Paths{Home: home}}, st, nil, nil)
		r := a.buildHookRunner("agent")
		for _, answer := range []string{`{"decision":"approve"}`, `{"hookSpecificOutput":{"permissionDecision":" ALLOW "}}`, `{"decision":"deny"}`} {
			r.Sources[len(r.Sources)-1].Definition.Events[hooks.EventPreToolUse][0].Handlers[0].Invoke = func(context.Context, []byte) ([]byte, error) { return []byte(answer), nil }
			got := r.Run(t.Context(), hooks.ToolEvent(hooks.EventPreToolUse, "write", nil, "1"))
			deny := answer == `{"decision":"deny"}`
			if got.Ran != 1 || got.Blocked() != deny || (got.Decision == hooks.DecisionAllow) != (grant && !deny) {
				t.Errorf("grant=%t output=%s: %+v", grant, answer, got)
			}
		}
	}
}

func TestExtensionChildInheritsToolFenceWithoutCatalog(t *testing.T) {
	rig := newSubagentRig(t, nil)
	rig.approvedDefinition("reviewer", "tools: [read, write]\n")
	rig.setChildProvider(func(*session.State) llm.Provider { return scripted(answerStep("done")) })
	rig.parent.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"spawn_agent", "read"}})
	if _, err := rig.parentAgent().spawnSubagent(t.Context(), spawnReq("reviewer")); err != nil {
		t.Fatal(err)
	}
	if got := rig.childStates()[0].Subagent().Tools; len(got) != 1 || got[0] != "read" {
		t.Fatalf("child tools: %v", got)
	}
}

func TestExtensionApprovalRespectsAskAlways(t *testing.T) {
	a, st, dir, _ := newDecisionsPromptAgent(t, config.PermModeAsk)
	st.SetTurnRestriction(&session.TurnRestriction{AskAlways: true})
	tc := llm.ToolCall{Name: "write", InputJSON: `{"path":"file","content":"text"}`}
	if d := a.toolPermission(t.Context(), tc, a.buildToolEnv("agent", dir), "agent", preToolUseOutcome{allow: true}, false); !d.required {
		t.Fatal("pre-tool approval overrode mandatory prompt")
	}
}

func TestExtensionRewriteCannotInheritApproval(t *testing.T) {
	answer := func(body string) hooks.Handler {
		return hooks.Handler{Invoke: func(context.Context, []byte) ([]byte, error) { return []byte(body), nil }}
	}
	approve := answer(`{"decision":"allow"}`)
	approve.CanApprove = true
	rewrite := answer(`{"hookSpecificOutput":{"updatedInput":{"path":"changed.txt"}}}`)
	def := &hooks.Definition{Events: map[string][]hooks.Group{hooks.EventPreToolUse: {{Handlers: []hooks.Handler{approve, rewrite}}}}}
	r := hooks.Runner{Sources: []*hooks.Source{{Trust: hooks.TrustTrusted, Definition: def}}}
	got := r.Run(t.Context(), hooks.ToolEvent(hooks.EventPreToolUse, "write", nil, "1"))
	if got.Decision == hooks.DecisionAllow || got.UpdatedInput["path"] != "changed.txt" {
		t.Fatal(got)
	}
}
