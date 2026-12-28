package canvas

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdvancedSetStartNode(t *testing.T) {
	const body = `{"nodes":[{"id":"old","type":"text","isStartNode":true},{"id":"next","type":"text"}],"edges":[]}`
	ref := sketchFixture(t, body)
	file := filepath.Join(ref.Workspace, ref.File)
	for _, op := range []EditOp{
		{"startNode": "next"},
		{"startNode": "next", "expect": map[string]any{"startNode": nil}},
		{"startNode": "missing", "expect": map[string]any{"startNode": "old"}},
		{"expect": map[string]any{"startNode": "old"}},
	} {
		if _, err := SetStartNode(ref, op); err == nil {
			t.Errorf("accepted %v", op)
		}
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != body {
		t.Fatalf("rejected start slide changed the file: %s %v", got, err)
	}
	result, err := SetStartNode(ref, EditOp{"startNode": "next", "expect": map[string]any{"startNode": "old"}})
	if err != nil || result.Undo == "" {
		t.Fatalf("set start slide: %+v %v", result, err)
	}
	if _, err := SetStartNode(ref, EditOp{"startNode": nil, "expect": map[string]any{"startNode": "old"}}); !errors.Is(err, ErrEditConflict) {
		t.Fatalf("stale start slide: %v", err)
	}
	d := readDoc(t, file)
	meta := editChild(d.top, "metadata")
	if d.top[len(d.top)-2].Key != "edges" || d.top[len(d.top)-1].Key != "metadata" ||
		!strings.Contains(string(d.Marshal()), `"frontmatter":{}`) || meta.str("startNode") != "next" || meta.str("version") != "1.0-1.0" {
		t.Fatalf("unexpected metadata: %s", d.Marshal())
	}
	if _, err := Restore(ref, result.Undo); err != nil {
		t.Fatal(err)
	}
	if got := editChild(readDoc(t, file).top, "metadata").str("startNode"); got != "old" {
		t.Errorf("restored start slide = %q", got)
	}
	if _, err := SetStartNode(ref, EditOp{"startNode": nil, "expect": map[string]any{"startNode": "old"}}); err != nil {
		t.Fatal(err)
	}
	meta = editChild(readDoc(t, file).top, "metadata")
	if _, has := meta.get("startNode"); has || meta.str("version") != "1.0-1.0" {
		t.Errorf("clear lost version or left start slide: %v", meta)
	}
}

func TestAdvancedFirstStartSlideUndoKeepsVersion(t *testing.T) {
	ref := sketchFixture(t, "{\n\t\"nodes\":[\n\t\t{\"id\":\"n\",\"type\":\"text\"}\n\t],\n\t\"edges\":[]\n}")
	r, err := SetStartNode(ref, EditOp{"startNode": "n", "expect": map[string]any{"startNode": nil}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ref, r.Undo); err != nil {
		t.Fatal(err)
	}
	meta := editChild(readDoc(t, filepath.Join(ref.Workspace, ref.File)).top, "metadata")
	if len(meta) != 2 || meta[0].Key != "version" || string(meta[0].Value) != `"1.0-1.0"` || meta[1].Key != "frontmatter" || string(meta[1].Value) != `{}` {
		t.Errorf("unexpected migrated metadata after undo: %v", meta)
	}
}
