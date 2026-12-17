//go:build unix

package gitws

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A .git that is not a regular file - a FIFO here - is refused at once rather
// than read: a read of it would block the caller, and every trust decision of
// the process waits behind that caller.
func TestMainCheckoutFolderDoesNotBlockOnAFifoDotGit(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, ".git"), 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan bool, 1)
	go func() {
		_, ok := MainCheckoutFolder(dir)
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("a FIFO .git answered a main checkout")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("MainCheckoutFolder blocked on a FIFO .git")
	}
}

func TestCheckoutHeadDoesNotBlockOnFifoMetadata(t *testing.T) {
	main, linked, common, admin := checkoutFixture(t)
	for _, tc := range []struct{ cwd, path string }{
		{main, filepath.Join(common, "HEAD")},
		{linked, filepath.Join(admin, "HEAD")},
		{linked, filepath.Join(admin, "commondir")},
		{linked, filepath.Join(admin, "gitdir")},
		{linked, filepath.Join(linked, ".git")},
	} {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			if err := os.Rename(tc.path, tc.path+".bak"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Rename(tc.path+".bak", tc.path); err != nil {
					t.Error(err)
				}
			})
			if err := syscall.Mkfifo(tc.path, 0o600); err != nil {
				t.Skipf("mkfifo: %v", err)
			}
			done := make(chan string, 1)
			go func() {
				_, branch := CheckoutHead(tc.cwd)
				done <- branch
			}()
			select {
			case branch := <-done:
				if branch != "" {
					t.Fatalf("FIFO supplied branch %q", branch)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("CheckoutHead blocked on FIFO")
			}
		})
	}
}
