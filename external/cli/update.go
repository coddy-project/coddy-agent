//go:build cli

package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

const (
	localUpdateCheckInterval   = 24 * time.Hour
	serverUpdateReadInterval   = 5 * time.Minute
	serverUpdateRetryInterval  = 2 * time.Second
	serverUpdatePollInterval   = time.Second
	serverUpdateErrorLimit     = 3
	serverUpdateMonitorTimeout = 5 * time.Minute
)

type consoleUpdateService interface {
	Check(context.Context) (update.Status, error)
	Install(context.Context, string) error
}

type consoleUpdateProgress interface {
	InstallWithProgress(context.Context, string, func(string, int)) error
}

type serverUpdateClient interface {
	UpdateStatus(context.Context) (remote.UpdateStatus, error)
	CheckUpdates(context.Context) error
	InstallUpdate(context.Context, string) error
	RestartUpdate(context.Context, string) error
}

func newConsoleUpdateService(cfgHome string) consoleUpdateService {
	return update.NewService(update.Options{}, cfgHome)
}

// consoleUpdateStatus is the single snapshot the UI uses. Conversion and
// sanitation happen at the local service and remote JSON boundaries.
type consoleUpdateStatus struct {
	current, latest, notes string
	phase, phaseError      string
	available              bool
	install                update.InstallInfo
	restartRoute           string
	activeSessions         int
	backgroundTasks        int
}

// cleanConsoleVersion rejects terminal control input rather than displaying a
// partially cleaned version that could still change the meaning of the hint.
func cleanConsoleVersion(raw string) string {
	if len(raw) > 128 || strings.ContainsAny(raw, "\r\n\t") {
		return ""
	}
	clean := tui.SanitizeText(raw)
	if clean != raw {
		return ""
	}
	clean = strings.TrimSpace(clean)
	if strings.Contains(clean, " ") {
		return ""
	}
	return clean
}

func localConsoleUpdateStatus(status update.Status) consoleUpdateStatus {
	return consoleUpdateStatus{
		current: cleanConsoleVersion(status.Current), latest: cleanConsoleVersion(status.Latest),
		notes: status.Notes, phase: status.Phase, phaseError: status.Error,
		available: status.Available, install: status.Install,
	}
}

func serverConsoleUpdateStatus(status remote.UpdateStatus) consoleUpdateStatus {
	return consoleUpdateStatus{
		current: cleanConsoleVersion(status.Current), latest: cleanConsoleVersion(status.Latest),
		notes: status.Notes, phase: status.Phase, phaseError: status.Error,
		available: status.Available,
		install: update.InstallInfo{Route: status.Install.Route, CanInstall: status.Install.CanInstall,
			Reason: status.Install.Reason, Command: status.Install.Command},
		restartRoute:   status.Restart.Route,
		activeSessions: status.ActiveSessions, backgroundTasks: status.BackgroundTasks,
	}
}

type updateCheckDone struct {
	server bool
	status consoleUpdateStatus
	err    error
}

type updateInstallDone struct {
	server bool
	status consoleUpdateStatus
	err    error
}

type updateRestartDone struct {
	version string
	err     error
}

type updateHintLoaded struct {
	local  *consoleUpdateStatus
	server *consoleUpdateStatus
}

// startUpdateChecks is called after the first frame. Local release requests
// are optional; the attached server's cached status is independent of that
// setting and is never refreshed with POST /check by these workers.
func (a *App) startUpdateChecks() {
	if a.updates != nil && a.config().UpdateChecksEnabled() {
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			a.runLocalUpdateChecks(localUpdateCheckInterval)
		}()
	}
	if a.serverUpdates != nil {
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			a.runServerUpdateChecks(serverUpdateReadInterval)
		}()
	}
}

func (a *App) runLocalUpdateChecks(interval time.Duration) {
	for a.workCtx.Err() == nil {
		if a.config().UpdateChecksEnabled() {
			if status, err := a.updates.Check(a.workCtx); err == nil {
				converted := localConsoleUpdateStatus(status)
				a.postUI(func() { a.applyUpdateHint(updateHintLoaded{local: &converted}) })
			}
		}
		if !a.waitUpdateTimer(interval) {
			return
		}
	}
}

func (a *App) runServerUpdateChecks(interval time.Duration) {
	for a.workCtx.Err() == nil {
		wait := interval
		status, err := a.serverUpdates.UpdateStatus(a.workCtx)
		if err == nil {
			converted := serverConsoleUpdateStatus(status)
			a.postUI(func() { a.applyUpdateHint(updateHintLoaded{server: &converted}) })
			if converted.phase == update.PhaseChecking {
				wait = min(interval, serverUpdateRetryInterval)
			}
		}
		if !a.waitUpdateTimer(wait) {
			return
		}
	}
}

func (a *App) waitUpdateTimer(delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-a.workCtx.Done():
		return false
	case <-a.closed:
		return false
	case <-timer.C:
		return true
	}
}

func (a *App) applyUpdateHint(msg updateHintLoaded) {
	if msg.local != nil {
		a.localUpdate = *msg.local
	}
	if msg.server != nil {
		a.serverUpdate = *msg.server
	}
	a.refreshUpdateHint()
}

