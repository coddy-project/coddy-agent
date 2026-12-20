//go:build desktop && ((linux && !android) || freebsd)

package desktop

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/testenv"
)

// Run can refresh the application menu even when it rejects a launch.
// Options.Home alone does not redirect the launcher or its registration receipt.
func TestMain(m *testing.M) {
	os.Exit(testenv.RunWithIsolatedConfig(func() int {
		root, err := filepath.Abs(os.Getenv("CODDY_HOME"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		// A cancelled scenario kills the fake browser before it can clean
		// up its own test home. Keep child temp directories under ours.
		for key, dir := range map[string]string{
			"TMPDIR":          ".",
			"XDG_DATA_HOME":   "data",
			"XDG_CONFIG_HOME": "config",
		} {
			if err := os.Setenv(key, filepath.Join(root, dir)); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		return m.Run()
	}))
}

// Re-enter through TestMain with a disposable user's launcher. Even without
// isolation, the failing regression can only overwrite the fixture.
func TestDesktopTestsPreserveUserLauncher(t *testing.T) {
	const probe = "desktop-xdg-probe"
	if flag.Arg(0) == probe {
		root := os.Getenv("CODDY_HOME")
		for _, key := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME"} {
			dir := os.Getenv(key)
			if !filepath.IsAbs(dir) || filepath.Dir(dir) != root {
				t.Errorf("%s is not isolated: %q", key, dir)
			}
		}
		// Run refreshes the menu before rejecting a missing server.
		err := Run(t.Context(), Options{Home: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "nothing was given to serve") {
			t.Fatalf("unexpected launch result: %v", err)
		}
		path, err := menuEntryPath()
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "StartupWMClass="+WindowClass) {
			t.Fatalf("missing test launcher: %q, %v", b, err)
		}
		fmt.Println(probe)
		return
	}

	run := "-test.run=^" + t.Name() + "$"
	for _, mode := range []string{"explicit", "fallback"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			data := filepath.Join(home, ".local", "share")
			env := []string{"XDG_DATA_HOME=", "XDG_CONFIG_HOME="}
			if mode == "explicit" {
				data = filepath.Join(home, "data")
				env = []string{"XDG_DATA_HOME=" + data, "XDG_CONFIG_HOME=" + filepath.Join(home, "config")}
			}
			entry := filepath.Join(data, "applications", entryName)
			if err := os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
				t.Fatal(err)
			}
			const original = "[Desktop Entry]\nExec=/usr/bin/coddy desktop\n"
			if err := os.WriteFile(entry, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], run, "--", probe)
			// Godog runs "go env" before TestMain. Its telemetry process can
			// outlive the probe and race cleanup of the disposable HOME.
			// The probe needs no external commands.
			cmd.Env = append(append(os.Environ(), "HOME="+home, "PATH="), env...)
			platform.AdaptCommand(cmd)
			if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), probe) {
				t.Errorf("desktop probe: %v\n%s", err, out)
			}
			if got, err := os.ReadFile(entry); err != nil || string(got) != original {
				t.Fatalf("user launcher changed: %q, %v", got, err)
			}
		})
	}
}
