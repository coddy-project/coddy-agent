package canvas

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// benchBoard is a workspace with one page on one board, and the home the
// receipts live under.
func benchBoard(tb testing.TB) (Ref, string) {
	ws, home, bundle := tb.TempDir(), tb.TempDir(), tb.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "page.html"), []byte("<html></html>"), 0o600); err != nil {
		tb.Fatal(err)
	}
	doc := `{"nodes":[{"id":"n1","type":"file","file":"page.html","x":0,"y":0,"width":800,"height":600}],"edges":[]}`
	if err := os.WriteFile(filepath.Join(ws, "board.canvas"), []byte(doc), 0o600); err != nil {
		tb.Fatal(err)
	}
	return Ref{Bundle: bundle, Workspace: ws, File: "board.canvas"}, home
}

// FrameOf decides whether a page runs on every file request of a frame, and a
// page loads as many of those as it has assets. Under allow the decision costs
// nothing; under ask it reads the receipts, which is what the parallel pair
// below holds to a shared read rather than a shared lock.
func BenchmarkFrameOfAllow(b *testing.B) {
	ref, home := benchBoard(b)
	ref.Trust = NewTrust(home, "allow")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := FrameOf(ref, "n1"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFrameOfAsk(b *testing.B) {
	ref, home := benchBoard(b)
	ref.Trust = NewTrust(home, "ask")
	if err := ref.Trust.Store.Approve(ref.Workspace, "board.canvas", []string{"page.html"}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := FrameOf(ref, "n1"); err != nil {
			b.Fatal(err)
		}
	}
}

// The assets of a page arrive together, and every session's frames share one
// receipts file: the read must not serialise them.
func BenchmarkFrameOfAskParallel(b *testing.B) {
	ref, home := benchBoard(b)
	ref.Trust = NewTrust(home, "ask")
	if err := ref.Trust.Store.Approve(ref.Workspace, "board.canvas", []string{"page.html"}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := FrameOf(ref, "n1"); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkBoardEdit(b *testing.B) {
	ref, _ := benchBoard(b)
	doc := &Document{}
	for range 100 {
		var n object
		n.set("id", newNodeID())
		n.set("type", NodeText)
		n.set("text", "A card")
		n.set("x", 0)
		n.set("y", 0)
		n.set("width", 260)
		n.set("height", 140)
		doc.nodes = append(doc.nodes, n)
	}
	if err := os.WriteFile(filepath.Join(ref.Workspace, ref.File), doc.Marshal(), 0600); err != nil {
		b.Fatal(err)
	}
	b.Run("Load", func(b *testing.B) {
		for b.Loop() {
			board, err := Load(ref)
			if err != nil || len(board.Items) != 100 {
				b.Fatalf("load: %v", err)
			}
			_ = FileStamp(board)
		}
	})
	b.Run("Move", func(b *testing.B) {
		x := 0
		changes := []NodeChange{{ID: doc.nodes[0].str("id"), X: &x}}
		for b.Loop() {
			x = 1 - x
			if _, err := UpdateNodes(ref, changes); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("MoveWithUndo", func(b *testing.B) {
		changes := []EditOp{{"op": "patch_node", "id": doc.nodes[0].str("id")}}
		x := 0
		for b.Loop() {
			x = 1 - x
			changes[0]["x"] = x
			if _, err := Edit(ref, changes, false); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkLinkResolve(b *testing.B) {
	files := make([]string, 5000)
	for i := range files {
		files[i] = fmt.Sprintf("notes/file%d.md", i)
	}
	idx := indexNotes(files)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		idx.resolve("notes/source.md", "file4999", true)
	}
}
