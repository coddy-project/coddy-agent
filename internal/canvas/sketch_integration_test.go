package canvas

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sketchFixture(t *testing.T, data string) Ref {
	t.Helper()
	ws := t.TempDir()
	bundle := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "board.canvas"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return Ref{Workspace: ws, Bundle: bundle, File: "board.canvas"}
}
func sketchReq() SketchRequest {
	return SketchRequest{Shapes: []json.RawMessage{json.RawMessage(`{"kind":"arrow","color":"#fafafa","width":4,"a":{"x":30,"y":30},"b":{"x":70,"y":70}}`)}}
}
func TestSketchIntegrationRendering(t *testing.T) {
	shapes := []json.RawMessage{json.RawMessage(`{"kind":"pen","color":"#fafafa","width":4,"points":[{"x":0,"y":0},{"x":20,"y":10},{"x":40,"y":0}],"pressures":[0.1,0.5,1]}`), json.RawMessage(`{"kind":"arrow","color":"#101010","width":4,"a":{"x":0,"y":0},"b":{"x":30,"y":30}}`), json.RawMessage(`{"kind":"text","color":"#123456","size":20,"at":{"x":0,"y":20},"text":"a very long label"}`)}
	svg, b, err := sketchSVG(shapes, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if b.width < 220 {
		t.Fatalf("text clipped: %+v", b)
	}
	var root struct {
		XMLName xml.Name `xml:"svg"`
		Shapes  string   `xml:"data-coddy-shapes,attr"`
		Inner   string   `xml:",innerxml"`
	}
	if err := xml.Unmarshal(svg, &root); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(root.Shapes), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || len(got[0]["pressures"].([]any)) != 3 {
		t.Fatalf("roundtrip: %s", root.Shapes)
	}
	if !strings.Contains(root.Inner, `data-coddy-outline`) || !strings.Contains(root.Inner, `fill="#101010"`) || !strings.Contains(root.Inner, `stroke-width="6.6"`) {
		t.Fatalf("missing luminance outline, arrow head or pressure width: %s", root.Inner)
	}
}
func TestSketchSavePictureAndUndo(t *testing.T) {
	original := `{"nodes":[{"id":"pic","type":"file","file":"pic.png","x":0,"y":0,"width":200,"height":150}],"edges":[],"metadata":{"custom":42}}`
	ref := sketchFixture(t, original)
	if err := os.WriteFile(filepath.Join(ref.Workspace, "pic.png"), []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	req := sketchReq()
	req.Over = []string{"gone", "pic"}
	res, err := SaveSketch(ref, req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ParseDocument(strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	n := doc.nodes[doc.findNode(res.ID)]
	if n.num("x") != 0 || n.num("y") != 0 || n.num("width") != 200 || n.num("height") != 150 {
		t.Fatalf("picture bounds: %s", b)
	}
	if !strings.Contains(string(b), `"version":"1.0-1.0"`) || !strings.Contains(string(b), `"custom":42`) {
		t.Fatalf("metadata: %s", b)
	}
	svg, err := os.ReadFile(filepath.Join(ref.Workspace, filepath.FromSlash(res.File)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(svg), `data-coddy-picture`) {
		t.Fatalf("picture metadata: %s", svg)
	}
	if _, err := Restore(ref, res.Undo); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
	if string(after) != original {
		t.Fatalf("undo: %s", after)
	}
	if _, err := os.Stat(filepath.Join(ref.Workspace, filepath.FromSlash(res.File))); err != nil {
		t.Fatal(err)
	}
}
func TestSketchSaveReplaceAndSafety(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[],"edges":[]}`)
	first, err := SaveSketch(ref, sketchReq())
	if err != nil {
		t.Fatal(err)
	}
	req := sketchReq()
	req.Replace = first.ID
	req.Stamp = "stale"
	if _, err := SaveSketch(ref, req); !errors.Is(err, ErrEditConflict) {
		t.Fatalf("stale = %v", err)
	}
	req.Stamp = first.Stamp
	second, err := SaveSketch(ref, req)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || second.File == first.File {
		t.Fatalf("replacement: %+v", second)
	}
	t.Run("directory symlink", func(t *testing.T) {
		ref := sketchFixture(t, `{"nodes":[]}`)
		if err := os.Symlink(t.TempDir(), filepath.Join(ref.Workspace, "sketches")); err != nil {
			t.Skip(err)
		}
		if _, err := SaveSketch(ref, sketchReq()); err == nil {
			t.Fatal("accepted symlink")
		}
	})
	t.Run("directory special", func(t *testing.T) {
		ref := sketchFixture(t, `{"nodes":[]}`)
		if err := os.WriteFile(filepath.Join(ref.Workspace, "sketches"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := SaveSketch(ref, sketchReq()); err == nil {
			t.Fatal("accepted non-directory")
		}
	})
}
