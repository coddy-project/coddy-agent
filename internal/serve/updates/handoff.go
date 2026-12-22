package updates

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

// Handoff schedules a process replacement after the caller's shutdown has
// released listeners, the runtime owner lock, and other process resources.
type Handoff struct {
	mu             sync.Mutex
	exe            string
	home           string
	args, env      []string
	supervised     bool
	supervisorExit error
	status         update.Status
}

// NewHandoff records the launch command before the serve role is removed from
// the environment inherited by ordinary child processes.
func NewHandoff(args, env []string, supervisorExit error) *Handoff {
	return &Handoff{args: append([]string(nil), args...), env: append([]string(nil), env...), supervised: supervisorExit != nil, supervisorExit: supervisorExit}
}

// WithHome binds archive startup to the home whose runtime ownership the
// caller holds. Call it before registering the handoff.
func (h *Handoff) WithHome(home string) *Handoff {
	if home == "" {
		return h
	}
	if abs, err := filepath.Abs(home); err == nil {
		h.home = abs
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			h.home = resolved
		}
	}
	return h
}

// Request checks the restart route before asking the current process to stop.
func (h *Handoff) Request(exe string, status update.Status, stop func()) error {
	if !ReplacementSupported() {
		return errors.New("automatic restart is unavailable on Windows; exit Coddy and start it again after the update helper finishes")
	}
	switch status.Install.Route {
	case update.RouteArchive, update.RoutePackage:
	default:
		return fmt.Errorf("automatic restart is unavailable for update route %q", status.Install.Route)
	}
	if len(h.args) < 2 || !filepath.IsAbs(exe) || status.Latest == "" || stop == nil {
		return errUpdateRestartUnavailable
	}
	if fi, err := os.Stat(exe); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return errors.New("the installed Coddy executable is not runnable")
	}
	if status.Install.Route == update.RouteArchive {
		if h.home == "" {
			return errors.New("automatic archive restart requires a runtime owner")
		}
		if err := backupAt(exe).ValidateBackup(); err != nil {
			return fmt.Errorf("cannot verify the rollback backup: %w", err)
		}
	}
	h.mu.Lock()
	h.exe, h.status = exe, status
	h.mu.Unlock()
	stop()
	return nil
}

func backupAt(exe string) *update.Service {
	return update.NewService(update.Options{InstallPath: exe}, "")
}

// Pending reports whether an installed update was accepted for restart.
func (h *Handoff) Pending() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.exe != ""
}
