//go:build unix

package updates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
	"github.com/cucumber/godog"
)

func TestServeArchiveRestartFeature(t *testing.T) {
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var exe string
			var output []byte
			sc.Step(`^a Coddy archive replacement with a rollback backup$`, func() {
				exe = filepath.Join(t.TempDir(), "coddy")
				putArchiveHandoffFixture(t, exe, `if [ -n "$CODDY_UPDATE_READY_VERSION" ]; then printf ready >&3; exit 0; fi; test -f "$0.update-backup/coddy.old" || exit 42; printf new`)
			})
			sc.Step(`^the replacement passes non-serving validation$`, func() error {
				h := NewHandoff([]string{exe, "serve"}, os.Environ(), serve.ExitCodeError{Code: serve.ExitRestart, Err: errors.New("update requested")}).WithHome(t.TempDir())
				status := update.Status{Latest: "999.0.0", Install: update.InstallInfo{Route: update.RouteArchive}}
				if err := h.Request(exe, status, func() {}); err != nil {
					return err
				}
				attempts := 0
				d := serve.Dispatcher{Worker: func(ctx context.Context) (int, error) {
					attempts++
					if attempts == 1 {
						var exit serve.ExitCodeError
						if err := h.Restart(); !errors.As(err, &exit) {
							return 0, fmt.Errorf("no restart signal: %v", err)
						}
						return exit.Code, nil
					}
					g, err := h.guardStartup(ctx, exe, status.Latest, definitiveStartupTimeout)
					if err != nil {
						return 0, err
					}
					if g == nil {
						return 0, errors.New("no definitive startup guard")
					}
					cmd := exec.CommandContext(ctx, exe, "serve")
					platform.AdaptCommand(cmd)
					output, err = cmd.Output()
					if err == nil && string(output) == "new" {
						g.Ready()
					}
					return 0, g.Finish(err)
				}}
				var failure error
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				run := d.Worker
				d.Worker = func(ctx context.Context) (int, error) {
					code, err := run(ctx)
					if err != nil {
						failure = err
						cancel()
					}
					return code, err
				}
				return errors.Join(d.Run(ctx), failure)
			})
			sc.Step(`^the next dispatcher start uses the replacement executable without a backup$`, func() error {
				if string(output) != "new" {
					return fmt.Errorf("dispatcher started %q, want new", output)
				}
				if _, err := os.Stat(exe + ".update-backup"); !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("rollback backup was not removed: %v", err)
				}
				return nil
			})
		},
		Options: &godog.Options{TestingT: t, Paths: []string{"../../../features/serve_update_restart.feature"}, Format: "progress"},
	}
	if suite.Run() != 0 {
		t.Fatal("serve archive restart feature failed")
	}
}
