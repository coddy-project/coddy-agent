package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdvancedBoardProjection(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[
		{"id":"group","type":"group","isCollapsed":true,"background":"paper.PNG","backgroundStyle":"repeat"},
		{"id":"frame","type":"file","file":"page.html","color":"3","zIndex":1e100,"isStartNode":true},
		{"id":"auto","type":"text","styleAttributes":{"shape":"hexagon","mixed":[1],"custom":"keep"}},
		{"id":"back","type":"text","zIndex":-7}
	],"edges":[],"metadata":{"frontmatter":{"keep":true}}}`)
	for _, name := range []string{"paper.PNG", "page.html"} {
		if err := os.WriteFile(filepath.Join(ref.Workspace, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	board, err := Load(ref)
	if err != nil || board.Error != "" {
		t.Fatalf("load: %v %s", err, board.Error)
	}
	values := func(v any) map[string]any {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatal(err)
		}
		return obj
	}
	meta, _ := values(board)["metadata"].(map[string]any)
	front, _ := meta["frontmatter"].(map[string]any)
	if meta["startNode"] != "frame" || front["keep"] != true || meta["version"] != nil {
		t.Errorf("unexpected projection metadata: %v", meta)
	}
	group := values(board.Items[0])
	if group["collapsed"] != true || group["background"] != "paper.PNG" || group["backgroundStyle"] != "repeat" {
		t.Errorf("unexpected group projection: %v", group)
	}
	frame := values(board.Frames[0])
	if frame["zIndex"] != 1e100 || frame["color"] != "3" || !board.Frames[0].Held {
		t.Errorf("unexpected frame projection: %v", frame)
	}
	auto := values(board.Items[1])
	attrs, _ := auto["styleAttributes"].(map[string]any)
	if attrs["shape"] != "hexagon" || attrs["custom"] != "keep" || attrs["mixed"] != nil {
		t.Errorf("unsafe or missing style projection: %v", attrs)
	}
	for i, obj := range []map[string]any{values(board.Items[2]), group, frame, auto} {
		if obj["rank"] != float64(i+1) {
			t.Errorf("rank for item %d: %v", i, obj["rank"])
		}
	}
}

func TestAdvancedUnsafeBackgrounds(t *testing.T) {
	ref := sketchFixture(t, "")
	outside := filepath.Join(t.TempDir(), "outside.png")
	for _, name := range []string{".secret/paper.png", "inside.txt", "paper.png", outside, "dir.png/child"} {
		full := name
		if !filepath.IsAbs(name) {
			full = filepath.Join(ref.Workspace, filepath.FromSlash(name))
		}
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{".secret/paper.png", "inside.txt", outside, "dir.png", "x/../paper.png", "https://example.test/paper.png", `C:\paper.png`, "missing.svg", "//host/share.png"}
	if err := os.Symlink(outside, filepath.Join(ref.Workspace, "alias.png")); err == nil {
		paths = append(paths, "alias.png")
	}
	if err := os.Symlink(filepath.Join(ref.Workspace, ".secret", "paper.png"), filepath.Join(ref.Workspace, "hidden.png")); err == nil {
		paths = append(paths, "hidden.png")
	}
	for _, value := range paths {
		t.Run(value, func(t *testing.T) {
			raw := fmt.Sprintf(`{"nodes":[{"id":"group","type":"group","background":%q,"backgroundStyle":"repeat"}],"edges":[]}`, filepath.ToSlash(value))
			file := filepath.Join(ref.Workspace, ref.File)
			if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			b, err := Load(ref)
			if err != nil || b.Error != "" || len(b.Items) != 1 {
				t.Fatalf("load: %v %s", err, b.Error)
			}
			item, err := json.Marshal(b.Items[0])
			if err != nil || strings.Contains(string(item), `"background"`) {
				t.Errorf("unsafe background projected: %s (%v)", item, err)
			}
			if _, err := Edit(ref, []EditOp{{"op": "patch_node", "id": "group", "x": 1}}, false); err != nil {
				t.Fatal(err)
			}
			if got := readDoc(t, file).nodes[0].str("background"); got != filepath.ToSlash(value) {
				t.Errorf("stored background was changed: %q, want %q", got, value)
			}
		})
	}
}

func TestAdvancedCollapseMigrationAndUndo(t *testing.T) {
	const body = `{"nodes":[{"id":"g","type":"group","isCollapsed":true,"label":"Cluster","backgroundStyle":"repeat"},{"id":"n","type":"text","isStartNode":true}],"edges":[],"metadata":{"custom":"keep"}}`
	ref := sketchFixture(t, body)
	file := filepath.Join(ref.Workspace, ref.File)
	expand := EditOp{"op": "patch_node", "id": "g", "collapsed": nil, "expect": map[string]any{"collapsed": true}}
	result, err := Edit(ref, []EditOp{expand}, false)
	if err != nil || result.Undo == "" {
		t.Fatalf("expand: %+v %v", result, err)
	}
	if _, err := Edit(ref, []EditOp{expand}, false); !errors.Is(err, ErrEditConflict) {
		t.Fatalf("stale collapse state: %v", err)
	}
	d := readDoc(t, file)
	for _, key := range []string{"isCollapsed", "collapsed"} {
		if _, has := d.nodes[0].get(key); has {
			t.Errorf("expand retained %q", key)
		}
	}
	if _, has := d.nodes[1].get("isStartNode"); has {
		t.Error("legacy start key not migrated")
	}
	meta := editChild(d.top, "metadata")
	if string(meta[0].Value) != `"keep"` || meta.str("startNode") != "n" || meta[len(meta)-1].Key != "version" {
		t.Errorf("metadata keys/order: %s", d.Marshal())
	}
	if _, has := meta.get("frontmatter"); has {
		t.Error("migration added frontmatter to existing metadata")
	}
	if _, err := Restore(ref, result.Undo); err != nil {
		t.Fatal(err)
	}
	d = readDoc(t, file)
	if raw, _ := d.nodes[0].get("collapsed"); string(raw) != "true" || d.nodes[0][2].Key != "collapsed" || editChild(d.top, "metadata").str("version") != "1.0-1.0" {
		t.Fatalf("undo lost the versioned collapse state or Obsidian key order: %s", d.Marshal())
	}
}

func TestAdvancedStyleMigrationRefusesPortals(t *testing.T) {
	for _, key := range []string{"portalToFile", "edgesToNodeFromPortal"} {
		body := fmt.Sprintf(`{"nodes":[{"id":"g","type":"group","styleAttributes":{"plugin":42},%q:null}]}`, key)
		ref := sketchFixture(t, body)
		_, err := Edit(ref, []EditOp{{"op": "patch_node", "id": "g", "styleAttributes": map[string]any{"shape": "pill"}, "expect": map[string]any{"styleAttributes.shape": nil}}}, false)
		if !errors.Is(err, ErrEditConflict) || !strings.Contains(err.Error(), "Obsidian") {
			t.Errorf("portal migration (%s): %v", key, err)
		}
		got, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
		if err != nil || string(got) != body {
			t.Errorf("portal board was changed: %s %v", got, err)
		}
	}
}

func TestAdvancedFrameColorUndo(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"f","type":"file","file":"page.html","color":"foreign"}],"edges":[]}`)
	if err := os.WriteFile(filepath.Join(ref.Workspace, "page.html"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	edit := EditOp{"op": "patch_node", "id": "f", "color": "#abc", "expect": map[string]any{"color": "foreign"}}
	r, err := Edit(ref, []EditOp{edit}, false)
	if err != nil || r.Undo == "" {
		t.Fatalf("color: %+v %v", r, err)
	}
	if _, err := Restore(ref, r.Undo); err != nil {
		t.Fatal(err)
	}
	if got := readDoc(t, filepath.Join(ref.Workspace, ref.File)).nodes[0].str("color"); got != "foreign" {
		t.Errorf("undo color = %q", got)
	}
}

func TestAdvancedCollapseVersionedKeepsExactUndo(t *testing.T) {
	const body = `{"nodes":[{"id":"g","type":"group","x":0,"y":0,"width":80,"height":90,"label":"Cluster","background":"paper.png","backgroundStyle":"repeat"},{"id":"n","type":"text"}],"edges":[],"metadata":{"version":"99","frontmatter":{}}}`
	ref := sketchFixture(t, body)
	file := filepath.Join(ref.Workspace, ref.File)
	for _, op := range []EditOp{
		{"op": "patch_node", "id": "g", "collapsed": true},
		{"op": "patch_node", "id": "g", "collapsed": false, "expect": map[string]any{"collapsed": nil}},
		{"op": "patch_node", "id": "n", "collapsed": true, "expect": map[string]any{"collapsed": nil}},
	} {
		if _, err := Edit(ref, []EditOp{op}, false); err == nil {
			t.Errorf("accepted %v", op)
		}
	}
	r, err := Edit(ref, []EditOp{{"op": "patch_node", "id": "g", "collapsed": true, "expect": map[string]any{"collapsed": nil}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, file)
	group := doc.nodes[0]
	if group[2].Key != "collapsed" || group[len(group)-1].Key != "backgroundStyle" || editChild(doc.top, "metadata").str("version") != "99" {
		t.Fatalf("bad group key order or changed version: %s", doc.Marshal())
	}
	if _, err := Restore(ref, r.Undo); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != body {
		t.Errorf("undo changed the original: %s %v", raw, err)
	}
}
