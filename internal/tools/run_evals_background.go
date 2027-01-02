package tools

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/evalscript"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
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
		DispatchDepth: swarm.DispatchDepth(ctx),
		SessionID:     env.SessionID, Kind: bgtask.KindAutomation, Label: label,
		Command: code, CWD: env.CWD, ToolCallID: env.ToolCallID,
		TimeoutSeconds: timeout, ExpectedSeconds: expected,
		NotifyOnFinish: wantsWake && shell.WakeAvailable(pool, env),
	}, func(_ string, out io.Writer) (bgtask.Handle, error) {
		return bgtask.RunFunc(func(ctx context.Context) error {
			result, err := runner(ctx, code, timeout)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(out, result)
			return err
		}), nil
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
