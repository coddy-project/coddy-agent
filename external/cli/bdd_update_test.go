//go:build cli

package cli

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/remote"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

type cliUpdateState struct {
	local  *cliTUIState
	remote *cliRemoteState
	fake   *fakeConsoleUpdates
}

func initializeCLIUpdateScenario(sc *godog.ScenarioContext, t testing.TB) {
	s := &cliUpdateState{local: &cliTUIState{t: t}, remote: &cliRemoteState{}}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		s.local.reset()
		s.remote.reset()
		return ctx, nil
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		s.remote.shutdown()
		s.local.shutdown()
		return ctx, nil
	})
	sc.Step(`^a coddy console app over a stub agent runner$`, s.local.aConsoleAppOverStubRunner)
	sc.Step(`^the console updater offers release "([^"]*)"$`, s.localOffers)
	sc.Step(`^the console app starts$`, s.local.theConsoleAppStarts)
	sc.Step(`^the screen shows the local update hint for "([^"]*)"$`, s.localHint)
	sc.Step(`^the operator submits the command "([^"]*)"$`, s.local.operatorSubmitsCommand)
	sc.Step(`^the terminal shows "([^"]*)"$`, func(text string) error { return s.local.waitVisible(text, 3*time.Second) })
	sc.Step(`^the operator confirms the update$`, func() error { s.local.press("\r"); return nil })
	sc.Step(`^the local updater installed "([^"]*)"$`, s.localInstalled)

	sc.Step(`^a remote console whose server updater offers release "([^"]*)"$`, s.remoteOffers)
	sc.Step(`^the remote console starts$`, s.remote.consoleStarts)
	sc.Step(`^the remote screen shows the server update hint for "([^"]*)"$`, s.remoteHint)
	sc.Step(`^the remote operator submits "([^"]*)"$`, s.remote.operatorSubmits)
	sc.Step(`^the remote terminal shows "([^"]*)"$`, func(text string) error { return s.remote.waitScreen(text, 3*time.Second) })
	sc.Step(`^the remote operator confirms the update$`, func() error { s.remote.app.OnTerminalInput([]byte("\r")); return nil })
	sc.Step(`^the remote server installed "([^"]*)"$`, s.remoteInstalled)
	sc.Step(`^the remote server restarted into "([^"]*)"$`, s.remoteRestarted)
}

func (s *cliUpdateState) localOffers(version string) error {
	s.fake = &fakeConsoleUpdates{status: update.Status{
		Current: "1.0.0", Latest: version, Notes: "Console release notes", Available: true,
		Install: update.InstallInfo{Route: update.RouteArchive, CanInstall: true},
	}}
	s.local.app.updates = s.fake
	return nil
}

func (s *cliUpdateState) localHint(version string) error {
	return s.local.waitScreen("update "+version+" available, /update", 3*time.Second)
}

func (s *cliUpdateState) localInstalled(version string) error {
	deadline := time.Now().Add(within(3 * time.Second))
	for time.Now().Before(deadline) {
		s.fake.mu.Lock()
		installed := strings.Join(s.fake.installed, ",")
		s.fake.mu.Unlock()
		if installed == version {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the local updater did not install %q", version)
}

func (s *cliUpdateState) remoteOffers(version string) error {
	if err := s.remote.fakeServerAnswers("unused"); err != nil {
		return err
	}
	s.remote.server.updateStatus = remote.UpdateStatus{
		Current: "1.0.0", Latest: version, Notes: "Server release notes", Available: true,
		Install: remote.UpdateInstallInfo{Route: update.RouteArchive, CanInstall: true},
		Restart: remote.UpdateRestartInfo{Route: "exec"}, ActiveSessions: 2, BackgroundTasks: 1,
	}
	if err := s.remote.consoleConnectedToRemote(); err != nil {
		return err
	}
	check := true
	s.remote.app.config().Update.Check = &check
	s.remote.app.updates = &fakeConsoleUpdates{status: update.Status{Current: "1.0.0"}}
	return nil
}

func (s *cliUpdateState) remoteHint(version string) error {
	return s.remote.waitScreen("server update "+version+" available, /update server", 3*time.Second)
}

func (s *cliUpdateState) remoteInstalled(version string) error {
	return s.waitRemoteUpdate(version, false)
}

func (s *cliUpdateState) remoteRestarted(version string) error {
	return s.waitRemoteUpdate(version, true)
}

func (s *cliUpdateState) waitRemoteUpdate(version string, restart bool) error {
	deadline := time.Now().Add(within(3 * time.Second))
	for time.Now().Before(deadline) {
		s.remote.server.mu.Lock()
		rows := s.remote.server.updateInstalled
		if restart {
			rows = s.remote.server.updateRestarted
		}
		got := strings.Join(rows, ",")
		s.remote.server.mu.Unlock()
		if got == version {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the remote updater did not process %q (restart=%v)", version, restart)
}

func TestCLIUpdateFeature(t *testing.T) {
	t.Setenv("CODDY_LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "en_US.UTF-8")
	suite := godog.TestSuite{
		Name:                "cli-update",
		ScenarioInitializer: func(sc *godog.ScenarioContext) { initializeCLIUpdateScenario(sc, t) },
		Options: &godog.Options{
			Format: "pretty", Paths: []string{"../../features/cli_update.feature"}, TestingT: t, Strict: true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("cli update feature suite failed")
	}
}
