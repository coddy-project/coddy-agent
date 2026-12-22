//go:build cli

package cli

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/remote"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

type fakeConsoleUpdates struct {
	mu        sync.Mutex
	status    update.Status
	checked   int
	installed []string
}

func (f *fakeConsoleUpdates) Check(context.Context) (update.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked++
	return f.status, nil
}

func (f *fakeConsoleUpdates) Install(_ context.Context, expected string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installed = append(f.installed, expected)
	f.status.Phase = update.PhaseInstalled
	f.status.Percent = 100
	return nil
}

type fakeServerUpdates struct {
	mu          sync.Mutex
	status      remote.UpdateStatus
	responses   []remote.UpdateStatus
	errors      []error
	checks      int
	statusCalls int
	installs    []string
	restarts    []string
}

func (f *fakeServerUpdates) UpdateStatus(context.Context) (remote.UpdateStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statusCalls++
	var err error
	if len(f.errors) > 0 {
		err = f.errors[0]
		f.errors = f.errors[1:]
	}
	status := f.status
	if len(f.responses) > 0 {
		status = f.responses[0]
		f.responses = f.responses[1:]
		f.status = status
	}
	return status, err
}

func (f *fakeServerUpdates) CheckUpdates(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	return nil
}

func (f *fakeServerUpdates) InstallUpdate(_ context.Context, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installs = append(f.installs, version)
	return nil
}

func (f *fakeServerUpdates) RestartUpdate(_ context.Context, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restarts = append(f.restarts, version)
	return nil
}

func installedConsoleStatus(version, restartRoute string) consoleUpdateStatus {
	return consoleUpdateStatus{
		current: "1.0.0", latest: version, phase: update.PhaseInstalled, available: false,
		install:      update.InstallInfo{Route: update.RouteArchive, CanInstall: true},
		restartRoute: restartRoute, activeSessions: 4, backgroundTasks: 2,
	}
}

func TestUpdateSlashIsHandledByTheConsole(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	a.updates = &fakeConsoleUpdates{status: update.Status{Current: "1.0.0", Latest: "1.1.0", Available: true}}
	if !a.dispatchSlash("/update") {
		t.Fatal("/update reached the agent instead of the console")
	}
	if !a.dispatchSlash("/update server") {
		t.Fatal("/update server reached the agent instead of the console")
	}
}

func TestUpdateStartupHonoursDisabledChecks(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	off := false
	a.config().Update.Check = &off
	fake := &fakeConsoleUpdates{status: update.Status{Current: "1.0.0", Latest: "1.1.0", Available: true}}
	a.updates = fake
	a.startUpdateChecks()
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.checked != 0 {
		t.Fatalf("automatic checks ran %d times with update.check=false", fake.checked)
	}
}

func TestRemoteStartupReadIsIndependentOfLocalOptOut(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	off := false
	a.config().Update.Check = &off
	server := &fakeServerUpdates{status: remote.UpdateStatus{Latest: "1.1.0", Available: true}}
	a.serverUpdates = server
	a.startUpdateChecks()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		server.mu.Lock()
		calls, checks := server.statusCalls, server.checks
		server.mu.Unlock()
		if calls > 0 {
			if checks != 0 {
				t.Fatal("the automatic remote hint triggered POST /check")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the attached server's cached status was not read")
}

func TestLocalChecksRepeatUnderTheWorkContext(t *testing.T) {
	a := newTestApp(t)
	fake := &fakeConsoleUpdates{status: update.Status{Current: "1.0.0"}}
	a.updates = fake
	go a.runLocalUpdateChecks(time.Millisecond)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		fake.mu.Lock()
		checks := fake.checked
		fake.mu.Unlock()
		if checks >= 2 {
			a.Close()
			return
		}
		time.Sleep(time.Millisecond)
	}
	a.Close()
	t.Fatal("the local release check did not repeat")
}

func TestRemoteCheckingStatusRetriesWithoutManualCheck(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	server := &fakeServerUpdates{status: remote.UpdateStatus{Phase: update.PhaseChecking},
		responses: []remote.UpdateStatus{{Phase: update.PhaseChecking}, {Latest: "1.1.0", Available: true}}}
	a.serverUpdates = server
	go a.runServerUpdateChecks(time.Millisecond)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		server.mu.Lock()
		calls, checks := server.statusCalls, server.checks
		server.mu.Unlock()
		if calls >= 2 {
			if checks != 0 {
				t.Fatal("remote retry triggered POST /check")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("a server in checking phase was not retried")
}

func TestInstalledServerOffersRestartAfterDeferAndFailure(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	status := installedConsoleStatus("1.1.0", "exec")
	a.applyUpdateCheck(updateCheckDone{server: true, status: status})
	modal, ok := a.modal.(*selectorModal)
	if !ok || modal.title != "Restart server" {
		t.Fatalf("installed server modal = %T, want Restart server", a.modal)
	}
	if !strings.Contains(modal.body, "4 active session(s)") || !strings.Contains(modal.body, "2 background task(s)") {
		t.Fatalf("restart warning lost the fresh counts: %q", modal.body)
	}
	modal.OnDone(nil)
	if !strings.Contains(transcriptText(a), "Restart deferred") {
		t.Fatalf("restart cancellation was not distinguished: %s", transcriptText(a))
	}
	a.applyUpdateRestart(updateRestartDone{version: "1.1.0", err: errors.New("connection lost")})
	a.applyUpdateCheck(updateCheckDone{server: true, status: status})
	if modal, ok := a.modal.(*selectorModal); !ok || modal.title != "Restart server" {
		t.Fatal("an installed release was not offered restart again after an error")
	}
}

func TestManualRestartRoutesDoNotOpenRestartConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status consoleUpdateStatus
	}{
		{name: "Windows", status: func() consoleUpdateStatus {
			s := installedConsoleStatus("1.1.0", "exec")
			s.install.Route = update.RouteWindows
			return s
		}()},
		{name: "manual", status: installedConsoleStatus("1.1.0", "manual")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t)
			defer a.Close()
			a.applyUpdateInstall(updateInstallDone{server: true, status: tc.status})
			if a.modal != nil {
				t.Fatal("manual restart route opened Restart server")
			}
			if text := transcriptText(a); !strings.Contains(text, "Exit and restart the server") {
				t.Fatalf("manual restart instructions missing: %s", text)
			}
		})
	}
}

