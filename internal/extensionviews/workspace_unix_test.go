//go:build unix

package extensionviews

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWorkspaceReplacedFIFO(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	if err := os.WriteFile(p, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	st, err := root.Lstat("file")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(p, 0600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		f, e := workspaceOpenRegular(root, "file", st)
		if f != nil {
			_ = f.Close()
		}
		result <- e
	}()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("accepted replacement FIFO")
		}
	case <-time.After(time.Second):
		t.Fatal("opening FIFO blocked")
	}
}
