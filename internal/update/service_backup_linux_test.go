//go:build linux && !android

package update

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func TestRestoreBackupAfterReplacingRunningExecutable(t *testing.T) {
	const child = "CODDY_TEST_ROLLBACK_CHILD"
	if os.Getenv(child) == "1" {
		assertRunningExecutableRollback(t)
		return
	}
	original, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.Open(original)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	dest := filepath.Join(t.TempDir(), "coddy")
	output, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(output, input)
	closeErr := output.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatalf("copy temporary executable: %v, %v", copyErr, closeErr)
	}
	cmd := exec.CommandContext(t.Context(), dest, "-test.run=^TestRestoreBackupAfterReplacingRunningExecutable$")
	cmd.Env = append(os.Environ(), child+"=1")
	platform.AdaptCommand(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("rollback subprocess: %v\n%s", err, out)
	}
}

func assertRunningExecutableRollback(t *testing.T) {
	t.Helper()
	dest, err := resolveExecutablePath()
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := tarGzArchive("coddy", []byte("temporary replacement"))
	if err != nil {
		t.Fatal(err)
	}
	if err := installArchiveWithBackup(dest, original, "coddy_linux_amd64.tar.gz", archive); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dest); err != nil || !os.SameFile(info, original) {
		t.Fatalf("original running executable was not restored: %v", err)
	}
	if err := RemoveBackup(); err != nil {
		t.Fatal(err)
	}
}
