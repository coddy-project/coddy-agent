package canvas

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardEditSnapshot(t *testing.T) {
	ref, file := obsidianBoard(t)
	body := strings.NewReplacer("Shop", strings.Repeat("a", 301), "# Checkout", strings.Repeat("б", 11000), "opens", strings.Repeat("b", 301)).Replace(obsidianCanvas)
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := Load(ref)
	if err != nil || b.Error != "" {
		t.Fatalf("load: %v %s", err, b.Error)
	}
	for _, object := range []any{b.Items[0], b.Items[1], b.Edges[0]} {
		raw, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"truncated":true`) {
			t.Errorf("missing truncation flag in %.100s", raw)
		}
	}
	stamp := FileStamp(b)
	if err := os.WriteFile(file, []byte(obsidianCanvas), 0600); err != nil {
		t.Fatal(err)
	}
	if FileStamp(b) != stamp {
		t.Error("a stale view acquired the stamp of a newer document")
	}
	fresh, err := Load(ref)
	if err != nil || FileStamp(fresh) == stamp {
		t.Errorf("fresh view did not see the change: %v", err)
	}
}

func TestBoardEditUndo(t *testing.T) {
	ref, file := obsidianBoard(t)
	change := func(_ *Board, d *Document, _ *EditResult) error { d.nodes[1].set("text", "edited"); return nil }
	edit, err := editDocument(ref, true, change)
	if err != nil || edit.Undo == "" || edit.Stamp == "" || edit.Revision != 1 || AgentUndo(ref, edit.Stamp) != edit.Undo {
		t.Fatalf("no undo for the agent change: %+v %v", edit, err)
	}
	if readDoc(t, file).nodes[1].str("text") != "edited" {
		t.Fatal("not saved")
	}
	other := ref
	other.Bundle = t.TempDir()
	if _, err := Restore(other, edit.Undo); !errors.Is(err, ErrEditConflict) {
		t.Errorf("other session: %v", err)
	}
	if _, err := Restore(ref, edit.Undo+"a"); !errors.Is(err, ErrEditConflict) {
		t.Errorf("tampered: %v", err)
	}
	second, err := editDocument(ref, false, func(_ *Board, d *Document, _ *EditResult) error { d.nodes[1].set("text", "second"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ref, edit.Undo); !errors.Is(err, ErrEditConflict) {
		t.Errorf("overwrote a newer edit: %v", err)
	}
	for _, token := range []string{second.Undo, edit.Undo} {
		if _, err := Restore(ref, token); err != nil {
			t.Fatal(err)
		}
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != obsidianCanvas {
		t.Fatalf("undo lost the original: %.120s %v", raw, err)
	}
	if AgentUndo(ref, edit.Stamp) != "" {
		t.Fatal("an undone agent change is still offered")
	}
	if _, err := editDocument(ref, false, change); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ref, edit.Undo); !errors.Is(err, ErrEditConflict) {
		t.Errorf("replay: %v", err)
	}
}

func TestBoardEditPreservesExternalWrite(t *testing.T) {
	ref, file := obsidianBoard(t)
	external := strings.Replace(obsidianCanvas, "Shop", "Note", 1)
	_, err := editDocument(ref, false, func(_ *Board, d *Document, _ *EditResult) error {
		d.nodes[1].set("text", "lost race")
		return os.WriteFile(file, []byte(external), 0600)
	})
	if !errors.Is(err, ErrEditConflict) {
		t.Errorf("missed external change: %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != external {
		t.Fatal("lost concurrent write")
	}
	if st, err := LoadState(ref.Bundle); err != nil || st.Revision != 0 {
		t.Errorf("rejected edit advanced state: %d %v", st.Revision, err)
	}
}

func TestBoardEditMixedFrameUndo(t *testing.T) {
	ref, file := obsidianBoard(t)
	const frame = "fedcba9876543210"
	const card = "0123456789abcdef"
	result, err := editDocument(ref, false, func(_ *Board, d *Document, _ *EditResult) error { d.removeNode(card); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Remove(ref, frame); err != nil {
		t.Fatal(err)
	}
	if _, err = Restore(ref, result.Undo); err != nil {
		t.Fatal(err)
	}
	d := readDoc(t, file)
	if d.findNode(frame) >= 0 || d.findNode(card) < 0 || len(d.edges) != 1 || d.edges[0].str("id") != "e2" {
		t.Fatal("undo restored a frame or lost a card or edge")
	}
}

func TestBoardEditChecksResolvedExtension(t *testing.T) {
	ref, _ := obsidianBoard(t)
	ref.File = "alias.canvas"
	target := filepath.Join(ref.Workspace, "settings.json")
	if err := os.WriteFile(target, []byte(`{"untouched":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(ref.Workspace, ref.File)); err != nil {
		t.Skip(err)
	}
	if _, err := Load(ref); err == nil {
		t.Error("a non-canvas target was read as a board")
	}
	if _, err := Open(ref); err == nil {
		t.Error("a non-canvas target became the current board")
	}
}

func TestBoardEditNearOrigin(t *testing.T) {
	ref, _ := obsidianBoard(t)
	r, err := Edit(ref, []EditOp{
		{"op": "add_node", "type": "text", "local": "origin", "x": 1, "y": 0},
		{"op": "add_node", "type": "group", "near": "origin", "width": 400, "height": 200},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil || !strings.Contains(string(data), `"y":0`) {
		t.Fatalf("missing group coordinate: %s %v", data, err)
	}
}

func TestBoardEditSketchReplacement(t *testing.T) {
	for _, file := range []string{"page.html", "picture.svg"} {
		ref := sketchFixture(t, `{"nodes":[{"id":"art","type":"file","file":"`+file+`","coddy":{"sketch":true,"plugin":"extra"},"styleAttributes":{"shape":"rectangle"},"color":"3","x":0,"y":0,"width":80,"height":80}],"edges":[]}`)
		b, err := Load(ref)
		if err != nil {
			t.Fatal(err)
		}
		req := sketchReq()
		req.Stamp, req.Replace = FileStamp(b), "art"
		_, err = SaveSketch(ref, req)
		if file == "page.html" {
			if err == nil {
				t.Error("sketch replaced an HTML page")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		n := readDoc(t, filepath.Join(ref.Workspace, ref.File)).nodes[0]
		if n.str("color") != "3" || editChild(n, coddyExt).str("plugin") != "extra" || editChild(n, "styleAttributes").str("shape") != "rectangle" {
			t.Error("sketch replacement lost unrelated fields")
		}
	}
}

func TestBoardEditEmptyLabel(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"a","type":"group","label":""},{"id":"b","type":"group"}],"edges":[{"id":"e","fromNode":"a","toNode":"b","label":""}]}`)
	for _, c := range []struct{ op, id string }{{"patch_node", "a"}, {"patch_node", "b"}, {"patch_edge", "e"}} {
		change := EditOp{"op": c.op, "id": c.id, "label": "title", "expect": map[string]any{"label": nil}}
		if _, err := Edit(ref, []EditOp{change}, false); err != nil {
			t.Errorf("%s: %v", c.id, err)
			continue
		}
		if _, err := Edit(ref, []EditOp{change}, false); !errors.Is(err, ErrEditConflict) {
			t.Errorf("%s: missed newer label: %v", c.id, err)
		}
	}
}

func TestBoardEditAmbiguousIDs(t *testing.T) {
	for _, source := range []string{
		`{"nodes":[{"id":"a","type":"text"},{"id":"a","type":"text","text":"unrelated"}],"edges":[]}`,
		`{"nodes":[{"id":"a","type":"text"}],"edges":[{"id":"e"},{"id":"e"}]}`,
		`{"nodes":[{"id":"a","type":"text"}],"edges":[{"id":"a"}]}`,
	} {
		ref := sketchFixture(t, source)
		_, err := Edit(ref, []EditOp{{"op": "delete", "stamp": contentStamp([]byte(source)), "nodes": []any{map[string]any{"id": "a", "edges": []any{}}}}}, false)
		if err == nil {
			t.Errorf("accepted duplicate ID: %s", source)
		}
		if got, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File)); err != nil || string(got) != source {
			t.Errorf("ambiguous deletion changed the file: %s %v", got, err)
		}
	}
}

func TestBoardEditFrameOnlyEdgeUndo(t *testing.T) {
	ref, _ := obsidianBoard(t)
	const frame = "fedcba9876543210"
	r, err := Edit(ref, []EditOp{{"op": "add_edge", "fromNode": "0123456789abcdef", "fromSide": "right", "toNode": frame, "toSide": "left"}}, true)
	if err != nil || r.Undo == "" {
		t.Fatalf("edit: %+v %v", r, err)
	}
	if _, err = Remove(ref, frame); err != nil {
		t.Fatal(err)
	}
	if _, err = Restore(ref, r.Undo); err == nil {
		if _, err = Restore(ref, r.Undo); !errors.Is(err, ErrEditConflict) {
			t.Errorf("reused a no-op receipt: %v", err)
		}
	}
}

func TestBoardEditImportedEmptyCard(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"blank","type":"text"}]}`)
	change := EditOp{"op": "patch_node", "id": "blank", "text": "Body", "expect": map[string]any{"text": ""}}
	if _, err := Edit(ref, []EditOp{change}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Edit(ref, []EditOp{change}, false); !errors.Is(err, ErrEditConflict) {
		t.Fatalf("overwrote changed body: %v", err)
	}
}
