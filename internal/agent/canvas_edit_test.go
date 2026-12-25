package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/canvas"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	toolcanvas "github.com/EvilFreelancer/coddy-agent/internal/tools/canvas"
)

func TestCanvasEditOfferedOnlyInAgentMode(t *testing.T) {
	a, _, _, _ := newDecisionsPromptAgent(t, config.PermModeAsk)
	if _, ok := a.registry.Get("canvas_edit"); !ok {
		t.Fatal("canvas_edit is not registered")
	}
	for _, mode := range []string{"agent", "ask", "plan"} {
		if _, refused := a.toolCallRefused(mode, "canvas_edit"); refused != (mode != "agent") {
			t.Errorf("%s: refused = %v", mode, refused)
		}
	}
}

func TestCanvasEditPermissionMatrix(t *testing.T) {
	a, _, _, _ := newDecisionsPromptAgent(t, config.PermModeAsk)
	workspace, bundle := t.TempDir(), t.TempDir()
	const data = `{"nodes":[{"id":"n","type":"text","text":"hi","x":0,"y":0,"width":260,"height":140},{"id":"m","type":"text","text":"there","x":300,"y":0,"width":260,"height":140}],"edges":[{"id":"e","fromNode":"n","fromSide":"right","toNode":"m","toSide":"left"}]}`
	for _, file := range []string{"board.canvas", "other.canvas"} {
		if err := os.WriteFile(filepath.Join(workspace, file), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := canvas.Open(canvas.Ref{File: "board.canvas", Workspace: workspace, Bundle: bundle}); err != nil {
		t.Fatal(err)
	}
	add := `{"op":"add_node","type":"text","x":40,"y":40}`
	for _, tc := range []struct {
		name, mode, file, op string
		ask                  bool
	}{
		{"current addition ask", config.PermModeAsk, "board.canvas", add, false},
		{"current addition accept", config.PermModeAcceptEdits, "board.canvas", add, false},
		{"current addition bypass", config.PermModeBypass, "board.canvas", add, false},
		{"different board ask", config.PermModeAsk, "other.canvas", add, true},
		{"different board accept", config.PermModeAcceptEdits, "other.canvas", add, true},
		{"person's node", config.PermModeAsk, "board.canvas", `{"op":"patch_node","id":"n","x":20}`, true},
		{"person's edge", config.PermModeAsk, "board.canvas", `{"op":"patch_edge","id":"e","label":"new"}`, true},
		{"person's edge accept", config.PermModeAcceptEdits, "board.canvas", `{"op":"patch_edge","id":"e","label":"new"}`, false},
		{"removal ask", config.PermModeAsk, "board.canvas", `{"op":"delete","edges":[{"id":"e"}],"stamp":"old"}`, true},
		{"removal accept", config.PermModeAcceptEdits, "board.canvas", `{"op":"delete","edges":[{"id":"e"}],"stamp":"old"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := &tools.Env{CWD: workspace, SessionDir: bundle, PermissionMode: tc.mode}
			call := llm.ToolCall{Name: "canvas_edit", InputJSON: fmt.Sprintf(`{"file":%q,"ops":[%s]}`, tc.file, tc.op)}
			if d := a.toolPermission(t.Context(), call, env, "agent", preToolUseOutcome{}, false); d.canvasError != nil || d.required != tc.ask {
				if d.canvasError != nil {
					t.Fatal(d.canvasError)
				}
				t.Fatalf("required = %v, want %v", d.required, tc.ask)
			}
		})
	}
}

func TestCanvasEditTurnOwnershipAndGrant(t *testing.T) {
	a, st, _, _ := newDecisionsPromptAgent(t, config.PermModeAsk)
	workspace, bundle := t.TempDir(), t.TempDir()
	const initial = `{"nodes":[{"id":"person","type":"text","text":"hi","x":0,"y":0,"width":260,"height":140}],"edges":[]}`
	for _, file := range []string{"board.canvas", "other.canvas", "third.canvas"} {
		if err := os.WriteFile(filepath.Join(workspace, file), []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ref := canvas.Ref{File: "board.canvas", Workspace: workspace, Bundle: bundle}
	if _, err := canvas.Open(ref); err != nil {
		t.Fatal(err)
	}
	ctx := toolcanvas.WithEditTurn(t.Context())
	env := &tools.Env{CWD: workspace, SessionDir: bundle, PermissionMode: config.PermModeAsk}
	decision := func(ctx context.Context, file, op string) (llm.ToolCall, toolPermissionDecision) {
		t.Helper()
		call := llm.ToolCall{Name: toolcanvas.ToolEdit, InputJSON: fmt.Sprintf(`{"file":%q,"ops":[%s]}`, file, op)}
		d := a.toolPermission(ctx, call, env, "agent", preToolUseOutcome{}, false)
		if d.canvasError != nil {
			t.Fatal(d.canvasError)
		}
		return call, d
	}
	const add = `{"op":"add_node","type":"text","x":40,"y":40}`
	call, d := decision(ctx, ref.File, add)
	if d.required {
		t.Fatal("current-board addition asks")
	}
	out, err := toolcanvas.EditTool().Execute(toolcanvas.AuthorizeEdit(ctx, d.canvasEdit), call.InputJSON, env)
	var r canvas.EditResult
	if err != nil || json.Unmarshal([]byte(out), &r) != nil || r.ID == "" {
		t.Fatalf("added node: %q, %v", out, err)
	}
	patch := fmt.Sprintf(`{"op":"patch_node","id":%q,"x":20}`, r.ID)
	if _, d := decision(ctx, ref.File, patch); d.required {
		t.Fatal("same-turn node change asks")
	}
	if _, d := decision(toolcanvas.WithEditTurn(t.Context()), ref.File, patch); !d.required {
		t.Fatal("a later turn inherited node ownership")
	}
	if _, err := canvas.Edit(ref, []canvas.EditOp{{"op": "add_edge", "fromNode": "person", "fromSide": "right", "toNode": r.ID, "toSide": "left"}}, false); err != nil {
		t.Fatal(err)
	}
	remove := fmt.Sprintf(`{"op":"delete","nodes":[{"id":%q}]}`, r.ID)
	for _, mode := range []string{config.PermModeAsk, config.PermModeAcceptEdits} {
		env.PermissionMode = mode
		if _, d := decision(ctx, ref.File, remove); !d.required {
			t.Fatalf("%s: deleting node with a person's edge did not ask", mode)
		}
	}
	env.PermissionMode = config.PermModeAsk
	_, other := decision(ctx, "other.canvas", add)
	if !other.required || other.canvasGrant == "" {
		t.Fatal("foreign-board addition has no grant option")
	}
	st.AddWriteGrantIfNew(other.canvasGrant)
	if _, d := decision(ctx, "other.canvas", add); d.required {
		t.Fatal("granted board addition asks")
	}
	if _, d := decision(ctx, "third.canvas", add); !d.required {
		t.Fatal("grant leaked to another board")
	}
	removeOther := `{"op":"delete","nodes":[{"id":"person"}]}`
	call, d = decision(ctx, "other.canvas", removeOther)
	if !d.required || d.canvasGrant != "" {
		t.Fatal("addition grant leaked to removal")
	}
	for _, opt := range toolPermissionOptions(call, d, permission.OptionContext{SessionSwitch: true}) {
		if opt.Kind == "allow_always" {
			t.Fatal("removal offers a reusable grant")
		}
	}
}

func TestCanvasEditReadOnlyAndEvalDispatch(t *testing.T) {
	a, st, _, _ := newDecisionsPromptAgent(t, config.PermModeBypass)
	for _, mode := range []string{"ask", "plan"} {
		for _, resume := range []bool{false, true} {
			call := llm.ToolCall{ID: "canvas-test", Name: toolcanvas.ToolEdit, InputJSON: `{}`}
			out, err := a.executeToolCall(t.Context(), call, a.buildToolEnv(mode, ""), mode, st.ID, resume)
			if err != nil || !strings.Contains(strings.ToLower(out), mode+" mode") {
				t.Errorf("%s resume=%v: %q, %v", mode, resume, out, err)
			}
		}
	}
	out, err := a.evalRunner("agent", a.buildToolEnv("agent", ""))(t.Context(), `return await tools.call("canvas_edit", {});`, 5)
	if !strings.Contains(fmt.Sprint(out, err), "unavailable") {
		t.Fatalf("nested eval result: %q, %v", out, err)
	}
}

func TestCanvasEditOwnShowAndCurrentBoardSwitch(t *testing.T) {
	a, _, _, _ := newDecisionsPromptAgent(t, config.PermModeAsk)
	workspace, bundle := t.TempDir(), t.TempDir()
	for _, file := range []string{"board.canvas", "other.canvas"} {
		if err := os.WriteFile(filepath.Join(workspace, file), []byte(`{"nodes":[],"edges":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(workspace, "index.html"), []byte("<!doctype html><title>demo</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := toolcanvas.WithEditTurn(t.Context())
	env := &tools.Env{CWD: workspace, SessionDir: bundle, PermissionMode: config.PermModeAsk, ConfigHome: t.TempDir()}
	show := toolcanvas.ShowTool()
	if out, err := show.Execute(ctx, `{"path":"index.html","file":"board.canvas"}`, env); err != nil {
		t.Fatalf("show failed: %q, %v", out, err)
	}
	ref := canvas.Ref{File: "board.canvas", Workspace: workspace, Bundle: bundle}
	b, err := canvas.Load(ref)
	if err != nil || len(b.Frames) != 1 {
		t.Fatalf("board = %+v, %v", b, err)
	}
	args := fmt.Sprintf(`{"file":"board.canvas","ops":[{"op":"patch_node","id":%q,"x":20}]}`, b.Frames[0].ID)
	call := llm.ToolCall{Name: toolcanvas.ToolEdit, InputJSON: args}
	d := a.toolPermission(ctx, call, env, "agent", preToolUseOutcome{}, false)
	if d.canvasError != nil || d.required {
		t.Fatalf("same-turn frame move asks: %+v", d)
	}
	ref.File = "other.canvas"
	if _, err := canvas.Open(ref); err != nil {
		t.Fatal(err)
	}
	out, err := toolcanvas.EditTool().Execute(toolcanvas.AuthorizeEdit(ctx, d.canvasEdit), args, env)
	if err != nil || !strings.Contains(out, "conflict (409)") {
		t.Fatalf("board switched: %q, %v", out, err)
	}
}

func TestCanvasEditOwnGroupSurvivesShow(t *testing.T) {
	for _, tc := range []struct {
		name          string
		externalWrite bool
	}{
		{"keeps ownership", false},
		{"invalidates ownership after an external write", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, _, _ := newDecisionsPromptAgent(t, config.PermModeAsk)
			workspace, bundle := t.TempDir(), t.TempDir()
			path := filepath.Join(workspace, "board.canvas")
			if err := os.WriteFile(path, []byte(`{"nodes":[],"edges":[]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(workspace, "index.html"), []byte("<!doctype html><title>demo</title>"), 0o600); err != nil {
				t.Fatal(err)
			}
			ref := canvas.Ref{File: "board.canvas", Workspace: workspace, Bundle: bundle}
			if _, err := canvas.Open(ref); err != nil {
				t.Fatal(err)
			}
			ctx := toolcanvas.WithEditTurn(t.Context())
			env := &tools.Env{CWD: workspace, SessionDir: bundle, PermissionMode: config.PermModeAsk, ConfigHome: t.TempDir()}
			prepare := func(ops string) (llm.ToolCall, toolPermissionDecision) {
				t.Helper()
				call := llm.ToolCall{Name: toolcanvas.ToolEdit, InputJSON: `{"file":"board.canvas","ops":[` + ops + `]}`}
				d := a.toolPermission(ctx, call, env, "agent", preToolUseOutcome{}, false)
				if d.canvasError != nil {
					t.Fatal(d.canvasError)
				}
				return call, d
			}
			call, d := prepare(`{"op":"add_node","type":"group","x":0,"y":0,"width":500,"height":400,"label":"Mine"}`)
			out, err := toolcanvas.EditTool().Execute(toolcanvas.AuthorizeEdit(ctx, d.canvasEdit), call.InputJSON, env)
			var added canvas.EditResult
			if err != nil || json.Unmarshal([]byte(out), &added) != nil || added.ID == "" {
				t.Fatalf("add group: %q, %v", out, err)
			}
			patch := fmt.Sprintf(`{"op":"patch_node","id":%q,"expect":{"label":"Mine"},"label":"Renamed"}`, added.ID)
			if _, d := prepare(patch); d.required {
				t.Error("changing the label of an owned group asks before canvas_show")
			}
			if tc.externalWrite {
				contents, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(contents, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if out, err := toolcanvas.ShowTool().Execute(ctx, `{"path":"index.html","file":"board.canvas"}`, env); err != nil {
				t.Fatalf("show failed: %q, %v", out, err)
			}
			// Use a deletion to test ownership independently of group patch policy.
			if _, d := prepare(fmt.Sprintf(`{"op":"delete","nodes":[{"id":%q,"edges":[]}]}`, added.ID)); d.required != tc.externalWrite {
				t.Errorf("deleting the earlier group after canvas_show asks = %v, want %v", d.required, tc.externalWrite)
			}
		})
	}
}

func TestCanvasEditBatchLocalDeletes(t *testing.T) {
	a, _, _, _ := newDecisionsPromptAgent(t, config.PermModeAsk)
	workspace, bundle := t.TempDir(), t.TempDir()
	const data = `{"nodes":[{"id":"person","type":"text","text":"hi","x":0,"y":0,"width":260,"height":140}],"edges":[{"id":"foreign","fromNode":"person","toNode":"temp"}]}`
	path := filepath.Join(workspace, "board.canvas")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := canvas.Open(canvas.Ref{File: "board.canvas", Workspace: workspace, Bundle: bundle})
	if err != nil {
		t.Fatal(err)
	}
	const add = `{"op":"add_node","type":"text","x":40,"y":40,"local":"temp"}`
	const addEdge = `{"op":"add_edge","fromNode":"person","fromSide":"right","toNode":"temp","toSide":"left","local":"temp-edge"}`
	deleteLocal := fmt.Sprintf(`{"op":"delete","nodes":[{"id":"temp","edges":["temp-edge"]}],"stamp":%q}`, canvas.FileStamp(b))
	for _, tc := range []struct {
		name, ops string
		asks      bool
	}{
		{"earlier local node and incident local edge", add + "," + addEdge + "," + deleteLocal, false},
		{"earlier local edge", add + "," + addEdge + `,{"op":"delete","edges":[{"id":"temp-edge"}]}`, false},
		{"later alias is not local yet", deleteLocal + "," + add, true},
		{"alias cannot shadow real node", strings.Replace(add, `"temp"`, `"person"`, 1) + `,{"op":"delete","nodes":[{"id":"person"}]}`, true},
		{"alias cannot shadow real edge", add + "," + strings.Replace(addEdge, `"temp-edge"`, `"foreign"`, 1) + `,{"op":"delete","edges":[{"id":"foreign"}]}`, true},
		{"local alias does not hide separate foreign deletion", add + `,{"op":"delete","nodes":[{"id":"temp"},{"id":"person"}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := &tools.Env{CWD: workspace, SessionDir: bundle, PermissionMode: config.PermModeAsk}
			call := llm.ToolCall{Name: toolcanvas.ToolEdit, InputJSON: `{"file":"board.canvas","ops":[` + tc.ops + `]}`}
			ctx := t.Context()
			d := a.toolPermission(ctx, call, env, "agent", preToolUseOutcome{}, false)
			if d.canvasError != nil || d.required != tc.asks || d.canvasGrant != "" {
				t.Fatalf("decision = %+v, want prompt %v and no reusable grant", d, tc.asks)
			}
			if tc.name == "earlier local node and incident local edge" {
				out, err := toolcanvas.EditTool().Execute(toolcanvas.AuthorizeEdit(ctx, d.canvasEdit), call.InputJSON, env)
				if err != nil || !json.Valid([]byte(out)) {
					t.Fatalf("add and remove local records: %q, %v", out, err)
				}
				got, err := canvas.Load(canvas.Ref{File: "board.canvas", Workspace: workspace, Bundle: bundle})
				if err != nil || len(got.Items) != 1 || got.Items[0].ID != "person" || len(got.Edges) != 1 || got.Edges[0].ID != "foreign" {
					t.Fatalf("foreign records changed: %+v, %v", got, err)
				}
			}
		})
	}
	// The writer protects against collisions with object IDs, not dangling
	// endpoints. Do not waive approval when a generated ID could hit one.
	dangling := strings.Replace(data, `"toNode":"temp"`, `"toNode":"0123456789abcdef"`, 1)
	if err := os.WriteFile(path, []byte(dangling), 0o600); err != nil {
		t.Fatal(err)
	}
	env := &tools.Env{CWD: workspace, SessionDir: bundle, PermissionMode: config.PermModeAcceptEdits}
	call := llm.ToolCall{Name: toolcanvas.ToolEdit, InputJSON: `{"file":"board.canvas","ops":[` + add + `,{"op":"delete","nodes":[{"id":"temp","edges":[]}]}]}`}
	if d := a.toolPermission(t.Context(), call, env, "agent", preToolUseOutcome{}, false); d.canvasError != nil || !d.required {
		t.Fatalf("possible generated-ID collision with a foreign edge: %+v", d)
	}
}

func TestCanvasEditPreparationFailureIsDiscarded(t *testing.T) {
	a, st, dir, sender := newDecisionsPromptAgent(t, config.PermModeAsk)
	env := a.buildToolEnv("agent", dir)
	a.callDisplay, a.callData = json.RawMessage(`{"old":"display"}`), json.RawMessage(`{"old":"data"}`)
	bad := llm.ToolCall{ID: "bad-canvas-edit", Name: toolcanvas.ToolEdit, InputJSON: `{"file":"one.canvas","file":"other.canvas","ops":[{"op":"clone"}]}`}
	out, err := a.executeToolCall(t.Context(), bad, env, "agent", st.ID, false)
	if err != nil || !strings.Contains(out, "duplicate") || len(sender.prompts) != 0 {
		t.Fatalf("validation output %q, %v; prompts %d", out, err, len(sender.prompts))
	}
	meta, err := session.ReadToolCallMeta(dir, bad.ID)
	isAbsent := func(raw json.RawMessage) bool {
		s := strings.TrimSpace(string(raw))
		return s == "" || s == "null"
	}
	if err != nil || meta.Status != "failed" || !isAbsent(meta.Display) || !isAbsent(meta.Data) {
		t.Fatalf("validation metadata = %+v, %v", meta, err)
	}

	workspace := t.TempDir()
	env.CWD = workspace
	if err := os.WriteFile(filepath.Join(workspace, "one.canvas"), []byte(`{"nodes":[],"edges":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sender.reject = true
	declined := llm.ToolCall{ID: "declined-canvas-edit", Name: toolcanvas.ToolEdit, InputJSON: `{"file":"one.canvas","ops":[{"op":"add_node","type":"text","x":0,"y":0}]}`}
	out, err = a.executeToolCall(t.Context(), declined, env, "agent", st.ID, false)
	if err != nil || out != session.ToolResultDeniedByUser || len(sender.prompts) != 1 {
		t.Fatalf("denial output = %q, %v; prompts %d", out, err, len(sender.prompts))
	}
	for _, update := range sender.snapshot() {
		if status, ok := update.(acp.ToolCallStatusUpdate); ok && status.ToolCallID == declined.ID && status.Status == "cancelled" {
			return
		}
	}
	t.Fatal("denial did not emit a cancelled status")
}
