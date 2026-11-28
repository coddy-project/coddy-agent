//go:build !windows && (cli || (desktop && http && ui))

package main

import (
	"fmt"
	"os"

	"github.com/EvilFreelancer/coddy-agent/internal/serve"
)

func rejectServiceWithoutIPC(home string) error {
	return rejectExistingServiceWithoutIPC(home, serve.ServiceAgentHome(), serviceHint)
}

func rejectExistingServiceWithoutIPC(home, serviceHome string, state func() (string, bool)) error {
	actual, err := os.Stat(home)
	if err != nil {
		return nil
	}
	configured, err := os.Stat(serviceHome)
	if err != nil || !os.SameFile(actual, configured) {
		return nil
	}
	if hint, active := state(); active {
		return fmt.Errorf("%s; restart the service to enable local runtime IPC", hint)
	}
	return nil
}
