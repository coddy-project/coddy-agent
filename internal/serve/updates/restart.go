package updates

import (
	"errors"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

var errUpdateRestartUnavailable = errors.New("update restart is unavailable")

type restartCoordinator struct {
	mu        sync.Mutex
	installed func() bool
	restart   func() error
	requested bool
}

func (c *restartCoordinator) request() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.requested {
		return nil
	}
	if c.installed == nil || !c.installed() {
		return errors.New("no update is installed")
	}
	if c.restart == nil {
		return errUpdateRestartUnavailable
	}
	if err := c.restart(); err != nil {
		return err
	}
	c.requested = true
	return nil
}

var updateRuntime struct {
	sync.RWMutex
	service *update.Service
	restart *restartCoordinator
	route   string
}

// RestartRoute reports the process's restart mechanism, captured while its
// launch role is available. Without an automatic restart handler it is manual.
func RestartRoute() string {
	updateRuntime.RLock()
	defer updateRuntime.RUnlock()
	if updateRuntime.route == "" {
		return "manual"
	}
	return updateRuntime.route
}

// Updates returns the update service of the currently serving process, if any.
func Updates() *update.Service {
	updateRuntime.RLock()
	defer updateRuntime.RUnlock()
	return updateRuntime.service
}

// RequestUpdateRestart requests a restart only after an update has been installed.
func RequestUpdateRestart() error {
	updateRuntime.RLock()
	defer updateRuntime.RUnlock()
	if updateRuntime.restart == nil {
		return errUpdateRestartUnavailable
	}
	return updateRuntime.restart.request()
}

// RegisterUpdates publishes a service for the lifetime of one serve invocation.
// A missing restart callback deliberately refuses restart instead of risking lockout.
func RegisterUpdates(service *update.Service, restart func() error) func() {
	c := &restartCoordinator{installed: func() bool { return service != nil && service.Status().Phase == update.PhaseInstalled }, restart: restart}
	updateRuntime.Lock()
	updateRuntime.service, updateRuntime.restart = service, c
	updateRuntime.route = restartRoute(restart != nil)
	updateRuntime.Unlock()
	return func() {
		updateRuntime.Lock()
		if updateRuntime.restart == c {
			updateRuntime.service, updateRuntime.restart = nil, nil
			updateRuntime.route = ""
		}
		updateRuntime.Unlock()
	}
}

func restartRoute(automatic bool) string {
	if !automatic || !ReplacementSupported() {
		return "manual"
	}
	switch serve.Role() {
	case serve.RoleWorker:
		return "dispatcher"
	case serve.RoleService:
		return "systemd"
	default:
		return "foreground"
	}
}
