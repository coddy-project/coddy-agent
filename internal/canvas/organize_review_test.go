package canvas

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrganizeReviewReservedDestination(t *testing.T) {
	for _, kind := range []string{"trust", "roots", "gens", "unreadable"} {
		t.Run(kind, func(t *testing.T) {
			ref, _, stamp := organizeBoard(t)
			ref.Trust = NewTrust(t.TempDir(), "ask")
			switch kind {
			case "trust":
				if err := ref.Trust.Store.Approve(ref.Workspace, "board-1.canvas", []string{"page.html"}); err != nil {
					t.Fatal(err)
				}
			case "roots", "gens":
				st := State{Workspace: ref.Workspace, Roots: map[string]string{}, Gens: map[string]int{}}
				if kind == "roots" {
					st.Roots[NodeKey("board-1.canvas", "a")] = "."
				} else {
					st.Gens[NodeKey("board-1.canvas", "a")] = 1
				}
				if err := writeState(ref.Bundle, st); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if err := os.WriteFile(ref.Trust.Store.Path(), []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := Encapsulate(ref, EditOp{"ids": []string{"a"}, "stamp": stamp})
			if kind == "unreadable" {
				if err == nil {
					t.Fatal("accepted unreadable trust")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if result.File != "board-2.canvas" {
				t.Fatalf("reserved file used: %s", result.File)
			}
		})
	}
}

func TestOrganizeReviewSharedPageTrust(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"a","type":"file","file":"page.html","x":0,"y":0,"width":400,"height":300},{"id":"b","type":"file","file":"page.html","x":500,"y":0,"width":400,"height":300},{"id":"c","type":"file","file":"other.html","x":1000,"y":0,"width":400,"height":300}],"edges":[]}`)
	for _, name := range []string{"page.html", "other.html"} {
		if err := os.WriteFile(filepath.Join(ref.Workspace, name), []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ref.Trust = NewTrust(t.TempDir(), "ask")
	if err := ref.Trust.Store.Approve(ref.Workspace, ref.File, []string{"page.html", "other.html"}); err != nil {
		t.Fatal(err)
	}
	b, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Encapsulate(ref, EditOp{"ids": []string{"a", "c"}, "stamp": FileStamp(b)})
	if err != nil {
		t.Fatal(err)
	}
	if result.Warning != "" {
		t.Fatal(result.Warning)
	}
	source, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(source.Frames) != 1 || source.Frames[0].Held {
		t.Fatal("shared source page lost trust")
	}
	_, approved := ref.Trust.Store.pages(ref.Workspace, ref.File)
	if !approved["page.html"] || approved["other.html"] {
		t.Fatalf("bad source receipt: %v", approved)
	}
	child := ref
	child.File = result.File
	loaded, err := Load(child)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Frames) != 2 || !loaded.Frames[0].Held || !loaded.Frames[1].Held {
		t.Fatalf("child inherited trust: %+v", loaded.Frames)
	}
}

func TestOrganizeReviewPresentation(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"a","type":"text","x":0,"y":0,"width":100,"height":100}],"edges":[],"metadata":{"version":"1.0-1.0","startNode":"a","frontmatter":{"secret":"x"},"custom":"private"}}`)
	b, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Encapsulate(ref, EditOp{"ids": []string{"a"}, "stamp": FileStamp(b)})
	if err != nil {
		t.Fatal(err)
	}
	parent := readDoc(t, filepath.Join(ref.Workspace, ref.File))
	child := readDoc(t, filepath.Join(ref.Workspace, result.File))
	pm, cm := editChild(parent.top, "metadata"), editChild(child.top, "metadata")
	if pm.str("startNode") != result.ID || cm.str("startNode") != "a" {
		t.Fatalf("start parent=%s child=%s", pm.str("startNode"), cm.str("startNode"))
	}
	if _, ok := cm.get("custom"); ok {
		t.Fatal("custom metadata leaked")
	}
	if strings.Contains(string(child.Marshal()), "secret") {
		t.Fatal("frontmatter leaked")
	}
}

func TestOrganizeReviewGroupSwapSize(t *testing.T) {
	ref := sketchFixture(t, `{"nodes":[{"id":"g","type":"group","x":0,"y":0,"width":200,"height":200},{"id":"a","type":"text","x":100,"y":100,"width":100,"height":100},{"id":"b","type":"text","x":400,"y":0,"width":80,"height":80}],"edges":[]}`)
	b, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Organize(ref, EditOp{"action": "swap", "ids": []string{"g", "b"}, "stamp": FileStamp(b)})
	if err != nil {
		t.Fatal(err)
	}
	d := readDoc(t, filepath.Join(ref.Workspace, ref.File))
	g := d.nodes[d.findNode("g")]
	a := d.nodes[d.findNode("a")]
	if g.num("width") != 200 || a.num("x") != 500 {
		t.Fatalf("group dimensions/member incorrect: %+v %+v", g, a)
	}
}

func TestOrganizeReviewGroupBounds(t *testing.T) {
	for _, geom := range []string{`"x":-99990,"y":0,"width":100,"height":100`, `"x":0,"y":-99990,"width":100,"height":100`, `"x":0,"y":0,"width":20000,"height":100`} {
		t.Run(geom, func(t *testing.T) {
			ref := sketchFixture(t, `{"nodes":[{"id":"a","type":"text",`+geom+`}],"edges":[]}`)
			b, err := Load(ref)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Organize(ref, EditOp{"action": "group", "ids": []string{"a"}, "stamp": FileStamp(b)})
			if err == nil {
				t.Fatal("accepted impossible bounds")
			}
		})
	}
}