func (a *App) refreshUpdateHint() {
	local, server := "", ""
	if version := cleanConsoleVersion(a.localUpdate.latest); a.localUpdate.available && version != "" {
		local = "update " + version + " available, /update"
	}
	if version := cleanConsoleVersion(a.serverUpdate.latest); a.serverUpdate.available && version != "" {
		server = "server update " + version + " available, /update server"
	}
	a.header.SetUpdateHints(local, server)
}

func (a *App) dispatchUpdate(args []string) {
	server := len(args) == 1 && args[0] == "server"
	if len(args) > 1 || (len(args) == 1 && !server) {
		a.appendStatus(roleWarning, "Usage: /update or /update server")
		return
	}
	if a.updateBusy {
		a.appendStatus(roleWarning, "An update operation is already in progress")
		return
	}
	if server && a.serverUpdates == nil {
		a.appendStatus(roleWarning, "/update server requires --remote or an attached local Coddy server")
		return
	}
	if !server && a.updates == nil {
		a.appendStatus(roleWarning, "The local updater is unavailable")
		return
	}
	a.updateBusy = true
	a.appendStatus(roleDim, "Checking for updates…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		msg := updateCheckDone{server: server}
		if server {
			if err := a.serverUpdates.CheckUpdates(a.workCtx); err != nil {
				msg.err = err
			} else if status, err := a.serverUpdates.UpdateStatus(a.workCtx); err != nil {
				msg.err = err
			} else {
				msg.status = serverConsoleUpdateStatus(status)
			}
		} else if status, err := a.updates.Check(a.workCtx); err != nil {
			msg.err = err
		} else {
			msg.status = localConsoleUpdateStatus(status)
		}
		select {
		case a.updatesCh <- updateMsg{update: msg}:
		case <-a.closed:
		}
	}()
}

func (a *App) applyUpdateCheck(msg updateCheckDone) {
	a.updateBusy = false
	if msg.err != nil {
		a.appendStatus(roleError, "Update check failed: "+msg.err.Error())
		return
	}
	if msg.server {
		a.serverUpdate = msg.status
	} else {
		a.localUpdate = msg.status
	}
	a.refreshUpdateHint()
	if msg.status.phase == update.PhaseInstalled {
		if msg.server {
			a.offerInstalledServer(msg.status)
		} else {
			a.showLocalPendingExit(msg.status)
		}
		return
	}
	if msg.status.phase == update.PhaseFailed {
		reason := strings.TrimSpace(msg.status.phaseError)
		if reason == "" {
			reason = "the previous update failed"
		}
		a.appendStatus(roleError, "Update check failed: "+reason)
		return
	}
	if msg.status.latest == "" {
		reason := strings.TrimSpace(msg.status.install.Reason)
		if reason == "" {
			reason = strings.TrimSpace(msg.status.phaseError)
		}
		if reason == "" {
			reason = "No newer release information is available."
		}
		a.appendStatus(roleWarning, reason)
		return
	}
	if !msg.status.available {
		a.appendStatus(roleDim, "Coddy "+msg.status.current+" is up to date.")
		return
	}
	a.appendStatus(roleDim, msg.status.current+" -> "+msg.status.latest)
	if notes := strings.TrimSpace(msg.status.notes); notes != "" {
		a.appendStatus(roleDim, notes)
	}
	if !msg.status.install.CanInstall {
		reason := strings.TrimSpace(msg.status.install.Reason)
		if reason == "" {
			reason = "This installation cannot be updated in place."
		}
		a.appendStatus(roleWarning, reason)
		if command := strings.TrimSpace(msg.status.install.Command); command != "" {
			a.appendStatus(roleDim, "Run: "+command)
		}
		return
	}
	a.openUpdateConfirmation(msg.status, msg.server, false)
}

func (a *App) openUpdateConfirmation(status consoleUpdateStatus, server, restart bool) {
	title, confirm := "Update Coddy", "Update"
	if server {
		title = "Update server"
	}
	if restart {
		title, confirm = "Restart server", "Restart now"
	}
	body := status.current + " -> " + status.latest
	if route := strings.TrimSpace(status.install.Route); route != "" {
		body += "\nRoute: " + route
	}
	if notes := strings.TrimSpace(status.notes); notes != "" {
		body += "\n\n" + notes
	}
	if server && restart {
		body += fmt.Sprintf("\n\nRestarting pauses %d active session(s) and ends %d background task(s). Continue each session by hand after the restart.",
			status.activeSessions, status.backgroundTasks)
	}
	items := []tui.SelectItem{{Value: "confirm", Label: confirm}, {Value: "cancel", Label: "Cancel"}}
	sel := newSelectorModal(a.theme, title, items, 2, a.screen.RequestRender)
	sel.body = tui.SanitizeText(body)
	sel.rebuild()
	sel.OnDone = func(item *tui.SelectItem) {
		a.closeModal()
		if item == nil || item.Value != "confirm" {
			a.updateBusy = false
			if restart {
				a.appendStatus(roleDim, "Restart deferred. Run /update server to restart into "+status.latest+".")
			} else {
				a.appendStatus(roleDim, "Update cancelled")
			}
			return
		}
		if restart {
			a.startServerRestart(status.latest)
		} else {
			a.startUpdateInstall(status, server)
		}
	}
	a.updateBusy = true
	a.openModal(sel)
}

