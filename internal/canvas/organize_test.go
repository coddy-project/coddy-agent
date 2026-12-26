package canvas

import (
	"os"
	"path/filepath"
	"testing"
)

const organizeFixture = `{"nodes":[{"id":"a","type":"text","text":"a","x":0,"y":0,"width":100,"height":100},{"id":"b","type":"text","text":"b","x":200,"y":0,"width":100,"height":100}],"edges":[{"id":"e","fromNode":"a","fromSide":"right","toNode":"b","toSide":"left"}]}`

func organizeBoard(t *testing.T) (Ref, string, string) {
	t.Helper()
	ref := sketchFixture(t, organizeFixture)
	b, err := Load(ref)
	if err != nil {
		t.Fatal(err)
	}
	return ref, filepath.Join(ref.Workspace, ref.File), FileStamp(b)
}

func TestOrganizeReverseAndUndo(t *testing.T) {
	ref, file, stamp := organizeBoard(t)
	result, err := Organize(ref, EditOp{"action": "reverse", "ids": []string{"e"}, "stamp": stamp})
	if err != nil {
		t.Fatal(err)
	}
	edge := readDoc(t, file).edges[0]
	if edge.str("fromNode") != "b" || edge.str("toSide") != "right" || result.Undo == "" {
		t.Fatalf("bad reversal: %+v %+v", edge, result)
	}
	if _, err = Restore(ref, result.Undo); err != nil {
		t.Fatal(err)
	}
}

func TestOrganizeGroup(t *testing.T) {
	ref, file, stamp := organizeBoard(t)
	result, err := Organize(ref, EditOp{"action": "group", "ids": []string{"a", "b"}, "stamp": stamp})
	if err != nil {
		t.Fatal(err)
	}
	d := readDoc(t, file)
	if d.nodes[0].str("id") != result.ID || d.nodes[0].num("x") != -40 || d.nodes[0].num("width") != 380 {
		t.Fatalf("bad group: %+v", d.nodes)
	}
}

func TestOrganizeEncapsulate(t *testing.T) {
	ref, file, stamp := organizeBoard(t)
	result, err := Encapsulate(ref, EditOp{"ids": []string{"a"}, "stamp": stamp})
	if err != nil {
		t.Fatal(err)
	}
	if result.ID == "" || result.File == "" || result.Undo != "" {
		t.Fatalf("bad result: %+v", result)
	}
	d := readDoc(t, file)
	if d.findNode("a") >= 0 || d.findNode(result.ID) < 0 || d.edges[0].str("fromNode") != result.ID {
		t.Fatal("source not updated")
	}
	if _, err := os.Stat(filepath.Join(ref.Workspace, filepath.FromSlash(result.File))); err != nil {
		t.Fatal(err)
	}
}
