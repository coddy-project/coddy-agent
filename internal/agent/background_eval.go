package agent

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/EvilFreelancer/coddy-agent/internal/evalscript"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/shell"
)

// A detached script can run after this agent has moved on to another turn.
// Capture the offer, grants and hook runner now, never the turn's callbacks.
func (a *Agent) prepareBackgroundEval(mode string, env *tools.Env) (tooling.EvalRunner, error) {
	st := sessionStatePtr(a.state)
	if mode != "agent" || a.subagent != nil || st == nil || st.GetTurnRestriction() != nil || env.Confined {
		return nil, errors.New("background automation requires an unrestricted main session in agent mode")
	}
	perm := effectivePermMode(st, a.cfg)
	state := &session.State{
		ID: st.GetID(), CWD: env.CWD, Mode: session.ModeAgent,
		PermissionMode: perm, PermissionCommandGrants: st.GetPermissionCommandGrants(),
		PermissionHTTPGrants: st.GetPermissionHTTPGrants(),
		MCPFilterFactory:     st.GetMCPToolFilter,
	}
	worker := &Agent{
		cfg: a.cfg, state: state, log: a.log, cacheLog: a.cacheLog, environment: a.environment,
		registry: tools.NewRegistryForEnvironment(a.cfg, a.environment),
		offer:    &toolOffer{toolset: a.activeToolset()}, hooksLoaded: true,
	}
	if runner := a.hooksFor(mode); runner != nil {
		a.hooksMu.Lock()
		copyRunner := *runner
		a.hooksMu.Unlock()
		worker.hooks = &copyRunner
	}
	local := &tools.Env{
		CWD: env.CWD, Lang: env.Lang, PermissionMode: perm, Shell: env.Shell,
		SessionID: state.ID, SessionDir: env.SessionDir, ToolCallID: env.ToolCallID,
		Background: env.Background, BackgroundEnabled: env.BackgroundEnabled,
		CommandAllowlist: slices.Clone(env.CommandAllowlist), SSHConnectTimeout: env.SSHConnectTimeout,
		HTTPAllowlist: slices.Clone(env.HTTPAllowlist), HTTPDefaultHeaders: maps.Clone(env.HTTPDefaultHeaders),
		ConfigHome: env.ConfigHome, ConfigCWD: env.ConfigCWD, WebSearch: webSearchSettings(a.cfg),
		WorkspaceIgnoreDirs: maps.Clone(env.WorkspaceIgnoreDirs), OutputLineLimits: maps.Clone(env.OutputLineLimits),
	}
	d := a.newEvalDispatch(mode, local)
	d.agent, d.detached = worker, true
	d.mcpClients = backgroundEvalClients(st)
	for name := range d.offered {
		if tool, localTool := a.registry.Get(name); localTool && (tool.Source != "" || !backgroundEvalTool(name)) {
			delete(d.offered, name)
		}
	}
	return func(ctx context.Context, code string, _ int) (string, error) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		d.cancel = cancel
		result, err := evalscript.RunWithLimits(ctx, code, d.call, evalscript.Limits{ExternalTimeout: true})
		return string(result), err
	}, nil
}

// Reload replaces the session's leases. Accept a new lease on the same
// declaration and resolved endpoint, never a different server under that name.
func backgroundEvalClients(st *session.State) func() []*mcp.Client {
	originals := st.GetMCPClients()
	return func() []*mcp.Client {
		return slices.DeleteFunc(st.GetMCPClients(), func(current *mcp.Client) bool {
			return !current.Alive() || !slices.ContainsFunc(originals, func(original *mcp.Client) bool {
				return original == current || (original.PoolKey() != "" && original.PoolKey() == current.PoolKey() &&
					original.Declared() == current.Declared() && original.Name() == current.Name())
			})
		})
	}
}

// New built-ins are not implicitly safe to run without a live turn. MCP tools
// keep the launch offer and must still pass the server's current tool filter.
func backgroundEvalTool(name string) bool {
	switch name {
	case "read", "glob", "grep", "print_tree", "websearch", "webfetch", "http_request",
		"run_command", "ssh_run_command", shell.ToolBackgroundList, shell.ToolBackgroundWait, shell.ToolBackgroundOutput:
		return true
	}
	return false
}
