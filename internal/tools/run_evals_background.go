package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/evalscript"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/shell"
)

func startBackgroundEval(ctx context.Context, args runEvalsArgs, timeout int, env *Env) (string, error) {
	if err := evalscript.ValidateSource(args.Code); err != nil {
		return "", err
	}
	pool, err := shell.RequirePool(env)
	if err != nil {
		return "", err
	}
	expected := 0
	if args.ExpectedSeconds != nil {
		expected = *args.ExpectedSeconds
		if expected < 1 {
			return "", errors.New("expected_seconds must be positive")
		}
	}
	if env.PrepareBackgroundEval == nil {
		return "", errors.New("background run_evals_tool requires agent mode and a detached runner for non-interactive calls")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	runner, err := env.PrepareBackgroundEval()
	if err != nil {
		return "", fmt.Errorf("prepare background run_evals_tool: %w", err)
	}
	if runner == nil {
		return "", errors.New("prepare background run_evals_tool: no detached runner")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	label := backgroundEvalLabel(args.Description)
	wantsWake := args.NotifyOnFinish == nil || *args.NotifyOnFinish
	code := args.Code
	snap, err := pool.Launch(bgtask.Spec{
		SessionID: env.SessionID, Kind: bgtask.KindAutomation, Label: label,
		Command: code, CWD: env.CWD, ToolCallID: env.ToolCallID,
		TimeoutSeconds: timeout, ExpectedSeconds: expected,
		NotifyOnFinish: wantsWake && shell.WakeAvailable(pool, env),
	}, func(_ string, out io.Writer) (bgtask.Handle, error) {
		return launchBackgroundEval(runner, code, timeout, out), nil
	})
	if err != nil {
		return "", err
	}
	return shell.BackgroundLaunchReply(snap, label, wantsWake), nil
}

func backgroundEvalLabel(description string) string {
	label := tooling.TaskDescription(description)
	if label == "" {
		return "Automation task"
	}
	return label
}

type backgroundEvalHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func launchBackgroundEval(runner tooling.EvalRunner, code string, timeout int, out io.Writer) *backgroundEvalHandle {
	// Only the pool decides when to stop or time out this task. A turn's context
	// can carry mutable turn state and ends independently of detached work.
	ctx, cancel := context.WithCancel(context.Background())
	h := &backgroundEvalHandle{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		defer cancel()
		result, err := runner(ctx, code, timeout)
		if err == nil {
			_, err = fmt.Fprintln(out, result)
		}
		h.err = err
	}()
	return h
}

func (h *backgroundEvalHandle) Wait() (int, error) {
	<-h.done
	if h.err != nil {
		return 1, h.err
	}
	return 0, nil
}

func (h *backgroundEvalHandle) Stop(time.Duration) error    { h.cancel(); return nil }
func (h *backgroundEvalHandle) PID() int                    { return 0 }
func (h *backgroundEvalHandle) ProcessStartedAt() time.Time { return time.Time{} }
