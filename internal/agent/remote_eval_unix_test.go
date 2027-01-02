//go:build http && swarm && unix

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSwarmRemoteEvalSpecialFiles(t *testing.T) {
	cwd := t.TempDir()
	root, err := os.OpenRoot(cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := unix.Mkfifo(filepath.Join(cwd, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, err := remoteEvalOpen(root, "pipe", false); err == nil {
		_ = f.Close()
		t.Fatal("opened FIFO")
	}
	outside := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(cwd, "alias")); err != nil {
		t.Fatal(err)
	}
	if f, err := remoteEvalOpen(root, "alias", false); err == nil {
		_ = f.Close()
		t.Fatal("opened hard link")
	}
}
