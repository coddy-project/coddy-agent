package canvas

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSketchFailedWriteCleansFile(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[],"metadata":"invalid"}`)
	before, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveSketch(ref, sketchReq()); err == nil {
		t.Fatal("accepted invalid metadata")
	}
	after, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("board changed on failure")
	}
	entries, err := os.ReadDir(filepath.Join(ref.Workspace, "sketches"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("orphaned files: %v", entries)
	}
}

func TestSketchCommitFailureCleansFile(t *testing.T) {
	data := `{"nodes":[],"payload":"` + strings.Repeat("a", maxDocumentBytes-100) + `"}`
	ref := sketchFixture(t, data)
	if _, err := SaveSketch(ref, sketchReq()); err == nil {
		t.Fatal("oversized resulting board was accepted")
	}
	got, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != data {
		t.Fatal("board changed despite failed commit")
	}
	entries, err := os.ReadDir(filepath.Join(ref.Workspace, "sketches"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("orphaned files: %v", entries)
	}
}

func TestSketchBoardWriteFailureCleansFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory mode bits are not access controls on Windows")
	}
	ref := sketchFixture(t, `{"nodes":[],"edges":[]}`)
	if err := os.Mkdir(filepath.Join(ref.Workspace, "sketches"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ref.Workspace, 0500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(ref.Workspace, 0700) }()
	probe, err := os.Create(filepath.Join(ref.Workspace, "probe"))
	if err == nil {
		_ = probe.Close()
		_ = os.Remove(filepath.Join(ref.Workspace, "probe"))
		t.Skip("process bypasses directory permissions")
	}
	if _, err := SaveSketch(ref, sketchReq()); err == nil {
		t.Fatal("board write unexpectedly succeeded")
	}
	entries, err := os.ReadDir(filepath.Join(ref.Workspace, "sketches"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("orphaned SVG after board write failure: %v", entries)
	}
	if st, err := LoadState(ref.Bundle); err != nil || st.Revision != 0 {
		t.Errorf("failed board write advanced the revision: %d %v", st.Revision, err)
	}
	board, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
	if err != nil {
		t.Fatal(err)
	}
	if string(board) != `{"nodes":[],"edges":[]}` {
		t.Fatalf("board changed: %s", board)
	}
}
func TestSketchReplacementPreservesEdges(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"other","type":"text","x":0,"y":0,"width":60,"height":40,"text":"x"}],"edges":[]}`)
	first, err := SaveSketch(ref, sketchReq())
	if err != nil {
		t.Fatal(err)
	}
	// The added edge is intentionally outside sketch code, like another editor.
	name := filepath.Join(ref.Workspace, ref.File)
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ParseDocument(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	edge := object{}
	edge.set("id", "edge")
	edge.set("fromNode", first.ID)
	edge.set("toNode", "other")
	doc.edges = append(doc.edges, edge)
	if err := os.WriteFile(name, doc.Marshal(), 0600); err != nil {
		t.Fatal(err)
	}
	req := sketchReq()
	req.Replace = first.ID
	req.Stamp = first.Stamp
	if _, err := SaveSketch(ref, req); !errors.Is(err, ErrEditConflict) {
		t.Fatalf("stale replacement: %v", err)
	}
	board, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	req.Stamp = FileStamp(board)
	second, err := SaveSketch(ref, req)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("id changed: %+v", second)
	}
	raw, err = os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	doc, err = ParseDocument(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.edges) != 1 || doc.edges[0].str("fromNode") != first.ID {
		t.Fatal("edge not preserved")
	}
}
func TestSketchRejectsNullVariantFields(t *testing.T) {
	for _, s := range []string{`{"kind":"text","color":"#112233","size":20,"at":{"x":1,"y":1},"text":null}`, `{"kind":"pen","color":"#112233","width":2,"points":[{"x":1,"y":1}],"pressures":null}`, `{"kind":"rect","color":"#112233","width":2,"a":{"x":1,"y":1},"b":{"x":2,"y":2},"text":"bad"}`} {
		if _, _, err := sketchSVG([]json.RawMessage{json.RawMessage(s)}, nil); err == nil {
			t.Fatalf("accepted %s", s)
		}
	}
}

