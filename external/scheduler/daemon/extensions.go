//go:build scheduler

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type extensionScheduleRunner struct {
	digest   string
	cancel   context.CancelFunc
	done     chan struct{}
	stopping bool
}

// extensionScheduleInvoke runs one tick of a schedule; the daemon wires it to
// invokeExtensionSchedule and tests replace it with a double.
type extensionScheduleInvoke func(ctx context.Context, home, cwd string, entry extensions.Entry, schedule extensions.ScheduleManifest, mgr *session.Manager, cfg *config.Config, log *slog.Logger) error

func runExtensionSchedules(ctx context.Context, cfg func() *config.Config, log *slog.Logger, processCWD string, mgr *session.Manager, invoke extensionScheduleInvoke) {
	runners := map[string]*extensionScheduleRunner{}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		home, cwd := "", processCWD
		current := cfg()
		if current != nil {
			home = current.Paths.Home
		}
		desired := map[string]extensions.ScheduleBinding{}
		if home != "" {
			for _, binding := range extensions.ListSchedules(home) {
				desired[binding.Entry.ID+"/"+binding.Schedule.ID] = binding
			}
		}
		for key, runner := range runners {
			if runner.stopping {
				// The key starts its replacement only after the runner that
				// was cancelled for it has exited: the old goroutine can be
				// inside invokeExtensionSchedule as the cancel lands, and a
				// replacement that fired its first tick here would run the
				// same schedule twice at once around a package upgrade.
				select {
				case <-runner.done:
					delete(runners, key)
				default:
				}
				continue
			}
			binding, keep := desired[key]
			if keep && binding.Entry.SHA256 == runner.digest {
				continue
			}
			runner.cancel()
			runner.stopping = true
		}
		for key, binding := range desired {
			if _, exists := runners[key]; exists {
				continue
			}
			runCtx, cancel := context.WithCancel(ctx)
			runner := &extensionScheduleRunner{digest: binding.Entry.SHA256, cancel: cancel, done: make(chan struct{})}
			runners[key] = runner
			go runExtensionSchedule(runCtx, home, cwd, binding, runner.done, log, mgr, current, invoke)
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

func runExtensionSchedule(ctx context.Context, home, cwd string, binding extensions.ScheduleBinding, done chan<- struct{}, log *slog.Logger, mgr *session.Manager, cfg *config.Config, invoke extensionScheduleInvoke) {
	defer close(done)
	schedule := binding.Schedule
	entry := binding.Entry
	interval := time.Duration(schedule.IntervalSeconds) * time.Second
	failures := 0
	for {
		if err := invoke(ctx, home, cwd, entry, schedule, mgr, cfg, log); err != nil {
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

func invokeExtensionSchedule(ctx context.Context, home, cwd string, entry extensions.Entry, schedule extensions.ScheduleManifest, mgr *session.Manager, cfg *config.Config, log *slog.Logger) error {
	runtime, err := extensions.RuntimeForHome(home)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(schedule.TimeoutSeconds)*time.Second)
	defer cancel()
	host := &extensions.LocalHost{Home: home, CWD: cwd, Events: extensions.EventBusForHome(home)}
	host.CallTool = func(callCtx context.Context, extensionID, name string, arguments json.RawMessage) (json.RawMessage, error) {
		if extensionID != entry.ID {
			return nil, errors.New("cannot call tools as another extension")
		}
		state := &session.State{ID: "schedule:" + entry.ID + "/" + schedule.ID, CWD: cwd, Mode: "agent"}
		return agent.NewAgent(cfg, state, nil, log).CallExtensionTool(callCtx, extensionID, name, arguments)
	}
	if mgr != nil {
		host.StopSession = func(id string) error {
			mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: id})
			return nil
		}
		host.AppendMessage = func(id, role, content string) error {
			return mgr.AppendSessionMessage(ctx, id, role, content)
		}
		host.PromptSession = func(promptCtx context.Context, id, text string) (any, error) {
			if id == "" {
				return nil, errors.New("sessions.prompt requires a session id outside an active session")
			}
			return mgr.HandleSessionPromptWithSender(promptCtx, acp.SessionPromptParams{SessionID: id, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}}}, extensionSchedulePromptSender{}, &session.PromptRunOpts{NonUserPrompt: true})
		}
		host.AnswerPermission = func(id, callID string, data json.RawMessage) error {
			var result acp.PermissionResult
			if err := json.Unmarshal(data, &result); err != nil {
				return err
			}
			return session.AnswerInteractivePermission(id, callID, &result)
		}
	}
	_, err = runtime.InvokeSession(callCtx, entry, "schedule.run", extensions.SessionContext{
		ID: "schedule:" + entry.ID + "/" + schedule.ID, CWD: cwd,
	}, map[string]any{
		"schedule": entry.ID + "/" + schedule.ID,
		"fired_at": time.Now().UTC().Format(time.RFC3339Nano),
		"payload":  schedule.Payload,
	}, host)
	return err
}

type extensionSchedulePromptSender struct{}

func (extensionSchedulePromptSender) SendSessionUpdate(string, interface{}) error { return nil }
func (extensionSchedulePromptSender) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject"}, nil
}
func (extensionSchedulePromptSender) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return nil, errors.New("no interactive question surface is available")
}
