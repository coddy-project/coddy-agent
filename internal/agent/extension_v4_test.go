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
