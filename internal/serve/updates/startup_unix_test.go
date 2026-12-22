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
)

func TestDefinitiveStartupGuard(t *testing.T) {
	for _, mode := range []string{"ready", "error", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), "coddy")
			putArchiveHandoffFixture(t, exe, "printf new")
			h := NewHandoff([]string{exe, "serve"}, nil, serve.ExitCodeError{Code: serve.ExitRestart, Err: errors.New("restart")}).WithHome(t.TempDir())
			if g, err := h.guardStartup(context.Background(), exe, "", time.Second); g != nil || err != nil {
				t.Fatalf("manual install was guarded: %v %v", g, err)
			}
			if err := h.armStartup(exe); err != nil {
				t.Fatal(err)
			}
			other := NewHandoff([]string{exe, "serve"}, nil, nil).WithHome(t.TempDir())
			if g, err := other.guardStartup(context.Background(), exe, "", time.Second); g != nil || err != nil {
				t.Fatalf("unrelated launch claimed guard: %v %v", g, err)
			}
			limit := time.Minute
			if mode == "timeout" {
				limit = time.Millisecond
			}
			g, err := h.guardStartup(context.Background(), exe, "", limit)
			if err != nil || g == nil {
				t.Fatalf("guard: %v %v", g, err)
			}
			if mode != "timeout" {
				if second, err := h.guardStartup(context.Background(), exe, "", time.Second); second != nil || err != nil {
					t.Fatalf("startup marker could be claimed twice: %v %v", second, err)
				}
				if err := backupAt(exe).ValidateBackup(); err != nil {
					t.Fatalf("backup removed before readiness: %v", err)
				}
			}
			switch mode {
			case "ready":
				g.Ready()
			case "timeout":
				select {
				case <-g.Context().Done():
				case <-time.After(time.Second):
					t.Fatal("guard did not cancel startup")
				}
				if data, err := os.ReadFile(exe); err != nil || string(data) != "#!/bin/sh\nprintf old\n" {
					t.Fatalf("deadline did not restore executable before teardown: %q, %v", data, err)
				}
			}
			result := g.Finish(errors.New("startup stopped"))
			var exit serve.ExitCodeError
			if mode != "ready" && (!errors.As(result, &exit) || exit.Code != serve.ExitRestart) {
				t.Fatalf("rollback did not request restart: %v", result)
			}
			data, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			want := "#!/bin/sh\nprintf old\n"
			if mode == "ready" {
				want = "#!/bin/sh\nprintf new\n"
			}
			if string(data) != want {
				t.Fatalf("target %q, want %q", data, want)
			}
		})
	}
}

func TestDefinitiveForegroundRollbackExecsOldBinary(t *testing.T) {
	const child = "TEST_DEFINITIVE_FOREGROUND_ROLLBACK"
	if exe := os.Getenv(child); exe != "" {
		h := NewHandoff([]string{exe, "serve"}, os.Environ(), nil).WithHome(filepath.Dir(exe))
		if err := h.armStartup(exe); err != nil {
			t.Fatal(err)
		}
		g, err := h.guardStartup(t.Context(), exe, "", time.Minute)
		if err != nil || g == nil {
			t.Fatalf("guard: %v %v", g, err)
		}
		t.Fatalf("rollback did not exec the original binary: %v", g.Finish(errors.New("definitive startup failed")))
	}
	exe := filepath.Join(t.TempDir(), "coddy")
	putArchiveHandoffFixture(t, exe, "printf new")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestDefinitiveForegroundRollbackExecsOldBinary$")
	cmd.Env = append(os.Environ(), child+"="+exe)
	platform.AdaptCommand(cmd)
	out, err := cmd.Output()
	if err != nil || string(out) != "old" {
		t.Fatalf("rollback output=%q error=%v", out, err)
	}
}

func TestUnarmedDirectoryDoesNotBlockNormalStartup(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "coddy")
	if err := os.WriteFile(exe, []byte("binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := exe + ".update-backup"
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewHandoff([]string{exe, "serve"}, nil, nil).WithHome(home)
	if g, err := h.guardStartup(t.Context(), exe, "1.2.3", time.Second); g != nil || err != nil {
		t.Fatalf("normal startup unexpectedly guarded: %v, %v", g, err)
	}
	if err := h.armStartup(exe); err == nil {
		t.Fatal("an unrelated directory was accepted as an update backup")
	}
}
