package tools

import (
	"os"
	"path/filepath"

	"github.com/EvilFreelancer/coddy-agent/internal/computeruse"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	toolcanvas "github.com/EvilFreelancer/coddy-agent/internal/tools/canvas"
	toolfs "github.com/EvilFreelancer/coddy-agent/internal/tools/fs"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/preview"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/shell"
	toolssh "github.com/EvilFreelancer/coddy-agent/internal/tools/ssh"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
	toolweb "github.com/EvilFreelancer/coddy-agent/internal/tools/web"
)

// Re-export tooling types used by agent, session wiring, and tests.
type (
	Tool     = tooling.Tool
	Env      = tooling.Env
	Registry = tooling.Registry
)

// NewRegistry returns a registry with all built-in tools registered (scheduler tools omitted).
func NewRegistry() *Registry {
	return NewRegistryFor(nil)
}

// NewRegistryFor returns built-in tools plus optional scheduler tools when cfg enables scheduler.
func NewRegistryFor(cfg *config.Config) *Registry {
	return NewRegistryForEnvironment(cfg, platform.CurrentEnvironment())
}

// NewRegistryForEnvironment returns built-ins bound to the detected host environment.
func NewRegistryForEnvironment(cfg *config.Config, environment platform.Environment) *Registry {
	r := tooling.NewRegistry()
	toolfs.RegisterBuiltins(r.Register)
	r.Register(shell.RunCommandToolForShell(environment.Shell))
	r.Register(ShareFileTool())
	r.Register(WorktreeOpenTool())
	r.Register(WorktreeExitTool())
	r.Register(WorktreeListTool())
	r.Register(GitBranchListTool())
	r.Register(GitBranchCreateTool())
	if cfg == nil || cfg.Tools.Background.ResolvedEnabled() {
		r.Register(shell.BackgroundListTool())
		r.Register(shell.BackgroundOutputTool())
		r.Register(shell.BackgroundWaitTool())
		r.Register(shell.BackgroundStopTool())
		r.Register(shell.BackgroundReapTool())
		// The preview server is a background task, so it needs the pool and
		// the tools that list and stop it; the operator can still turn it off
		// alone with tools.preview_server.enable.
		if cfg == nil || cfg.Tools.PreviewServer.ResolvedEnabled() {
			preview.RegisterBuiltins(r.Register)
		}
	}
	// Publishing a preview is not a background task and does not need the
	// pool: it copies a directory into the artifact root a `coddy serve`
	// somewhere serves. It is offered only where the operator turned that
	// channel on, since there is nowhere to publish to otherwise.
	if cfg != nil && cfg.Tools.PreviewPublish.Enable {
		preview.RegisterPublishTools(r.Register)
	}
	// The canvas of the web UI: pages of the workspace as live frames.
	if cfg == nil || cfg.Tools.Canvas.ResolvedEnabled() {
		toolcanvas.RegisterBuiltins(r.Register)
	}
	python := os.Getenv("CODDY_COMPUTER_USE_PYTHON")
	desktopEnabled := filepath.IsAbs(python)
	if mode := os.Getenv("CODDY_COMPUTER_USE"); mode != "" {
		desktopEnabled = mode == "native" && computeruse.NativeAvailable
		python = ""
	}
	if desktopEnabled {
		r.Register(computerUseTool(python))
	}
	r.Register(runEvalsTool(desktopEnabled))
	r.Register(QuestionTool())
	r.Register(ConfigGetTool())
	r.Register(ConfigSetTool())
	r.Register(ConfigChangesTool())
	r.Register(ConfigCommitTool())
	r.Register(ConfigRevertTool())
	r.Register(ConfigRollbackTool())
	r.Register(PlanExitTool())
	// Compaction is a capability of the loop, so the model may reach for it
	// like any other tool; the operator turns it off with compaction.enable.
	if cfg == nil || cfg.Compaction.IsEnabled() {
		r.Register(CompactContextTool(cfg))
	}
	// Filing the session it runs in: a conversation the model renamed or
	// tagged is one the operator can find again.
	r.Register(SessionDescribeTool())
	// Keep the offer stable across a web turn and its background wakes.
	// Only an interactive turn with a search capability can execute it.
	r.Register(SessionSearchTool())
	// The session's goal is managed by its main agent, never by a child.
	r.Register(SessionGoalTool(cfg))
	// Coddy's own documentation, embedded in the binary: read-only, so
	// every mode and every child gets it.
	r.Register(DocsSearchTool())
	r.Register(DocsReadTool())
	r.Register(PlanWriteTool())
	r.Register(PlanListTool())
	r.Register(PlanReadTool())
	r.Register(todo.PlanReadTool())
	r.Register(todo.PlanReplaceTool())
	r.Register(todo.PlanArchiveTool())
	r.Register(todo.ItemAddTool())
	r.Register(todo.ItemRemoveTool())
	r.Register(todo.ItemUpdateTool())
	r.Register(todo.ItemMoveTool())
	r.Register(toolweb.WebSearchTool())
	r.Register(toolweb.WebFetchTool())
	r.Register(toolweb.HTTPRequestTool())
	r.Register(toolssh.SSHRunCommandTool())
	// Subagents: offered unless explicitly disabled; the runtime hides the tool
	// again for a child that reached subagents.max_depth.
	if cfg == nil || cfg.Subagents.ResolvedEnabled() {
		r.Register(SpawnAgentTool())
		r.Register(SubagentSteerTool())
		r.Register(SubagentPeersTool())
		r.Register(SubagentMessageTool())
	}
	// Model-driven skill auto-discovery: offered unless explicitly disabled.
	if cfg == nil || cfg.Skills.AutoDiscoveryEnabled() {
		r.Register(LoadSkillTool())
	}
	// The switch between the configured models and reasoning levels the user
	// asks the model for: offered when there is something to switch to.
	if modelSwitchOffered(cfg) {
		r.Register(SwitchModelTool(cfg))
	}
	registerSchedulerTools(r, cfg)
	registerBrowserTools(r, cfg)
	return r
}

// modelSwitchOffered reports whether switch_model has anything to switch:
// more than one configured model, or one that offers reasoning levels.
func modelSwitchOffered(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	models := cfg.ChatModels()
	if len(models) > 1 {
		return true
	}
	return len(models) == 1 && len(cfg.ReasoningChoicesFor(&models[0])) > 0
}

// ResolvePath returns an absolute filesystem path resolved against cwd.
func ResolvePath(path, cwd string) string {
	return toolfs.ResolvePath(path, cwd)
}

// ApplyOutputLimit caps a tool result to the per-tool output line ceiling carried
// by env. Re-exported so the agent can apply it to MCP calls (which bypass the
// registry). No-op when env carries no limits.
func ApplyOutputLimit(out, tool string, env *Env) string {
	return tooling.ApplyOutputLimit(out, tool, env)
}

// ApplyOutputLimitError applies the per-tool output ceiling to an error while
// preserving its original cause for errors.Is/errors.As.
func ApplyOutputLimitError(err error, tool string, env *Env) error {
	return tooling.ApplyOutputLimitError(err, tool, env)
}
