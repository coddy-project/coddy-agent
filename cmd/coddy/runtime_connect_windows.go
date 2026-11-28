//go:build windows && (cli || (desktop && http && ui))

package main

import (
	"fmt"
)

func rejectServiceWithoutIPC(home string) error {
	state, err := windowsServiceState()
	if err == nil && state.Running && state.ServesHome(home) {
		return fmt.Errorf("the Coddy Windows service for this home has no local runtime IPC; restart it with `coddy serve restart` instead of starting a second runtime")
	}
	return nil
}
