package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReadTransferFiles(t *testing.T) {
	root := t.TempDir()
	name := "notes.txt"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	parts, err := ReadTransferFiles(root, []string{name})
	if err != nil || len(parts) != 1 || parts[0].Name != name || !strings.HasSuffix(parts[0].DataURL, ";base64,YWJj") {
		t.Fatalf("parts %v, error %v", parts, err)
	}
	for _, bad := range []string{path, "../notes.txt", ".", "/tmp/foo", "a\\b", "asset:notes.txt"} {
		if got, e := ReadTransferFiles(root, []string{name, bad}); e == nil || len(got) != 0 {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := os.Symlink(path, filepath.Join(root, "alias")); err == nil {
		if _, e := ReadTransferFiles(root, []string{"alias"}); e == nil {
			t.Error("accepted symlink")
		}
	}
	if _, err := ReadTransferFiles(root, []string{name, name, name, name, name}); err == nil {
		t.Error("accepted five files")
	}
	if err := os.Truncate(path, 5<<20); err != nil {
		t.Fatal(err)
	}
	if _, e := ReadTransferFiles(root, []string{name, name}); e == nil {
		t.Error("accepted oversized batch")
	}
}

func TestReadTransferFilesRejectsAmbiguousSegments(t *testing.T) {
	root := t.TempDir()
	for _, alias := range []string{"notes.txt.", "notes.txt ", "reports./notes.txt", "reports /notes.txt"} {
		t.Run(alias, func(t *testing.T) {
			fixture := alias
			if runtime.GOOS == "windows" {
				parts := strings.Split(fixture, "/")
				for i, part := range parts {
					parts[i] = strings.TrimRight(part, ". ")
				}
				fixture = strings.Join(parts, "/")
			}
			path := filepath.Join(root, filepath.FromSlash(fixture))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("ambiguous"), 0600); err != nil {
				t.Fatal(err)
			}
			if parts, err := ReadTransferFiles(root, []string{alias}); err == nil || len(parts) != 0 {
				t.Fatalf("accepted ambiguous path %q", alias)
			}
		})
	}
}
