//go:build unix

package updates

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

func TestArchiveHandoffSelectsExecutableForSupervisor(t *testing.T) {
	for _, tc := range []struct{ name, script, version string }{
		{"healthy", `if [ -n "$CODDY_UPDATE_READY_VERSION" ]; then printf ready >&3; exit 0; fi; printf new`, "new"},
		{"failed", `exit 42`, "old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), "coddy")
			putArchiveHandoffFixture(t, exe, tc.script)
			restart := errors.New("supervisor restart")
			h := NewHandoff([]string{exe, "serve"}, os.Environ(), restart).WithHome(t.TempDir())
			status := update.Status{Latest: "999.0.0", Install: update.InstallInfo{Route: update.RouteArchive}}
			var stopped bool
			if err := h.Request(exe, status, func() { stopped = true }); err != nil || !stopped || !h.Pending() {
				t.Fatalf("restart not scheduled: %v", err)
			}
			if err := h.Restart(); !errors.Is(err, restart) {
				t.Fatalf("restart = %v", err)
			}
			g, err := h.guardStartup(context.Background(), exe, status.Latest, time.Second)
			if err != nil || (g != nil) != (tc.version == "new") {
				t.Fatalf("definitive guard = %v, %v", g, err)
			}
			if g != nil {
				g.Ready()
				if err := g.Finish(nil); err != nil {
					t.Fatal(err)
				}
			}

			cmd := exec.Command(exe, "serve")
			platform.AdaptCommand(cmd)
			out, err := cmd.Output()
			if err != nil || string(out) != tc.version {
				t.Fatalf("definitive start = %q, %v; want %q", out, err, tc.version)
			}
			if _, err := os.Stat(exe + ".update-backup"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rollback directory was not cleared: %v", err)
			}
		})
	}
}

func TestArchiveHandoffRefusesMissingBackupBeforeStopping(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "coddy")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := NewHandoff([]string{exe, "serve"}, os.Environ(), nil).WithHome(t.TempDir())
	status := update.Status{Latest: "999.0.0", Install: update.InstallInfo{Route: update.RouteArchive}}
	if err := h.Request(exe, status, func() { t.Fatal("stop called without rollback backup") }); err == nil || h.Pending() {
		t.Fatalf("restart was accepted without a rollback backup: %v", err)
	}
}

func putArchiveHandoffFixture(t *testing.T, exe, script string) {
	t.Helper()
	backup := exe + ".update-backup"
	if err := os.Mkdir(backup, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "coddy.old"), []byte("#!/bin/sh\nprintf old\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(exe, filepath.Join(backup, "installed")); err != nil {
		t.Fatal(err)
	}
}

func TestForegroundArchiveHandoffExecsReplacement(t *testing.T) {
	const helper = "TEST_CODDY_ARCHIVE_HANDOFF_PATH"
	if exe := os.Getenv(helper); exe != "" {
		h := NewHandoff([]string{exe, "serve", "original argument"}, os.Environ(), nil).WithHome(t.TempDir())
		status := update.Status{Latest: "999.0.0", Install: update.InstallInfo{Route: update.RouteArchive}}
		if err := h.Request(exe, status, func() {}); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("foreground exec returned: %v", h.Restart())
	}
	exe := filepath.Join(t.TempDir(), "coddy")
	putArchiveHandoffFixture(t, exe, `if [ -n "$CODDY_UPDATE_READY_VERSION" ]; then printf ready >&3; exit 0; fi; printf '%s' "$2"`)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestForegroundArchiveHandoffExecsReplacement$")
	cmd.Env = append(os.Environ(), helper+"="+exe)
	platform.AdaptCommand(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "original argument" {
		t.Fatalf("foreground replacement = %q, %v", out, err)
	}
}

func TestArchiveReplacementSubprocess(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		healthy      bool
	}{
		{"ready", `printf ready >&3; exit 0`, true},
		{"early exit", `exit 42`, false},
		{"timeout", `exec sleep 30`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			var removed, restored bool
			err := probeArchive(ctx, exec.Command("sh", "-c", tc.script), func() error { removed = true; return nil }, func() error { restored = true; return nil })
			if err != nil || removed != tc.healthy || restored == tc.healthy {
				t.Fatalf("removed=%v restored=%v err=%v", removed, restored, err)
			}
		})
	}
}

func TestArchiveReplacementReportsRestoreError(t *testing.T) {
	want := errors.New("restore refused")
	err := probeArchive(context.Background(), exec.Command("sh", "-c", "exit 1"), func() error { return nil }, func() error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("error = %v", err)
	}
}

func TestArchiveReplacementCannotStart(t *testing.T) {
	var restored bool
	err := probeArchive(context.Background(), exec.Command(t.TempDir()+"/missing"), func() error { return nil }, func() error { restored = true; return nil })
	if err != nil || !restored {
		t.Fatalf("restored=%t err=%v", restored, err)
	}
}

func TestReadyPipeIsClearedWithoutProbe(t *testing.T) {
	t.Setenv(readyEnvironment, "")
	if report, probing := TakeReadiness(); report != nil || probing {
		t.Fatal("unexpected probe")
	}
	if _, ok := os.LookupEnv(readyEnvironment); ok {
		t.Fatal("probe environment was inherited")
	}
}

func TestFailedHealthRestoresArchiveEvenWhenCleanupFails(t *testing.T) {
	healthErr := errors.New("unhealthy")
	cleanupErr := errors.New("cannot establish validation process exited")
	var restored bool
	err := resolveValidationFailure(healthErr, cleanupErr, func() error { restored = true; return nil })
	if !restored || !errors.Is(err, healthErr) || !errors.Is(err, cleanupErr) || !errors.Is(err, errProbeNotStopped) {
		t.Fatalf("restored=%t error=%v", restored, err)
	}
	h := NewHandoff(nil, nil, serve.ExitCodeError{Code: serve.ExitRestart, Err: errors.New("restart")})
	var exit serve.ExitCodeError
	if got := h.validationError(err); !errors.As(got, &exit) || exit.Code != 0 || !errors.Is(got, healthErr) || !errors.Is(got, cleanupErr) {
		t.Fatalf("unsafe supervisor result: %v", got)
	}

}

func TestHandoffRejectsRelativeExecutable(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("coddy", []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := NewHandoff([]string{"coddy", "serve"}, nil, nil)
	status := update.Status{Latest: "999.0.0", Install: update.InstallInfo{Route: update.RoutePackage}}
	if err := h.Request("coddy", status, func() { t.Fatal("stopped for a relative executable") }); err == nil || h.Pending() {
		t.Fatal("accepted relative executable")
	}
}
