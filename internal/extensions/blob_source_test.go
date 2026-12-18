package extensions

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBlobRefusesReplacedAttachment(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "report"), filepath.Join(dir, "other")
	for _, name := range []string{path, other} {
		if err := os.WriteFile(name, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store := BlobStoreForHome(dir)
	b, err := store.Attach("sample", path, "report", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Skip(err)
	}
	if f, err := b.Reader(); err == nil {
		_ = f.Close()
		t.Error("read replacement link")
	}
	if _, err := store.Publish(b.Owner, b.Handle, time.Minute); err == nil {
		t.Error("published replacement link")
	}
}

func TestBlobRefusesOversizePublication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	store := BlobStoreForHome(dir)
	b, err := store.Attach("sample", path, "report", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxBlobBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(b.Owner, b.Handle, time.Minute); refusal(err) != "too_large" {
		t.Fatalf("publication error: %v", err)
	}
}
