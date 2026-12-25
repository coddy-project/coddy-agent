package canvas

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func operationsFixture(t *testing.T, data string) (*Board, *Document) {
	t.Helper()
	board := &Board{Workspace: t.TempDir(), File: "demo.canvas", stamp: contentStamp([]byte(data))}
	if err := os.WriteFile(board.filePath(), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := ParseDocument(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return board, doc
}

func operationsInput(t *testing.T, input string) []EditOp {
	t.Helper()
	var ops []EditOp
	if err := json.Unmarshal([]byte(input), &ops); err != nil {
		t.Fatal(err)
	}
	return ops
}

func TestCanvasOperationsAddNearAndLocal(t *testing.T) {
	b, d := operationsFixture(t, `{"nodes":[{"id":"obstacle","type":"text","x":180,"y":0,"width":260,"height":140,"text":""}]}`)
	var out EditResult
	err := applyEdits(b, d, operationsInput(t, `[
		{"op":"add_node","type":"text","local":"source","x":0,"y":0,"text":"<source>"},
		{"op":"add_node","type":"group","local":"group","near":"source","width":300,"height":200,"label":"Result","styleAttributes":{"border":"invisible"}},
		{"op":"add_edge","local":"line","fromNode":"source","fromSide":"right","toNode":"group","toSide":"left","label":"before"},
		{"op":"patch_edge","id":"line","label":null,"expect":{"label":"before"}},
		{"op":"patch_node","id":"source","text":"after","width":1,"height":1,"expect":{"text":"<source>"}}
	]`), &out, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Added) != 3 || len(out.IDs) != 3 || out.X < 440 || out.Y != 0 {
		t.Fatalf("edit result = %+v", out)
	}
	source := d.nodes[d.findNode(out.IDs["source"])]
	if source.str("text") != "after" || source.num("width") != 60 || source.num("height") != 40 {
		t.Fatalf("source = %v", source)
	}
	if len(d.edges) != 1 || d.edges[0].str("fromNode") != out.IDs["source"] || d.edges[0].str("toNode") != out.IDs["group"] {
		t.Fatalf("edges = %v", d.edges)
	}
	if _, present := d.edges[0].get("label"); present {
		t.Fatal("null label was not removed")
	}
}

func TestCanvasOperationsRejectInvalid(t *testing.T) {
	for _, tc := range []struct{ name, op, want string }{
		{"no type", `{"op":"add_node","x":0,"y":0}`, "type"},
		{"null x", `{"op":"add_node","type":"text","x":null,"y":0}`, "x"},
		{"fractional size", `{"op":"add_node","type":"text","x":0,"y":0,"width":60.5}`, "width"},
		{"required null", `{"op":"patch_node","id":"card","text":null,"expect":{"text":"before"}}`, "text"},
		{"unchecked text", `{"op":"patch_node","id":"card","text":"after"}`, "expect"},
		{"url scheme", `{"op":"add_node","type":"link","x":0,"y":0,"url":"javascript:alert(1)"}`, "http"},
		{"empty host", `{"op":"add_node","type":"link","x":0,"y":0,"url":"https:///host"}`, "http"},
		{"bad color", `{"op":"patch_node","id":"card","color":"purple"}`, "color"},
		{"bad style", `{"op":"patch_node","id":"card","styleAttributes":{"border":"url(x)"}}`, "styleAttributes"},
		{"bad edge end", `{"op":"add_edge","fromNode":"card","fromSide":"right","toNode":"card","toSide":"left","toEnd":"circle"}`, "toEnd"},
		{"absent endpoint", `{"op":"add_edge","fromNode":"card","fromSide":"right","toNode":"gone","toSide":"left"}`, "gone"},
		{"absent expansion source", `{"op":"add_node","type":"text","x":1,"y":2,"edge":{"from":"gone","fromSide":"right"}}`, "gone"},
		{"non-group near", `{"op":"add_node","type":"text","near":"card","width":300,"height":200}`, "near"},
		{"missing near size", `{"op":"add_node","type":"group","near":"card","width":300}`, "height"},
		{"page", `{"op":"add_node","type":"file","x":0,"y":0,"file":"live.HTML"}`, "canvas_show"},
		{"page replacement", `{"op":"patch_node","id":"page","file":"a.md","expect":{"file":"live.html"}}`, "canvas_show"},
		{"unlock root", `{"op":"patch_node","id":"page","root":"."}`, "root"},
		{"node deletion via wrong route", `{"op":"delete","nodes":[{"id":"page"}]}`, "frame"},
		{"standalone frame clone", `{"op":"clone","clone":["page"],"dx":20,"dy":20}`, "frame"},
		{"delete needs precondition", `{"op":"delete","nodes":[{"id":"card","expect":{"text":"before"},"edges":[]}]}`, "expect"},
		{"text limit", `{"op":"patch_node","id":"card","text":"` + strings.Repeat("a", maxItemText+1) + `","expect":{"text":"before"}}`, "text"},
		{"label limit", `{"op":"add_node","type":"group","x":0,"y":0,"label":"` + strings.Repeat("a", maxReportText+1) + `"}`, "label"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, d := operationsFixture(t, `{"nodes":[{"id":"card","type":"text","x":0,"y":0,"width":260,"height":140,"text":"before"},{"id":"page","type":"file","x":0,"y":0,"width":390,"height":844,"file":"live.html"}]}`)
			var out EditResult
			if err := applyEdits(b, d, operationsInput(t, "["+tc.op+"]"), &out, true); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCanvasOperationsFilePaths(t *testing.T) {
	b, d := operationsFixture(t, `{"nodes":[]}`)
	outside := filepath.Join(t.TempDir(), "outside.md")
	for _, file := range []string{outside, filepath.Join(b.Workspace, "note.md"), filepath.Join(b.Workspace, ".private.md"), filepath.Join(b.Workspace, "page.htm")} {
		if err := os.WriteFile(file, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out EditResult
	if err := applyEdits(b, d, []EditOp{{"op": "add_node", "type": "file", "x": float64(0), "y": float64(0), "file": "note.md"}}, &out, false); err != nil || len(d.nodes) != 1 || d.nodes[0].str("file") != "note.md" {
		t.Fatalf("regular file: out=%+v err=%v", out, err)
	}
	bad := []string{outside, ".private.md", "page.htm"}
	if os.Symlink(outside, filepath.Join(b.Workspace, "escape.md")) == nil {
		bad = append(bad, "escape.md")
	}
	if os.Symlink(filepath.Join(b.Workspace, "page.htm"), filepath.Join(b.Workspace, "page.md")) == nil {
		bad = append(bad, "page.md")
		alias := slices.Clone(d.nodes[0])
		alias.set("id", "alias")
		alias.set("file", "page.md")
		d.nodes = append(d.nodes, alias)
		ops := operationsInput(t, `[{"op":"patch_node","id":"alias","file":"note.md","expect":{"file":"page.md"}}]`)
		if err := applyEdits(b, d, ops, &EditResult{}, false); err == nil || !strings.Contains(err.Error(), "canvas_show") {
			t.Errorf("patch of a page alias: %v", err)
		}
	}
	for _, f := range bad {
		if err := applyEdits(b, d, []EditOp{{"op": "patch_node", "id": out.ID, "file": f, "expect": map[string]any{"file": "note.md"}}}, &EditResult{}, false); err == nil {
			t.Errorf("accepted %q", f)
		}
	}
}

func TestCanvasOperationsCloneWholeObjectsExceptFrames(t *testing.T) {
	long := strings.Repeat("x", maxItemText+1)
	b, d := operationsFixture(t, `{"nodes":[
		{"id":"g","type":"group","x":0,"y":0,"width":900,"height":900},
		{"id":"card","type":"text","x":0,"y":0,"width":260,"height":140,"text":"`+long+`","custom":42},
		{"id":"other","type":"text","x":500,"y":0,"width":260,"height":140,"text":"other"},
		{"id":"page","type":"file","file":"app.html","x":0,"y":180,"width":390,"height":700}
	], "edges":[{"id":"e","fromNode":"card","toNode":"other","custom":42},{"id":"f","fromNode":"card","toNode":"page"}]}`)
	var out EditResult
	if err := applyEdits(b, d, operationsInput(t, `[{"op":"clone","clone":["g","card"],"dx":20,"dy":40}]`), &out, false); err != nil {
		t.Fatal(err)
	}
	if len(out.IDs) != 4 || len(out.Added) != 4 || len(out.Skipped) != 1 || out.Skipped[0] != "page" || len(d.nodes) != 7 || len(d.edges) != 3 {
		t.Fatalf("clone result = %+v, nodes=%d, edges=%d", out, len(d.nodes), len(d.edges))
	}
	card := d.nodes[d.findNode(out.IDs["card"])]
	if card.str("text") != long || card.num("custom") != 42 || card.num("x") != 20 || card.num("y") != 40 || d.edges[2].num("custom") != 42 || d.edges[2].str("toNode") != out.IDs["other"] {
		t.Fatal("clone did not preserve the raw objects and update references")
	}
}

func TestCanvasOperationsDeleteStampEdgesAndFrames(t *testing.T) {
	const data = `{"nodes":[{"id":"card","type":"text","text":"before","x":1,"y":2,"width":260,"height":140},{"id":"page","type":"file","file":"app.html"}],"edges":[{"id":"e","fromNode":"card","toNode":"page"}]}`
	for _, tc := range []struct {
		name, payload   string
		agent, conflict bool
		remaining       int
	}{
		{"late edge", `{"op":"delete","nodes":[{"id":"card","edges":[]}],"stamp":"STAMP"}`, false, true, 2},
		{"tool and frame", `{"op":"delete","nodes":[{"id":"card","edges":[]}],"frames":["page"],"stamp":"STAMP"}`, true, false, 0},
		{"web and frame", `{"op":"delete","nodes":[{"id":"card","edges":[]}],"frames":["page"],"stamp":"STAMP"}`, false, false, 1},
		{"stale stamp", `{"op":"delete","nodes":[{"id":"card","edges":["e"]}],"stamp":"wrong"}`, false, true, 2},
		{"expect all", `{"op":"delete","nodes":[{"id":"card","expect":{"type":"text","text":"before","x":1,"y":2,"width":260,"height":140},"edges":["e"]}],"edges":[{"id":"e","expect":{"fromNode":"card","toNode":"page"}}]}`, false, false, 1},
		{"stale expect", `{"op":"patch_node","id":"card","text":"after","expect":{"text":"bef"}}`, false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, d := operationsFixture(t, data)
			b.Frames = []Frame{{ID: "page"}}
			ops := operationsInput(t, "["+strings.ReplaceAll(tc.payload, "STAMP", FileStamp(*b))+"]")
			err := applyEdits(b, d, ops, &EditResult{}, tc.agent)
			if (tc.conflict && !errors.Is(err, ErrEditConflict)) || (!tc.conflict && err != nil) || len(d.nodes) != tc.remaining {
				t.Fatalf("err=%v, remaining nodes=%d", err, len(d.nodes))
			}
			if !tc.conflict && len(d.edges) != 0 {
				t.Fatalf("retained %v", d.edges)
			}
			if tc.agent && (!b.removed || len(b.Frames) != 0) {
				t.Fatal("frame bookkeeping did not record removal")
			}
		})
	}
}

func TestCanvasOperationsFrameGeometry(t *testing.T) {
	b, d := operationsFixture(t, `{"nodes":[{"id":"page","type":"file","file":"app.html","x":0,"y":0,"width":1280,"height":800,"coddy":{"title":"app","custom":42}}]}`)
	b.Frames = []Frame{{ID: "page", Device: "desktop", Width: 1280, Height: 800, Gen: 3, Root: "."}}
	if err := applyEdits(b, d, operationsInput(t, `[{"op":"patch_node","id":"page","device":"phone","x":200000}]`), &EditResult{}, false); err != nil {
		t.Fatal(err)
	}
	n := d.nodes[0]
	if n.num("width") != 390 || n.num("height") != 844 || n.num("x") != 100000 || !strings.Contains(string(d.Marshal()), `"custom":42`) || b.Frames[0].Gen != 3 || b.Frames[0].Root != "." {
		t.Fatalf("geometry or frame state not preserved: %s (%+v)", d.Marshal(), b.Frames)
	}
}

func TestCanvasOperationsClonePreservesLargeCoordinates(t *testing.T) {
	b, d := operationsFixture(t, `{"nodes":[{"id":"large","type":"text","x":120000,"y":160000,"width":260,"height":140,"text":"large canvas"}]}`)
	var out EditResult
	if err := applyEdits(b, d, operationsInput(t, `[{"op":"clone","clone":["large"],"dx":20,"dy":40}]`), &out, false); err != nil {
		t.Fatal(err)
	}
	if n := d.nodes[d.findNode(out.IDs["large"])]; n.num("x") != 120020 || n.num("y") != 160040 {
		t.Fatalf("cloned coordinates: %v", n)
	}
}

func TestCanvasOperationsStyleExpansionAndPicture(t *testing.T) {
	b, d := operationsFixture(t, `{"nodes":[{"id":"picture","type":"file","file":"pic.svg","x":0,"y":0,"width":100,"height":50,"styleAttributes":{"shape":"rectangle","custom":42}}]}`)
	var out EditResult
	ops := operationsInput(t, `[
  {"op":"patch_node","id":"picture","width":120,"styleAttributes":{"shape":null,"border":"invisible"},"expect":{"styleAttributes.shape":"rectangle","styleAttributes.border":null}},
  {"op":"add_node","type":"text","x":180,"y":0,"edge":{"from":"picture","fromSide":"right"}},
  {"op":"add_edge","fromNode":"picture","fromSide":"right","toNode":"picture","toSide":"left","styleAttributes":{"path":"long-dashed","arrow":"thin-triangle"}}
 ]`)
	if err := applyEdits(b, d, ops, &out, false); err != nil {
		t.Fatal(err)
	}
	picture := d.nodes[0]
	attrs := editChild(picture, "styleAttributes")
	if picture.num("height") != 60 || attrs.num("custom") != 42 || attrs.str("border") != "invisible" || attrs.str("shape") != "" {
		t.Fatalf("picture: %v", picture)
	}
	if version := editChild(d.top, "metadata").str("version"); version != "1.0-1.0" {
		t.Fatalf("metadata.version=%q", version)
	}
	if len(d.edges) != 2 || d.edges[0].str("toNode") != d.nodes[1].str("id") || d.edges[0].str("toSide") != "left" {
		t.Fatalf("edges: %v", d.edges)
	}
}

func TestCanvasOperationsDeleteStampedProjectedStyles(t *testing.T) {
	b, d := operationsFixture(t, `{"nodes":[{"id":"card","type":"text","x":0,"y":0,"width":260,"height":140,"text":"before","styleAttributes":{"shape":"rectangle","custom":42}}]}`)
	ops := operationsInput(t, `[{"op":"delete","nodes":[{"id":"card","edges":[],"expect":{"styleAttributes":{"shape":"rectangle"}}}],"stamp":"STAMP"}]`)
	ops[0]["stamp"] = FileStamp(*b)
	if err := applyEdits(b, d, ops, &EditResult{}, false); err != nil {
		t.Fatal(err)
	}
	if len(d.nodes) != 0 {
		t.Fatal("card was not deleted")
	}
}

func TestCanvasOperationsSharedPatchBytes(t *testing.T) {
	const source = `{"nodes":[{"id":"card","type":"text","text":"before","extra":42,"x":0,"y":0,"width":260,"height":140}]}`
	ops := operationsInput(t, `[{"op":"patch_node","id":"card","expect":{"text":"before"},"text":"<whole>"}]`)
	b, browser := operationsFixture(t, source)
	if err := applyEdits(b, browser, ops, &EditResult{}, false); err != nil {
		t.Fatal(err)
	}
	b, agent := operationsFixture(t, source)
	if err := applyEdits(b, agent, ops, &EditResult{}, true); err != nil {
		t.Fatal(err)
	}
	if string(browser.Marshal()) != string(agent.Marshal()) || !strings.Contains(string(agent.Marshal()), `"text":"<whole>","extra":42`) {
		t.Fatalf("browser and agent must preserve identical Obsidian bytes:\n%s\n%s", browser.Marshal(), agent.Marshal())
	}
}

func TestCanvasOperationsRejectIncompatibleStyleStorage(t *testing.T) {
	for _, tc := range []struct{ name, stored, payload, field string }{
		{"node style array", `{"nodes":[{"id":"card","type":"text","text":"old","styleAttributes":[42]}]}`, `[{"op":"patch_node","id":"card","text":"new","styleAttributes":{"shape":"pill"},"expect":{"text":"old","styleAttributes.shape":null}}]`, "styleAttributes"},
		{"edge style scalar", `{"edges":[{"id":"line","label":"old","styleAttributes":"foreign"}]}`, `[{"op":"patch_edge","id":"line","label":"new","styleAttributes":{"path":"dotted"},"expect":{"label":"old","styleAttributes.path":null}}]`, "styleAttributes"},
		{"metadata null", `{"nodes":[{"id":"card","type":"text","text":"old"}],"metadata":null}`, `[{"op":"patch_node","id":"card","text":"new","styleAttributes":{"shape":"pill"},"expect":{"text":"old","styleAttributes.shape":null}}]`, "metadata"},
		{"metadata scalar", `{"metadata":"foreign"}`, `[{"op":"add_node","type":"text","x":0,"y":0,"styleAttributes":{"shape":"pill"}}]`, "metadata"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, d := operationsFixture(t, tc.stored)
			before := string(d.Marshal())
			err := applyEdits(b, d, operationsInput(t, tc.payload), &EditResult{}, false)
			if err == nil || !strings.Contains(err.Error(), tc.field) || string(d.Marshal()) != before {
				t.Fatalf("err=%v; document=%s, want unchanged %s", err, d.Marshal(), before)
			}
		})
	}
}

func TestCanvasOperationsStylePreservesMetadataExtensions(t *testing.T) {
	b, d := operationsFixture(t, `{"nodes":[{"id":"card","type":"text","styleAttributes":{"plugin":[1,2]}}],"metadata":{"frontmatter":{"categories":["test"]},"plugin":{"keep":true}}}`)
	if err := applyEdits(b, d, operationsInput(t, `[{"op":"patch_node","id":"card","styleAttributes":{"shape":"pill"},"expect":{"styleAttributes.shape":null}}]`), &EditResult{}, false); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"categories":["test"]`, `"plugin":{"keep":true}`, `"plugin":[1,2]`, `"version":"1.0-1.0"`, `"shape":"pill"`} {
		if !strings.Contains(string(d.Marshal()), s) {
			t.Fatalf("lost %s in %s", s, d.Marshal())
		}
	}
}

func TestCanvasOperationsExpectOnlyDeleteChecksAllIncidentEdges(t *testing.T) {
	const source = `{"nodes":[{"id":"card","type":"text","text":"old","x":0,"y":0,"width":260,"height":140},{"id":"other","type":"text"}],"edges":[{"id":"line","fromNode":"card","toNode":"other","label":"new","plugin":42}]}`
	const body = `{"op":"delete","nodes":[{"id":"card","expect":{"type":"text","text":"old","x":0,"y":0,"width":260,"height":140},"edges":["line"]}]`
	for _, tc := range []struct {
		name, extra, want string
		conflict          bool
	}{
		{"IDs only", ``, "edge", false},
		{"incomplete edge", `,"edges":[{"id":"line","expect":{"fromNode":"card","toNode":"other","label":"new"}}]`, "expect", false},
		{"same ID changed label", `,"edges":[{"id":"line","expect":{"fromNode":"card","toNode":"other","label":"old","plugin":42}}]`, "label", true},
		{"full expectations", `,"edges":[{"id":"line","expect":{"fromNode":"card","toNode":"other","label":"new","plugin":42}}]`, "", false},
		{"with stamp", `,"stamp":"STAMP"`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, d := operationsFixture(t, source)
			before := string(d.Marshal())
			err := applyEdits(b, d, operationsInput(t, "["+body+strings.ReplaceAll(tc.extra, "STAMP", FileStamp(*b))+"}]"), &EditResult{}, false)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, ErrEditConflict) != tc.conflict || string(d.Marshal()) != before {
					t.Fatalf("err=%v, document=%s", err, d.Marshal())
				}
			} else if err != nil || len(d.nodes) != 1 || len(d.edges) != 0 {
				t.Fatalf("err=%v, document=%s", err, d.Marshal())
			}
		})
	}
}