func TestLocalWindowsInstallWaitsForExit(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	status := installedConsoleStatus("1.1.0", "")
	status.install.Route = update.RouteWindows
	a.applyUpdateInstall(updateInstallDone{status: status})
	if text := transcriptText(a); !strings.Contains(text, "Exit Coddy") || !strings.Contains(text, "Windows helper") || !strings.Contains(text, "start Coddy manually") {
		t.Fatalf("Windows pending-exit instructions missing: %s", text)
	}
}

func TestRemoteVersionCannotInjectTerminalTextIntoHint(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	status := remote.UpdateStatus{Latest: "1.2.3\x1b[31m\nforged", Available: true}
	converted := serverConsoleUpdateStatus(status)
	a.applyUpdateHint(updateHintLoaded{server: &converted})
	text := strings.Join(a.header.Render(100), "\n")
	if converted.latest != "" || strings.Contains(text, "forged") {
		t.Fatalf("unsafe remote release reached the header: %q", text)
	}
}

func TestEmptyAndFailedReleaseStatusIsNotUpToDate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status consoleUpdateStatus
		want   string
	}{
		{name: "development", status: consoleUpdateStatus{current: "dev", install: update.InstallInfo{Route: update.RouteDev, Reason: "development build"}}, want: "development build"},
		{name: "failed", status: consoleUpdateStatus{current: "1.0.0", phase: update.PhaseFailed, phaseError: "signature failed"}, want: "signature failed"},
		{name: "empty", status: consoleUpdateStatus{current: "1.0.0"}, want: "No newer release information is available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t)
			defer a.Close()
			a.applyUpdateCheck(updateCheckDone{status: tc.status})
			text := transcriptText(a)
			if strings.Contains(text, "is up to date") || !strings.Contains(text, tc.want) {
				t.Fatalf("status was misreported: %s", text)
			}
		})
	}
}

func TestUpdateConfirmationDoesNotWarnAboutRestart(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	a.openUpdateConfirmation(installedConsoleStatus("1.1.0", "exec"), true, false)
	modal := a.modal.(*selectorModal)
	if strings.Contains(modal.body, "Restarting pauses") {
		t.Fatalf("install confirmation contains a restart warning: %q", modal.body)
	}
}

func TestServerPollingToleratesTransientErrorsAndReturnsFreshSnapshot(t *testing.T) {
	fresh := remote.UpdateStatus{Current: "1.0.0", Latest: "1.1.0", Phase: update.PhaseInstalled,
		Install: remote.UpdateInstallInfo{Route: update.RouteArchive, CanInstall: true},
		Restart: remote.UpdateRestartInfo{Route: "exec"}, ActiveSessions: 7, BackgroundTasks: 5}
	server := &fakeServerUpdates{
		status:    remote.UpdateStatus{Latest: "1.1.0", Phase: update.PhaseInstalling},
		responses: []remote.UpdateStatus{{Latest: "1.1.0", Phase: update.PhaseInstalling}, fresh},
		errors:    []error{errors.New("temporary disconnect"), nil},
	}
	got, err := pollServerUpdate(context.Background(), server, "1.1.0", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if got.activeSessions != 7 || got.backgroundTasks != 5 {
		t.Fatalf("poll returned stale counts: %+v", got)
	}
}

func TestServerPollingBoundsLostMonitoringAndRejectsWrongRelease(t *testing.T) {
	t.Run("monitoring lost", func(t *testing.T) {
		server := &fakeServerUpdates{status: remote.UpdateStatus{Latest: "1.1.0", Phase: update.PhaseInstalling},
			errors: []error{errors.New("one"), errors.New("two"), errors.New("three"), errors.New("four")}}
		_, err := pollServerUpdate(context.Background(), server, "1.1.0", time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "monitoring lost") {
			t.Fatalf("error = %v, lost monitoring was not distinguished", err)
		}
	})
	t.Run("wrong release", func(t *testing.T) {
		server := &fakeServerUpdates{status: remote.UpdateStatus{Latest: "1.2.0", Phase: update.PhaseInstalled}}
		_, err := pollServerUpdate(context.Background(), server, "1.1.0", time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "confirmed release") {
			t.Fatalf("error = %v, wrong installed release was accepted", err)
		}
	})
}

func TestUpdateRouteThatCannotInstallPrintsItsCommand(t *testing.T) {
	a := newTestApp(t)
	a.applyUpdateCheck(updateCheckDone{status: consoleUpdateStatus{
		current: "1.0.0", latest: "1.1.0", available: true,
		install: update.InstallInfo{Route: update.RouteHomebrew, CanInstall: false,
			Reason: "Homebrew owns this installation", Command: "brew upgrade --cask coddy"},
	}})
	if a.modal != nil {
		t.Fatal("a refused route opened an install confirmation")
	}
	text := transcriptText(a)
	if !strings.Contains(text, "Homebrew owns this installation") || !strings.Contains(text, "Run: brew upgrade --cask coddy") {
		t.Fatalf("refused route did not explain the manual update:\n%s", text)
	}
}
