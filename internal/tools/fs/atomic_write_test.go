package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// The failures of write, edit and apply_patch are the scenarios of
// features/atomic_file_writes.feature; these tests cover what the feature does
// not: the copy of a move across disks and the note on a file with two names.
// They arm the process-wide write fault of internal/platform, so none of them is
// parallel: Go runs the serial tests of a package before it releases the
// parallel ones.

const keptContent = "line one\nline two\nline three\n"

func failingWriteFixture(t *testing.T) (dir, path string, env *tooling.Env) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "file.txt")
	if err := os.WriteFile(path, []byte(keptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, path, &tooling.Env{CWD: dir}
}

func assertKept(t *testing.T, dir, path string, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("want an error from the failed write")
	}
	if !errors.Is(err, platform.ErrInjectedWriteFault) {
		t.Fatalf("err = %v, want the write fault", err)
	}
	if !strings.Contains(err.Error(), "the file was left as it was") {
		t.Fatalf("err = %q, want it to say the file was left as it was", err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != keptContent {
		t.Fatalf("file = %q, want the old content", got)
	}
	if leftover, err := temporaryFileIn(dir); err != nil || leftover != "" {
		t.Fatalf("temporary file left behind: %q (%v)", leftover, err)
	}
}

// A cross-device move copies the file over its destination; a failed copy keeps
// the destination as it was and keeps the source.
func TestMoveCopyLeavesTheDestinationWhenTheWriteFails(t *testing.T) {
	dir, dst, _ := failingWriteFixture(t)
	src := filepath.Join(dir, "source.txt")
	if err := os.WriteFile(src, []byte("source content that is long"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer platform.InjectWriteFault(5)()

	_, err := copyThenRemove(src, dst, func(...string) {}, os.Remove)
	assertKept(t, dir, dst, err)
	if _, statErr := os.Stat(src); statErr != nil {
		t.Fatalf("source lost after a failed copy: %v", statErr)
	}
}

// The copy of a move across disks reports a destination that had two names, as
// the write tool does, and keeps the source until the copy is in place.
func TestMoveCopyReportsADestinationWithTwoNames(t *testing.T) {
	dir, dst, _ := failingWriteFixture(t)
	if err := os.Link(dst, filepath.Join(dir, "other.txt")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	src := filepath.Join(dir, "source.txt")
	if err := os.WriteFile(src, []byte("moved"), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := copyThenRemove(src, dst, func(...string) {}, os.Remove)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withNote("moved", report), "2 names") {
		t.Fatalf("result = %q, want the two-names note", withNote("moved", report))
	}
	if _, statErr := os.Stat(src); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("source still there after a finished move: %v", statErr)
	}
}

// A move whose destination is the source under another name leaves it alone:
// the copy would replace the file by itself, and the remove would then take
// the only copy.
func TestMoveCopyRefusesADestinationThatIsTheSource(t *testing.T) {
	dir, src, _ := failingWriteFixture(t)
	dst := filepath.Join(dir, "link.txt")
	if err := os.Symlink(src, dst); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if _, err := copyThenRemove(src, dst, func(...string) {}, os.Remove); err == nil || !strings.Contains(err.Error(), "same file") {
		t.Fatalf("err = %v, want a refusal naming the same file", err)
	}
	got, err := os.ReadFile(src)
	if err != nil || string(got) != keptContent {
		t.Fatalf("source = %q (%v), want it untouched", got, err)
	}
}

func TestWriteToolReportsAFileWithTwoNames(t *testing.T) {
	dir, path, env := failingWriteFixture(t)
	other := filepath.Join(dir, "other.txt")
	if err := os.Link(path, other); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}

	args, err := jsonArgs(writeArgs{Path: path, Content: "new"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := executeWrite(context.Background(), args, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "2 names") {
		t.Fatalf("result = %q, want the two-names note", out)
	}
}

func TestMoveCopyRecordsDestinationWhenSourceRemoveFails(t *testing.T) {
	dir, dst, _ := failingWriteFixture(t)
	src := filepath.Join(dir, "source.txt")
	if err := os.WriteFile(src, []byte("new destination"), 0o600); err != nil {
		t.Fatal(err)
	}
	var paths []string
	injected := errors.New("fixture unlink failure")
	_, err := copyThenRemove(src, dst, func(p ...string) { paths = append(paths, p...) }, func(path string) error {
		if path != src {
			t.Errorf("unexpected unlink: %q", path)
		}
		return injected
	})
	if !errors.Is(err, injected) {
		t.Fatalf("lost unlink error: %v", err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "new destination" {
		t.Fatalf("destination not committed: %q (%v)", data, err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("source lost: %v", err)
	}
	if !slices.Contains(paths, dst) || slices.Contains(paths, src) {
		t.Fatalf("wrong mutation evidence: %v", paths)
	}
}

func TestFilesystemMutationEvidenceForSymlinkTargetsAndEntries(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, "alias")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(canonical, "target.txt")
	if err := os.WriteFile(actual, []byte("before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actual, filepath.Join(real, "leaf")); err != nil {
		t.Fatal(err)
	}
	var paths []string
	env := &tooling.Env{CWD: dir, RecordFileMutation: func(p ...string) { paths = append(paths, p...) }}
	for _, tc := range []struct {
		run  func(context.Context, string, *tooling.Env) (string, error)
		args string
	}{
		{executeWrite, `{"path":"alias/leaf","content":"after write\n"}`},
		{executeEdit, `{"path":"alias/leaf","oldString":"after write","newString":"after edit"}`},
		{executeApplyPatch, `{"path":"alias/leaf","patch":"@@ -1 +1 @@\n-after edit\n+after patch\n"}`},
	} {
		paths = nil
		if _, err := tc.run(t.Context(), tc.args, env); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(paths, actual) || !slices.Contains(paths, filepath.Join(dir, "alias", "leaf")) {
			t.Fatalf("missing lexical or canonical write path: %v", paths)
		}
	}
	paths = nil
	if _, err := executeMove(t.Context(), `{"src":"alias/leaf","dst":"alias/moved"}`, env); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(paths, actual) || !slices.Contains(paths, filepath.Join(canonical, "leaf")) || !slices.Contains(paths, filepath.Join(canonical, "moved")) {
		t.Fatalf("rename observed wrong paths: %v", paths)
	}
	paths = nil
	if _, err := executeRemove(t.Context(), `{"path":"alias/moved"}`, env); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(paths, actual) || !slices.Contains(paths, filepath.Join(canonical, "moved")) {
		t.Fatalf("unlink observed wrong paths: %v", paths)
	}
	if data, err := os.ReadFile(actual); err != nil || string(data) != "after patch\n" {
		t.Fatalf("rename/unlink changed the target: %q, %v", data, err)
	}
}
