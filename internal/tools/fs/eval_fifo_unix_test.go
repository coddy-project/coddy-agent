//go:build unix

package fs

import (
	"context"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"golang.org/x/sys/unix"
)

func TestNativeGrepFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := nativeGrepSearch(context.Background(), path, "", "", regexp.MustCompile("x"), 1, nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("grep blocked on FIFO")
	}
}

func TestEvalReadFIFO(t *testing.T) {
	dir := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(dir, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := executeRead(context.Background(), `{"path":"fifo"}`, &tooling.Env{CWD: dir, EvalScript: true})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO read succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("read blocked on FIFO")
	}
}
