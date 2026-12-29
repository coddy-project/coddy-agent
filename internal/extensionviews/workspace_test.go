package extensionviews

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspacePaths(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"visible", ".hidden", "visible/nested"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"visible/file", "visible/nested/note", ".hidden/secret"} {
		if err := os.WriteFile(filepath.Join(root, p), []byte("hello"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := previewFile(root, "visible/nested", "note"); got != "hello" {
		t.Fatalf("nested preview: %q", got)
	}
	if err := os.Symlink("visible", filepath.Join(root, "link")); err != nil {
		t.Logf("symlink unavailable: %v", err)
	}
	if got := previewFile(root, "visible", "file"); got != "hello" {
		t.Fatalf("preview: %q", got)
	}
	if _, err := directory(root, "visible/nested"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{".hidden", "link", "visible/../visible", "visible/./nested", "../outside"} {
		if _, err := directory(root, d); err == nil {
			t.Errorf("directory accepted %q", d)
		}
		if got := previewFile(root, d, "file"); got != "Preview unavailable" {
			t.Errorf("preview accepted %q: %q", d, got)
		}
	}
	for _, row := range []string{".hidden", ".", "..", "visible/file", "file/", ""} {
		if got := previewFile(root, "", row); got != "Preview unavailable" {
			t.Errorf("preview accepted row %q: %q", row, got)
		}
	}
}
