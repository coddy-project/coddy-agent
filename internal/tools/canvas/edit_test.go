package canvas

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	board "github.com/EvilFreelancer/coddy-agent/internal/canvas"
)

const sampleBoard = `{"nodes":[{"id":"sketch","type":"text","text":"Untouched","x":0,"y":0,"width":260,"height":140},{"id":"n","type":"text","text":"Before","x":280,"y":0,"width":260,"height":140},{"id":"remove","type":"text","text":"Remove","x":0,"y":180,"width":260,"height":140}],"edges":[]}`

func TestCanvasEditMixedBatchUndo(t *testing.T) {
	env, bundle := testEnv(t, "site/index.html")
	file := "sample.canvas"
	path := filepath.Join(env.CWD, file)
	if err := os.WriteFile(path, []byte(sampleBoard), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := board.Ref{File: file, Workspace: env.CWD, Bundle: bundle}
	b, err := board.Open(ref)
	if err != nil {
		t.Fatal(err)
	}
	args := fmt.Sprintf(`{"file":%q,"ops":[{"op":"patch_node","id":"n","expect":{"text":"Before"},"text":"After"},{"op":"add_node","type":"group","near":"sketch","label":"Diagram","width":480,"height":330,"local":"group"},{"op":"add_node","type":"text","x":40,"y":40,"text":"Diagram","local":"result"},{"op":"add_edge","fromNode":"sketch","fromSide":"right","toNode":"group","toSide":"left"},{"op":"delete","nodes":[{"id":"remove","edges":[]}],"stamp":%q}]}`, file, board.FileStamp(b))
	ctx := WithEditTurn(t.Context())
	p, err := PrepareEdit(ctx, args, env)
	if err != nil {
		t.Fatal(err)
	}
	out, err := EditTool().Execute(AuthorizeEdit(ctx, p), args, env)
	if err != nil {
		t.Fatal(err)
	}
	var result board.EditResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if result.Undo == "" || len(result.Added) != 3 || result.X < 260 || result.IDs["group"] == "" || result.Revision != b.Revision+1 {
		t.Fatalf("result = %+v", result)
	}
	updated, err := board.Load(ref)
	if err != nil || len(updated.Items) != 4 || len(updated.Edges) != 1 || updated.Edges[0].ToNode != result.IDs["group"] {
		t.Fatalf("updated = %+v, %v", updated, err)
	}
	if _, err := board.Restore(ref, result.Undo); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != sampleBoard {
		t.Fatalf("restored = %s, %v", got, err)
	}
}

func TestCanvasEditRefusals(t *testing.T) {
	env, _ := testEnv(t, "site/index.html")
	const file = "sample.canvas"
	path := filepath.Join(env.CWD, file)
	if err := os.WriteFile(path, []byte(sampleBoard), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, tc := range []struct{ name, op, want string }{
		{"escape", `{"op":"add_node","type":"file","file":"../other.md","x":0,"y":0}`, "workspace"},
		{"mixed operation fields", `{"op":"add_node","type":"text","x":0,"y":0,"nodes":[{"id":"n"}]}`, "unexpected field"},
		{"URL", `{"op":"add_node","type":"link","url":"file:///tmp/no","x":0,"y":0}`, "http"},
		{"page", `{"op":"add_node","type":"file","file":"site/index.html","x":0,"y":0}`, "canvas_show"},
		{"expect", `{"op":"patch_node","id":"n","expect":{"text":"stale"},"text":"new"}`, "conflict (409)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := fmt.Sprintf(`{"file":%q,"ops":[%s]}`, file, tc.op)
			p, err := PrepareEdit(ctx, args, env)
			if err != nil {
				t.Fatal(err)
			}
			out, err := EditTool().Execute(AuthorizeEdit(ctx, p), args, env)
			if !strings.Contains(fmt.Sprint(out, err), tc.want) {
				t.Fatalf("result = %q, %v, want %q", out, err, tc.want)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != sampleBoard {
				t.Fatalf("changed board: %q, %v", got, err)
			}
		})
	}
	const add = `{"file":"sample.canvas","ops":[{"op":"add_node","type":"text","x":0,"y":0}]}`
	p, err := PrepareEdit(ctx, add, env)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(sampleBoard, "Before", "Changed after approval", 1)
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := EditTool().Execute(AuthorizeEdit(ctx, p), add, env); err != nil || !strings.Contains(out, "conflict (409)") {
		t.Fatalf("stale approval result: %q, %v", out, err)
	}
	for _, ambiguous := range []string{
		`{"file":"sample.canvas","file":"other.canvas","ops":[{"op":"clone"}]}`,
		`{"File":"sample.canvas","ops":[{"op":"clone"}]}`,
		`{"file":"sample.canvas","ops":[{"op":"add_node","OP":"delete"}]}`,
		`{"file":"sample.canvas","ops":[{"op":"delete","nodes":[{"id":"n","id":"remove"}]}]}`,
	} {
		if _, err := PrepareEdit(ctx, ambiguous, env); err == nil {
			t.Errorf("accepted ambiguous input %s", ambiguous)
		}
	}
}

func TestCanvasEditSketchGuidance(t *testing.T) {
	for _, d := range []string{EditTool().Definition.Description, ShowTool().Definition.Description} {
		for _, s := range []string{"question", "unless", "plan and ask mode", "Mermaid fence"} {
			if !strings.Contains(d, s) {
				t.Errorf("description missing %q", s)
			}
		}
	}
}
