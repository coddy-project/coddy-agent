package canvas

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrganizeRollbackSourceWriteFailure(t *testing.T) {
	body := strings.Replace(organizeFixture, `"edges":`, `"padding":"`+strings.Repeat("x", maxDocumentBytes-len(organizeFixture)-30)+`","edges":`, 1)
	ref := sketchFixture(t, body)
	board, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Encapsulate(ref, EditOp{"ids": []string{"a"}, "stamp": FileStamp(board)})
	if err == nil {
		t.Fatal("source write unexpectedly succeeded")
	}
	raw, err := os.ReadFile(filepath.Join(ref.Workspace, ref.File))
	if err != nil || string(raw) != body {
		t.Fatal("source changed")
	}
	entries, err := os.ReadDir(ref.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("failed write left files: %v", entries)
	}
}

func TestOrganizeRollbackKeepsFrameTrust(t *testing.T) {
	const base = `{"nodes":[{"id":"frame","type":"file","file":"page.html","x":0,"y":0,"width":400,"height":300}],"edges":[],"padding":"%s"}`
	body := fmt.Sprintf(base, strings.Repeat("x", maxDocumentBytes-len(base)-10))
	ref := sketchFixture(t, body)
	if err := os.WriteFile(filepath.Join(ref.Workspace, "page.html"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	ref.Trust = NewTrust(t.TempDir(), "ask")
	if err := ref.Trust.Store.Show(ref.Workspace, ref.File, []string{"page.html"}, "page.html"); err != nil {
		t.Fatal(err)
	}
	b, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Frames) != 1 || b.Frames[0].Held {
		t.Fatal("frame was not trusted")
	}
	_, err = Encapsulate(ref, EditOp{"ids": []string{"frame"}, "stamp": FileStamp(b)})
	if err == nil {
		t.Fatal("expected source write failure")
	}
	b, err = Load(ref)
	if err != nil || len(b.Frames) != 1 || b.Frames[0].Held {
		t.Fatalf("trust lost after failure: %+v %v", b.Frames, err)
	}
}

func TestOrganizeRollbackSubstitution(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile("dest.canvas", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	original, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if err = root.Rename("dest.canvas", "original.canvas"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "dest.canvas"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = organizeRollback(root, "dest.canvas", original); err == nil {
		t.Fatal("replacement not detected")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if entry.IsDir() {
			data, e := os.ReadFile(filepath.Join(dir, entry.Name(), "item"))
			if e == nil && string(data) == "replacement" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("replacement was not retained")
	}
}

func TestOrganizeEncapsulateLegacyStyle(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"a","type":"text","styleAttributes":{"shape":"diamond"},"x":0,"y":0,"width":100,"height":100}],"edges":[]}`)
	board, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Encapsulate(ref, EditOp{"ids": []string{"a"}, "stamp": FileStamp(board)})
	if err != nil {
		t.Fatal(err)
	}
	child := readDoc(t, filepath.Join(ref.Workspace, filepath.FromSlash(result.File)))
	if editChild(child.top, "metadata").str("version") != "1.0-1.0" {
		t.Fatal("advanced style lacks metadata version")
	}
}

func TestOrganizeEncapsulateMetadata(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"a","type":"text","text":"a","styleAttributes":{"shape":"diamond"},"x":0,"y":0,"width":100,"height":100}],"edges":[],"metadata":{"version":"1.0-1.0","frontmatter":{"v":1}}}`)
	board, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Encapsulate(ref, EditOp{"ids": []string{"a"}, "stamp": FileStamp(board)})
	if err != nil {
		t.Fatal(err)
	}
	child := readDoc(t, filepath.Join(ref.Workspace, filepath.FromSlash(result.File)))
	meta := editChild(child.top, "metadata")
	if meta.str("version") != "1.0-1.0" {
		t.Fatalf("missing metadata: %+v", meta)
	}
}

func TestOrganizeSwapGroupMembers(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"g","type":"group","x":0,"y":0,"width":200,"height":200},{"id":"a","type":"text","x":20,"y":20,"width":80,"height":80},{"id":"b","type":"text","x":400,"y":0,"width":100,"height":100}],"edges":[]}`)
	board, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Organize(ref, EditOp{"action": "swap", "ids": []string{"g", "b"}, "stamp": FileStamp(board)})
	if err != nil {
		t.Fatal(err)
	}
	d := readDoc(t, filepath.Join(ref.Workspace, ref.File))
	if d.nodes[d.findNode("a")].num("x") != 420 {
		t.Fatal("group member did not move")
	}
}

func TestOrganizeFlipAndStale(t *testing.T) {
	ref, file, stamp := organizeBoard(t)
	result, err := Organize(ref, EditOp{"action": "horizontal", "ids": []string{"a", "b"}, "stamp": stamp})
	if err != nil {
		t.Fatal(err)
	}
	d := readDoc(t, file)
	if d.nodes[0].num("x") != 200 || d.edges[0].str("fromSide") != "left" || d.edges[0].str("toSide") != "right" {
		t.Fatal("flip did not mirror nodes and edge sides")
	}
	if _, err = Organize(ref, EditOp{"action": "horizontal", "ids": []string{"a", "b"}, "stamp": stamp}); !errors.Is(err, ErrEditConflict) {
		t.Fatalf("stale stamp: %v", err)
	}
	if _, err = Restore(ref, result.Undo); err != nil {
		t.Fatal(err)
	}
}
func TestOrganizeEncapsulateExclusive(t *testing.T) {
	ref, _, stamp := organizeBoard(t)
	// The fixture's source name determines the generated name.
	first := filepath.Join(ref.Workspace, ref.File[:len(ref.File)-len(filepath.Ext(ref.File))]+"-1.canvas")
	if err := os.WriteFile(first, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := Encapsulate(ref, EditOp{"ids": []string{"a"}, "stamp": stamp})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(first)
	if err != nil || string(data) != "untouched" {
		t.Fatalf("existing file changed: %q %v", data, err)
	}
	if filepath.Base(result.File) == filepath.Base(first) {
		t.Fatal("reused existing file")
	}
}
