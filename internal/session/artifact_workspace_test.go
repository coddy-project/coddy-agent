package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCaptureArtifactWorkspaceBoundary(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(root, "project")
	sessionDir := filepath.Join(root, "session")
	if err := os.MkdirAll(filepath.Join(workspace, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, workspace} {
		if err := os.WriteFile(filepath.Join(dir, "sky.png"), []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{
		filepath.Join("..", "sky.png"), filepath.Join(root, "sky.png"),
		filepath.FromSlash("folder/../sky.png"), workspace + filepath.FromSlash("/folder/../sky.png"),
	} {
		if _, err := CaptureArtifact(sessionDir, workspace, path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	t.Run("directory link", func(t *testing.T) {
		artifactTestSymlink(t, workspace, filepath.Join(workspace, "link"))
		if _, err := CaptureArtifact(sessionDir, workspace, filepath.Join("link", "sky.png")); err == nil {
			t.Fatal("accepted directory symlink")
		}
	})
}
