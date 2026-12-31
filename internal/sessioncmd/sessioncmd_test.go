package sessioncmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestParseImport(t *testing.T) {
	for _, flag := range []string{"-p", "--project"} {
		const zip, group = "team handoff.zip", "Мой проект"
		for _, args := range [][]string{{zip, flag, group}, {flag, group, zip}, {zip, flag + "=" + group}, {flag + "=" + group, zip}} {
			path, project, err := ParseImport(args)
			if err != nil || path != zip || project != group {
				t.Fatalf("%q: %q %q %v", args, path, project, err)
			}
		}
	}
	for _, args := range [][]string{{}, {"team.zip", "-p"}, {"team.zip", "--project="}, {"team.zip", "-p", "x", "--project=y"}, {"team.zip", "--cwd", "x"}, {"team.zip", "extra"}} {
		if _, _, err := ParseImport(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestArchiveFileSafety(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "team.zip")
	write := func(w io.Writer) error { _, err := io.WriteString(w, "payload"); return err }
	if err := WriteArchive(path, write); err != nil {
		t.Fatal(err)
	}
	if err := WriteArchive(path, write); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrite: %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err == nil {
		if err := WriteArchive(link, write); !errors.Is(err, os.ErrExist) {
			t.Fatalf("symlink overwrite: %v", err)
		}
		if f, err := OpenArchive(link); err == nil {
			_ = f.Close()
			t.Fatal("opened symlink")
		}
	}
	if f, err := OpenArchive(dir); err == nil {
		_ = f.Close()
		t.Fatal("opened directory")
	}
	fail := filepath.Join(dir, "failed.zip")
	if err := WriteArchive(fail, func(io.Writer) error { return errors.New("failed") }); err == nil {
		t.Fatal("expected failure")
	}
	if _, err := os.Lstat(fail); !os.IsNotExist(err) {
		t.Fatalf("partial output: %v", err)
	}
}

func TestWriteArchiveReportsCleanupFailure(t *testing.T) {
	dir := t.TempDir()
	failure := errors.New("writer failure")
	err := WriteArchive(filepath.Join(dir, "out.zip"), func(io.Writer) error {
		entries, err := filepath.Glob(filepath.Join(dir, ".coddy-archive-*"))
		if err != nil || len(entries) != 1 {
			t.Fatalf("temporary file: %v %v", entries, err)
		}
		if err := os.Remove(entries[0]); err != nil {
			t.Skipf("cannot remove an open file: %v", err)
		}
		return failure
	})
	if !errors.Is(err, failure) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected write and cleanup errors, got %v", err)
	}
}