func TestSketchRefusesSpecialDirectoryAndKeepsOccupiedNames(t *testing.T) {
	t.Run("socket", func(t *testing.T) {
		ref := sketchFixture(t, `{"nodes":[]}`)
		listener, err := net.Listen("unix", filepath.Join(ref.Workspace, "sketches"))
		if err != nil {
			t.Skip(err)
		}
		defer func() { _ = listener.Close() }()
		if _, err := SaveSketch(ref, sketchReq()); err == nil {
			t.Fatal("accepted socket as directory")
		}
	})
	t.Run("occupied", func(t *testing.T) {
		ref := sketchFixture(t, `{"nodes":[]}`)
		dir := filepath.Join(ref.Workspace, "sketches")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dir, "board-1.svg")
		if err := os.WriteFile(name, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := SaveSketch(ref, sketchReq())
		if err != nil {
			t.Fatal(err)
		}
		if result.File != "sketches/board-2.svg" {
			t.Fatalf("file = %s", result.File)
		}
		contents, err := os.ReadFile(name)
		if err != nil || string(contents) != "keep" {
			t.Fatalf("occupied file changed: %q, %v", contents, err)
		}
	})
}

func TestSketchSaveNeverExceedsReaderLimit(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[]}`)
	points := strings.TrimSuffix(strings.Repeat(`{"x":10,"y":10},`, 14000), ",")
	pressures := strings.TrimSuffix(strings.Repeat(`0.6,`, 14000), ",")
	shape := json.RawMessage(`{"kind":"pen","color":"#ffffff","width":2,"points":[` + points + `],"pressures":[` + pressures + `]}`)
	res, err := SaveSketch(ref, SketchRequest{Shapes: []json.RawMessage{shape}})
	if err != nil {
		if !strings.Contains(err.Error(), "SVG") {
			t.Fatal(err)
		}
		return
	}
	info, err := os.Stat(filepath.Join(ref.Workspace, res.File))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 4_000_000 {
		t.Fatalf("wrote %d bytes that the sketch reader cannot open", info.Size())
	}
}

func TestSketchRollbackKeepsReplacement(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	file, err := root.OpenFile("sketch.svg", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := root.Rename("sketch.svg", "original.svg"); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("sketch.svg", []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := removeReservedSketch(root, "sketch.svg", identity); err == nil {
		t.Fatal("expected changed entry to be reported")
	}
	data, err := root.ReadFile("sketch.svg")
	if err != nil || string(data) != "replacement" {
		t.Fatalf("replacement lost: %q, %v", data, err)
	}
	if err := removeReservedSketch(root, "original.svg", identity); err != nil {
		t.Fatal(err)
	}
	if err := removeReservedSketch(root, "original.svg", identity); err != nil {
		t.Fatalf("already absent: %v", err)
	}
}

func TestSketchSelectsOneFittingPicture(t *testing.T) {
	for _, tc := range []struct{ name, secondX, want string }{{"one fits", "1000", "first"}, {"both fit", "0", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			ref := sketchFixture(t, `{"nodes":[{"id":"first","type":"file","file":"a.png","x":0,"y":0,"width":200,"height":150},{"id":"second","type":"file","file":"b.png","x":`+tc.secondX+`,"y":0,"width":200,"height":150}]}`)
			req := sketchReq()
			req.Over = []string{"second", "first"}
			result, err := SaveSketch(ref, req)
			if err != nil {
				t.Fatal(err)
			}
			svg, err := os.ReadFile(filepath.Join(ref.Workspace, filepath.FromSlash(result.File)))
			if err != nil {
				t.Fatal(err)
			}
			var root struct {
				Picture string `xml:"data-coddy-picture,attr"`
			}
			if err := xml.Unmarshal(svg, &root); err != nil {
				t.Fatal(err)
			}
			if root.Picture != tc.want {
				t.Fatalf("picture = %q, want %q", root.Picture, tc.want)
			}
		})
	}
}
