package fs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionEditorPreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x")
	if err := os.WriteFile(path, []byte("a\r\nb\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ tool, args, want string }{
		{"edit", `{"path":"x","oldString":"a\n","newString":"z\n"}`, "z\r\nb\r\n"},
		{"write", `{"path":"x","content":"new"}`, "new"},
		{"apply_patch", `{"path":"x","patch":"@@ -1,2 +1,2 @@\n-a\n+z\n b\n"}`, "z\r\nb\r\n"},
	} {
		p, err := PreviewEdit(dir, tt.tool, tt.args)
		if err != nil || len(p.Version) != 64 || p.After != tt.want || p.Before != "a\r\nb\r\n" {
			t.Fatalf("%s: %+q %v", tt.tool, p, err)
		}
	}
	for _, args := range []string{`{"path":"../escape"}`, `{"path":"x","content":"\u0000"}`} {
		if _, err := PreviewEdit(dir, "write", args); err == nil {
			t.Fatal(args)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", editorLimit+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewEdit(dir, "write", `{"path":"x"}`); err == nil {
		t.Fatal("oversized input")
	}
}
