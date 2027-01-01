package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestRunEvalsBackgroundGates(t *testing.T) {
	tool := runEvalsTool(true, config.ComputerUseScriptsConfig{})
	for _, tc := range []struct {
		name, args, want string
		enabled, pool    bool
	}{
		{"disabled", `{"code":"return 1", "background":true}`, "disabled", false, true},
		{"unavailable", `{"code":"return 1", "background":true}`, "not available", true, false},
		{"unprepared", `{"code":"return 1", "background":true}`, "agent mode", true, true},
		{"desktop", `{"code":"return 1", "background":true, "computer_use":true}`, "computer_use", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			foreground := 0
			env := &Env{BackgroundEnabled: tc.enabled, RunEvals: func(context.Context, string, int) (string, error) { foreground++; return "1", nil }}
			if tc.pool {
				env.Background = bgtask.New(bgtask.Config{})
			}
			_, err := tool.Execute(context.Background(), tc.args, env)
			if err == nil || !strings.Contains(err.Error(), tc.want) || foreground != 0 {
				t.Fatalf("err=%v foreground=%d; want %q and no execution", err, foreground, tc.want)
			}
		})
	}
}

func TestRunEvalsBackgroundOversizeBeforeLaunch(t *testing.T) {
	pool := bgtask.New(bgtask.Config{})
	defer pool.StopAll()
	prepared := false
	env := &Env{Background: pool, BackgroundEnabled: true, SessionID: "oversize", PrepareBackgroundEval: func() (tooling.EvalRunner, error) {
		prepared = true
		return func(context.Context, string, int) (string, error) { return "null", nil }, nil
	}}
	args := `{"background":true,"code":"` + strings.Repeat("a", 64<<10+1) + `"}`
	_, err := runEvalsTool(false, config.ComputerUseScriptsConfig{}).Execute(t.Context(), args, env)
	if err == nil || !strings.Contains(err.Error(), "script exceeds size limit") || prepared || len(pool.List(env.SessionID)) != 0 {
		t.Fatalf("expected rejection before preparing or launching, got prepared=%t, error=%v", prepared, err)
	}
}

func TestRunEvalsBackgroundDetachedResult(t *testing.T) {
	pool := bgtask.New(bgtask.Config{})
	pool.SubscribeKeyed(bgtask.WakeWatcherKey, func(bgtask.Snapshot) {})
	env := &Env{Background: pool, BackgroundEnabled: true, WakeableSession: true, SessionID: "s1", ToolCallID: "call1"}
	release := make(chan struct{})
	defer pool.StopAll()
	defer close(release)
	prepared := false
	env.PrepareBackgroundEval = func() (tooling.EvalRunner, error) {
		prepared = true
		label := env.ToolCallID
		return func(ctx context.Context, code string, timeout int) (string, error) {
			<-release
			if ctx.Err() != nil || ctx.Value(evalContextKey{}) != nil || code != "return 42" || timeout != 60 || label != "call1" {
				return "", errors.New("runner did not receive detached context and snapshotted arguments")
			}
			return `{"result":42}`, nil
		}, nil
	}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), evalContextKey{}, "turn"))
	defer cancel()
	reply, err := runEvalsTool(false, config.ComputerUseScriptsConfig{}).Execute(ctx, `{"code":"return 42","description":"  Count\n\t rows  ","background":true,"expected_seconds":2}`, env)
	if err != nil || !prepared || !strings.HasPrefix(reply, "Started background task bg_1: Count rows\nEstimated 2s, hard timeout 1m.\nYou will be woken") || strings.Contains(reply, "return 42") {
		t.Fatalf("reply=%q prepared=%v err=%v", reply, prepared, err)
	}
	env.ToolCallID = "next-call"
	env.PrepareBackgroundEval = nil
	cancel()
	// Send instead of closing so the failure path can still unblock the runner.
	release <- struct{}{}
	snap, err := pool.Wait(t.Context(), "s1", "bg_1", time.Second)
	if err != nil || snap.Status != bgtask.StatusSucceeded || snap.Kind != bgtask.KindAutomation || snap.Command != "return 42" || snap.ToolCallID != "call1" || !snap.NotifyOnFinish {
		t.Fatalf("snapshot=%+v err=%v", snap, err)
	}
	out, _, err := pool.Output("s1", "bg_1", 0)
	if err != nil || strings.TrimSpace(out) != `{"result":42}` {
		t.Fatalf("output=%q err=%v", out, err)
	}
}

type evalContextKey struct{}

func TestRunEvalsBackgroundTermination(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    string
		status  bgtask.Status
		wake    bool
		message string
	}{
		{"stop", `{"code":"return 1","background":true,"notify_on_finish":false}`, bgtask.StatusStopped, true, "Keep working"},
		{"timeout", `{"code":"return 1","background":true,"timeout_seconds":2}`, bgtask.StatusTimedOut, false, "Nothing will wake"},
		{"failure", `{"code":"return 1","background":true}`, bgtask.StatusFailed, false, "Nothing will wake"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := bgtask.New(bgtask.Config{MaxTimeoutSeconds: 1})
			defer pool.StopAll()
			if tc.wake {
				pool.SubscribeKeyed(bgtask.WakeWatcherKey, func(bgtask.Snapshot) {})
			}
			env := &Env{Background: pool, BackgroundEnabled: true, WakeableSession: true, SessionID: "s1", PrepareBackgroundEval: func() (tooling.EvalRunner, error) {
				return func(ctx context.Context, _ string, _ int) (string, error) {
					if tc.status == bgtask.StatusFailed {
						return "", errors.New("script failure")
					}
					<-ctx.Done()
					return "", ctx.Err()
				}, nil
			}}
			reply, err := runEvalsTool(false, config.ComputerUseScriptsConfig{}).Execute(t.Context(), tc.args, env)
			if err != nil || !strings.HasPrefix(reply, "Started background task bg_1: Automation task\nHard timeout 1s.") || !strings.Contains(reply, tc.message) {
				t.Fatalf("reply=%q err=%v", reply, err)
			}
			if tc.status == bgtask.StatusStopped {
				if _, err := pool.Stop("s1", "bg_1"); err != nil {
					t.Fatal(err)
				}
			}
			snap, err := pool.Wait(t.Context(), "s1", "bg_1", 3*time.Second)
			if err != nil || snap.Status != tc.status || snap.NotifyOnFinish {
				t.Fatalf("snapshot=%+v err=%v", snap, err)
			}
			if tc.status == bgtask.StatusFailed && snap.Error != "script failure" {
				t.Fatalf("error=%q", snap.Error)
			}
		})
	}
}
