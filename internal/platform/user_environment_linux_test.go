//go:build linux && !android

package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestUserEnvironmentWithControllingTTY(t *testing.T) {
	requireBash(t)
	const helper = "CODDY_TEST_USER_ENVIRONMENT_TTY"
	if os.Getenv(helper) == "1" {
		tty, err := os.Open("/dev/tty")
		if err != nil {
			t.Fatalf("test helper has no controlling terminal: %v", err)
		}
		if err := tty.Close(); err != nil {
			t.Fatal(err)
		}
		env := UserEnvironment(context.Background(), os.Getenv("HOME"))
		if got := environmentValue(env, "CODDY_USER_ENV_PROBE"); got != "bashrc" {
			t.Fatalf("CODDY_USER_ENV_PROBE = %q, want bashrc", got)
		}
		return
	}

	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("export CODDY_USER_ENV_PROBE=bashrc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("CODDY_USER_ENV_PROBE", "process")
	t.Setenv(helper, "1")

	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := master.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(filepath.Join("/dev/pts", strconv.Itoa(number)), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := slave.Close(); err != nil {
			t.Error(err)
		}
	}()

	// Give only the helper a controlling PTY, independent of the test runner.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestUserEnvironmentWithControllingTTY$")
	cmd.Stdin = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	AdaptCommand(cmd)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("test helper: %v\n%s", err, output)
	}
}
