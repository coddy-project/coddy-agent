package docsgen

import (
	"os/exec"
	"testing"
)

func mergeDocs(t *testing.T, base, left, right string) string {
	t.Helper()
	root := t.TempDir()
	gitInit(t, root)
	write(t, root, "base", base)
	write(t, root, "left", left)
	write(t, root, "right", right)
	out, err := exec.Command("git", "-C", root, "merge-file", "-p", "left", "base", "right").Output()
	if err != nil {
		t.Fatalf("independent changes conflict: %v\n%s", err, out)
	}
	return string(out)
}

func TestIndependentScreenshotsMerge(t *testing.T) {
	index := func(a, b int64) string {
		return RenderAssetIndex([]Asset{{Path: "chat/a.png", Size: a}, {Path: "settings/b.png", Size: b}})
	}
	if got := mergeDocs(t, index(1, 2), index(10, 2), index(1, 20)); got != index(10, 20) {
		t.Fatalf("merged inventory differs from regenerated inventory:\n%s", got)
	}
}