func (a *App) startUpdateInstall(status consoleUpdateStatus, server bool) {
	a.appendStatus(roleDim, "Installing "+status.latest+"…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		msg := updateInstallDone{server: server, status: status}
		if server {
			msg.status, msg.err = a.installServerUpdate(status.latest)
		} else if progress, ok := a.updates.(consoleUpdateProgress); ok {
			msg.err = progress.InstallWithProgress(a.workCtx, status.latest, func(stage string, percent int) {
				line := "Update: " + stage
				if percent >= 0 {
					line += fmt.Sprintf(" (%d%%)", percent)
				}
				a.postUI(func() { a.appendStatus(roleDim, line) })
			})
		} else {
			msg.err = a.updates.Install(a.workCtx, status.latest)
		}
		select {
		case a.updatesCh <- updateMsg{update: msg}:
		case <-a.closed:
		}
	}()
}

func (a *App) installServerUpdate(version string) (consoleUpdateStatus, error) {
	if err := a.serverUpdates.InstallUpdate(a.workCtx, version); err != nil {
		return consoleUpdateStatus{}, err
	}
	return pollServerUpdate(a.workCtx, a.serverUpdates, version, serverUpdatePollInterval)
}

// pollServerUpdate returns the exact installed snapshot used by the restart
// warning. Transient read failures are bounded; exhausting them means the
// installation outcome is unknown, not that the server reported a failure.
func pollServerUpdate(ctx context.Context, client serverUpdateClient, version string, interval time.Duration) (consoleUpdateStatus, error) {
	deadline := time.NewTimer(serverUpdateMonitorTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failures := 0
	for {
		status, err := client.UpdateStatus(ctx)
		if err != nil {
			failures++
			if failures >= serverUpdateErrorLimit {
				return consoleUpdateStatus{}, fmt.Errorf("update monitoring lost after %d status read failures; installation state is unknown: %w", failures, err)
			}
		} else {
			failures = 0
			converted := serverConsoleUpdateStatus(status)
			switch converted.phase {
			case update.PhaseInstalled:
				if converted.latest != version {
					return consoleUpdateStatus{}, fmt.Errorf("the installed release %q does not match the confirmed release %q", converted.latest, version)
				}
				return converted, nil
			case update.PhaseFailed:
				if converted.phaseError != "" {
					return consoleUpdateStatus{}, fmt.Errorf("server update failed: %s", converted.phaseError)
				}
				return consoleUpdateStatus{}, fmt.Errorf("server update failed")
			}
		}
		select {
		case <-ctx.Done():
			return consoleUpdateStatus{}, ctx.Err()
		case <-deadline.C:
			return consoleUpdateStatus{}, fmt.Errorf("update monitoring lost: timed out waiting for the installed release; installation state is unknown")
		case <-ticker.C:
		}
	}
}

func (a *App) applyUpdateInstall(msg updateInstallDone) {
	if msg.err != nil {
		a.updateBusy = false
		a.appendStatus(roleError, "Update: "+msg.err.Error())
		return
	}
	if !msg.server {
		a.updateBusy = false
		msg.status.phase = update.PhaseInstalled
		msg.status.available = false
		a.localUpdate = msg.status
		a.refreshUpdateHint()
		a.showLocalPendingExit(msg.status)
		return
	}
	msg.status.available = false
	a.serverUpdate = msg.status
	a.refreshUpdateHint()
	a.offerInstalledServer(msg.status)
}

func (a *App) showLocalPendingExit(status consoleUpdateStatus) {
	if status.install.Route == update.RouteWindows {
		a.appendStatus(roleSuccess, "Exit Coddy. Wait for the Windows helper, then start Coddy manually.")
		return
	}
	a.appendStatus(roleSuccess, "Installed "+status.latest+". Exit and start coddy again to use it.")
}

func (a *App) offerInstalledServer(status consoleUpdateStatus) {
	if status.install.Route == update.RouteWindows || status.restartRoute == "manual" {
		a.updateBusy = false
		a.appendStatus(roleSuccess, "Update staged. Exit and restart the server manually after replacement.")
		return
	}
	a.openUpdateConfirmation(status, true, true)
}

func (a *App) startServerRestart(version string) {
	a.appendStatus(roleDim, "Requesting server restart…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := a.serverUpdates.RestartUpdate(a.workCtx, version)
		select {
		case a.updatesCh <- updateMsg{update: updateRestartDone{version: version, err: err}}:
		case <-a.closed:
		}
	}()
}

func (a *App) applyUpdateRestart(msg updateRestartDone) {
	a.updateBusy = false
	if msg.err != nil {
		a.appendStatus(roleError, "Server restart failed: "+msg.err.Error()+". Run /update server to try again.")
		return
	}
	a.appendStatus(roleSuccess, "Restart requested for "+msg.version+". Reconnect after the server comes back.")
}
