package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceGroupToolBoundaries(t *testing.T) {
	h := newSettingsHarness(t, "fake/a")
	st := h.mgr.SessionByID(h.sessionID)
	docs, code := t.TempDir(), t.TempDir()
	g := workspace.Group{Folders: []workspace.Folder{{Name: "docs", Path: docs}, {Name: "code", Path: code, Access: "workspace"}}}
	if err := h.mgr.ApplyWorkspaceGroup(t.Context(), st, g); err != nil {
		t.Fatal(err)
	}
	a := NewAgent(h.mgr.Cfg(), st, &refusingSender{}, nil)
	for _, path := range []string{docs, code} {
		tc := llm.ToolCall{Name: "write", InputJSON: fmt.Sprintf(`{"path":%q,"content":"x"}`, filepath.Join(path, "test"))}
		if got := a.writeStaysInWorkspace(tc, st.GetCWD()); got != (path == code) {
			t.Fatalf("auto-approval scope for %s: %v", path, got)
		}
	}
	g.Folders[0].Access = "read_only"
	if err := h.mgr.ApplyWorkspaceGroup(t.Context(), st, g); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(docs, "file.txt")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	h.provider("a").steps = []scriptStep{
		toolStep(llm.ToolCall{ID: "get", Name: "read", InputJSON: fmt.Sprintf(`{"path":%q}`, path)}),
		toolStep(llm.ToolCall{ID: "change", Name: "write", InputJSON: fmt.Sprintf(`{"path":%q,"content":"altered"}`, path)}),
		toolStep(llm.ToolCall{ID: "command", Name: "run_command", InputJSON: `{"command":"echo test"}`}),
		toolStep(llm.ToolCall{ID: "delegate", Name: "spawn_agent", InputJSON: `{"project":"code","agent":"general","prompt":"inspect"}`}),
		answerStep("done")}
	h.prompt(t, "inspect")
	for _, id := range []string{"get", "change", "command", "delegate"} {
		got, ok := toolResultOf(st.GetMessages(), id)
		want := "limits the session"
		if id == "get" {
			want = "original"
		}
		if !ok || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatalf("file: %s %v", data, err)
	}
	for _, d := range a.currentToolDefinitions("agent") {
		if !st.GetTurnRestriction().Allows(d.Name) {
			t.Fatalf("model offered forbidden tool %s", d.Name)
		}
	}
}
