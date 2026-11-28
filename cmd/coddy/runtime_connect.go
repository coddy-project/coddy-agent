//go:build cli || (desktop && http && ui)

package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
)

// connectLocalRuntime attaches only after the authenticated IPC hello. An
// older recorded daemon without that endpoint is refused explicitly: starting
// another manager over its session store would recreate the bug this channel
// is meant to remove.
func connectLocalRuntime(ctx context.Context, home string) (*localipc.Client, error) {
	client, err := localipc.Connect(ctx, home)
	if err == nil {
		return client, nil
	}
	if !errors.Is(err, localipc.ErrUnavailable) {
		return nil, fmt.Errorf("the running service's local IPC failed its safety checks: %w", err)
	}
	if rec, readErr := serve.ReadRecord(home); readErr == nil && rec.Serving() {
		return nil, fmt.Errorf("coddy serve (pid %d, worker %d) has no local runtime IPC; restart it with `coddy serve restart` instead of starting a second runtime", rec.PID, rec.WorkerPID)
	}
	if err := rejectServiceWithoutIPC(home); err != nil {
		return nil, err
	}
	return nil, err
}
