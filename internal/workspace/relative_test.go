package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRelativePaths(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	paths, err := RelativePaths(root, []string{filepath.Join(root, "sub"), "sub"})
	if err != nil || len(paths) != 2 || paths[0] != "sub" || paths[1] != "sub" {
		t.Fatal(paths, err)
	}
	for _, p := range []string{"..", "", filepath.Dir(root), "missing"} {
		if _, err := RelativePaths(root, []string{p}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if os.Symlink(t.TempDir(), filepath.Join(root, "link")) == nil {
		if _, err := RelativePaths(root, []string{"link"}); err == nil {
			t.Fatal("escaped through link")
		}
	}
}
