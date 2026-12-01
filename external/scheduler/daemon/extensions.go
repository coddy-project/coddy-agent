//go:build scheduler

package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type extensionScheduleRunner struct {
	digest string
	cancel context.CancelFunc
	done   chan struct{}
}

func runExtensionSchedules(ctx context.Context, cfg func() *config.Config, log *slog.Logger, processCWD string) {
	runners := map[string]extensionScheduleRunner{}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		home, cwd := "", processCWD
		if current := cfg(); current != nil {
			home = current.Paths.Home
		}
		desired := map[string]extensions.ScheduleBinding{}
		if home != "" {
			for _, binding := range extensions.ListSchedules(home) {
				desired[binding.Entry.ID+"/"+binding.Schedule.ID] = binding
			}
		}
		for key, runner := range runners {
			binding, keep := desired[key]
			if keep && binding.Entry.SHA256 == runner.digest {
				continue
			}
			runner.cancel()
			delete(runners, key)
		}
		for key, binding := range desired {
			if _, exists := runners[key]; exists {
				continue
			}
			runCtx, cancel := context.WithCancel(ctx)
			runner := extensionScheduleRunner{digest: binding.Entry.SHA256, cancel: cancel, done: make(chan struct{})}
			runners[key] = runner
			go runExtensionSchedule(runCtx, home, cwd, binding, runner.done, log)
		}
		select {
		case <-ctx.Done():
			for _, runner := range runners {
				runner.cancel()
			}
			for _, runner := range runners {
				<-runner.done
			}
			return
		case <-ticker.C:
		}
	}
}

func runExtensionSchedule(ctx context.Context, home, cwd string, binding extensions.ScheduleBinding, done chan<- struct{}, log *slog.Logger) {
	defer close(done)
	schedule := binding.Schedule
	entry := binding.Entry
	interval := time.Duration(schedule.IntervalSeconds) * time.Second
	failures := 0
	for {
		if err := invokeExtensionSchedule(ctx, home, cwd, entry, schedule); err != nil {
			if ctx.Err() == nil {
				failures++
				if failures == 1 || failures%60 == 0 {
					log.Warn("extension schedule failed", "extension", entry.ID, "schedule", schedule.ID, "consecutive_failures", failures, "error", err)
				}
			}
		} else {
			failures = 0
			log.Debug("extension schedule finished", "extension", entry.ID, "schedule", schedule.ID)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func invokeExtensionSchedule(ctx context.Context, home, cwd string, entry extensions.Entry, schedule extensions.ScheduleManifest) error {
	runtime, err := extensions.RuntimeForHome(home)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(schedule.TimeoutSeconds)*time.Second)
	defer cancel()
	_, err = runtime.InvokeSession(callCtx, entry, "schedule.run", extensions.SessionContext{
		ID: "schedule:" + entry.ID + "/" + schedule.ID, CWD: cwd,
	}, map[string]any{
		"schedule": entry.ID + "/" + schedule.ID,
		"fired_at": time.Now().UTC().Format(time.RFC3339Nano),
		"payload":  schedule.Payload,
	}, &extensions.LocalHost{Home: home, CWD: cwd, Events: extensions.EventBusForHome(home)})
	return err
}
