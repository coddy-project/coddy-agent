//go:build http && swarm

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/evalscript"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	toolfs "github.com/EvilFreelancer/coddy-agent/internal/tools/fs"
)

var errRemoteEvalDenied = errors.New("tool unavailable or denied by target policy")

// RunRemoteEval runs the server's noninteractive, read-only script profile.
// Neither the caller's tool grants nor a local bypass mode apply to it.
func RunRemoteEval(ctx context.Context, cfg *config.Config, cwd, code string, timeout time.Duration, log *slog.Logger) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, errors.New("target workspace unavailable")
	}
	canonical, err = filepath.Abs(canonical)
	if err != nil {
		return nil, errors.New("target workspace unavailable")
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, errors.New("target workspace unavailable")
	}
	defer func() { _ = root.Close() }()
	if log == nil {
		log = slog.Default()
	}
	workspace := remoteEvalWorkspace{root: root, cwd: canonical}
	for _, path := range []string{cfg.Paths.Home, cfg.Paths.ConfigPath} {
		if path == "" {
			continue
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, errors.New("target workspace unavailable")
		}
		workspace.denied = append(workspace.denied, abs)
		if resolved, err := filepath.EvalSymlinks(abs); err == nil && resolved != abs {
			workspace.denied = append(workspace.denied, resolved)
		}
	}
	state := &session.State{ID: session.NewSessionID(), CWD: canonical, Mode: session.ModeAgent, PermissionMode: config.PermModeAsk}
	registry := tooling.NewRegistry()
	toolfs.RegisterBuiltins(registry.Register)
	a := &Agent{cfg: cfg, state: state, log: log, registry: registry, hooksLoaded: true}
	if _, denied := a.toolCallRefused(string(session.ModeAgent), tools.ToolRunEvals); denied {
		return nil, errRemoteEvalDenied
	}
	a.hooks = remoteEvalHooks(cfg, state, log)
	env := &tools.Env{CWD: canonical, PermissionMode: config.PermModeAsk, Confined: true, EvalScript: true}
	var mu sync.Mutex
	var hookStopped bool
	result, err := evalscript.RunWithLimits(ctx, code, func(ctx context.Context, req evalscript.Request) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil || hookStopped || req.Resource || req.WithLinks || !remoteEvalTool(req.Name) {
			return nil, errRemoteEvalDenied
		}
		tool, ok := a.registry.Get(req.Name)
		if !ok || tool.Source != "" {
			return nil, errRemoteEvalDenied
		}
		if _, denied := a.toolCallRefused(string(session.ModeAgent), req.Name); denied {
			return nil, errRemoteEvalDenied
		}
		args, err := workspace.args(req.Name, req.Args)
		if err != nil {
			return nil, errRemoteEvalDenied
		}
		tc := llm.ToolCall{ID: "eval_" + session.NewSessionID(), Name: req.Name, InputJSON: string(req.Args)}
		pre, _ := a.runPreToolUseHooks(ctx, &tc, string(session.ModeAgent))
		if pre.blocked {
			hookStopped = a.hookStopReason != ""
			if hookStopped {
				cancel()
			}
			return nil, errRemoteEvalDenied
		}
		if tc.InputJSON != string(req.Args) {
			args, err = workspace.args(req.Name, json.RawMessage(tc.InputJSON))
			if err != nil {
				return nil, errRemoteEvalDenied
			}
		}
		d := a.toolPermission(ctx, tc, env, string(session.ModeAgent), pre, false)
		if d.required || d.blocked != "" || ctx.Err() != nil {
			return nil, errRemoteEvalDenied
		}
		external, _ := a.runToolExecuteHooks(ctx, tc, string(session.ModeAgent))
		if external.Stop {
			hookStopped = true
			cancel()
		}
		if external.Stop || external.Blocked() || external.Handled || ctx.Err() != nil {
			return nil, errRemoteEvalDenied
		}
		started := time.Now()
		text, err := workspace.call(ctx, req.Name, args)
		a.runPostToolUseHooks(ctx, tc, text, err, time.Since(started), string(session.ModeAgent))
		if a.hookStopReason != "" {
			hookStopped = true
			cancel()
			return nil, errRemoteEvalDenied
		}
		if err != nil {
			return nil, errors.New("workspace operation failed or was denied")
		}
		return json.Marshal(text)
	}, evalscript.Limits{ExternalTimeout: true})
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("evaluation timed out")
		}
		if ctx.Err() != nil {
			return nil, errors.New("evaluation canceled or stopped by target policy")
		}
		return nil, errors.New("evaluation failed: invalid script or denied tool call")
	}
	return result, nil
}

func remoteEvalTool(name string) bool {
	switch name {
	case "read", "glob", "grep", "print_tree":
		return true
	default:
		return false
	}
}

// Remote evaluations can be narrowed by trusted local hook policy, but do
// not load extension backends or expose session files to hook handlers.
func remoteEvalHooks(cfg *config.Config, state *session.State, log *slog.Logger) *hooks.Runner {
	if !cfg.Hooks.ResolvedEnabled() {
		return nil
	}
	loader := hooks.NewLoader(cfg.Hooks.Files, cfg.Hooks.ResolvedProjectTrust()).WithStore(hooks.NewTrustStore(cfg.Paths.Home))
	loader.Log = log
	sources := loader.Load(state.GetCWD(), cfg.Paths.Home)
	if len(sources) == 0 {
		return nil
	}
	return &hooks.Runner{Sources: sources, Session: hooks.Session{ID: state.GetID(), CWD: state.GetCWD(), PermissionMode: config.PermModeAsk, Mode: string(session.ModeAgent)}, Home: cfg.Paths.Home, TimeoutSeconds: cfg.Hooks.EffectiveDefaultTimeoutSeconds(), MaxOutputChars: cfg.Hooks.EffectiveMaxOutputChars(), Log: log}
}
