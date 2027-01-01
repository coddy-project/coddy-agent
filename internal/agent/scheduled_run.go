package agent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

// ScheduledRunSpec describes one unattended run of a scheduler job: the same
// thing a spawn_agent call starts - a task of kind agent in the pool, backed by
// a child session - with the scheduler in the parent's place. The daemon
// decides everything here (the job session it hangs under, the definition and
// its trust, the mode, the permission mode) before calling RunScheduledJob.
type ScheduledRunSpec struct {
	// JobID is the scheduler job (the basename of its *.md file).
	JobID string
	// JobWorkspace is the canonical workspace of a project job; empty for a
	// user job. The run's transcript names it so a client links back to the
	// right job.
	JobWorkspace string
	// JobSessionID is the job session the run is a child of; it is live in
	// the manager when this is called.
	JobSessionID string
	// JobSessionDir is that session's bundle directory, where the pool keeps
	// the run's task record and output log.
	JobSessionDir string
	// RunSessionID is the pre-minted id of the run session, so the caller can
	// answer with it before the run has done anything.
	RunSessionID string
	// Label is the task label and the run session's title: the job and how
	// the run started.
	Label string
	// Trigger is "cron" or "manual"; FireSlot the committed UTC minute of a
	// cron fire, zero for a manual run.
	Trigger  string
	FireSlot time.Time
	// CWD is the job's resolved working directory.
	CWD string
	// Mode is agent, plan or ask; anything else is agent.
	Mode string
	// Model overrides the run model. Empty or unavailable follows the definition, then
	// the configuration. The reasoning level is the definition's, when the
	// run's model offers it.
	Model string
	// PermissionMode is what the run may do without asking: ask, accept_edits
	// or bypass. Empty is bypass, the unattended default. A definition can
	// only narrow it.
	PermissionMode string
	// Instruction is the job body, the run's one prompt.
	Instruction string
	// TimeoutSeconds is scheduler.timeout; the pool still caps it.
	TimeoutSeconds int
	// Definition is the subagent definition the job named, already resolved
	// and trusted by the caller; nil for a general run.
	Definition *subagents.Definition
	// MCPServerNames are the configured MCP servers the trust gate admits for
	// CWD; they decide whether the run dials MCP at all under a definition.
	MCPServerNames []string
	// ChatTools binds an operator grant to this run and its progress log.
	// The tools participate in the usual mode, definition and model filters.
	ChatTools func(io.Writer) []*tools.Tool
}

type scheduledToolsKey struct{}

type scheduledTools struct {
	runID string
	tools []*tools.Tool
}

// RunScheduledJob starts one run of a scheduler job as a background task of
// its job session and returns as soon as the task is registered; the run goes
// on under the pool's supervision. The run's tool set is resolved once its MCP
// clients are up (session.SubagentSpec.ResolveTools), its permission requests
// are denied unless its mode bypasses the gate, and every exit path - creation
// failure, stop, timeout, panic, completion - retires the run session, lets go
// of its pool entries and closes its clients.
func RunScheduledJob(ctx context.Context, cfg *config.Config, rt SubagentRuntime, pool *bgtask.Pool, log *slog.Logger, spec ScheduledRunSpec) (bgtask.Snapshot, error) {
	if cfg == nil {
		return bgtask.Snapshot{}, fmt.Errorf("scheduled run: configuration is required")
	}
	if rt == nil {
		return bgtask.Snapshot{}, fmt.Errorf("scheduled run: a session manager is required")
	}
	if pool == nil {
		pool = bgtask.Default()
	}
	if log == nil {
		log = slog.Default()
	}
	jobID := strings.TrimSpace(spec.JobID)
	jobSessionID := strings.TrimSpace(spec.JobSessionID)
	runID := strings.TrimSpace(spec.RunSessionID)
	if jobID == "" || jobSessionID == "" || runID == "" {
		return bgtask.Snapshot{}, fmt.Errorf("scheduled run: job id, job session and run session are required")
	}
	if err := session.ValidateFolderSessionID(runID); err != nil {
		return bgtask.Snapshot{}, fmt.Errorf("scheduled run: %w", err)
	}

	mode := strings.ToLower(strings.TrimSpace(spec.Mode))
	if !session.IsValidMode(mode) && !session.IsExtensionMode(mode) {
		mode = string(session.ModeAgent)
	}
	perm := strings.TrimSpace(spec.PermissionMode)
	if perm == "" {
		perm = config.PermModeBypass
	}
	def := spec.Definition
	name := jobID
	role := ""
	maxTurns := 0
	var skillPolicy skills.Policy
	if def != nil {
		name = def.Name
		role = def.Role
		maxTurns = def.MaxTurns
		skillPolicy = skillPolicy.Narrow(def.Skills, def.DisallowedSkills)
		perm = subagents.NarrowPermissionMode(perm, def.PermissionMode)
	}
	if def != nil && def.Mode != "" && mode == string(session.ModeAgent) {
		// A job in agent mode takes the definition's mode; a read-only job
		// (plan, ask) keeps its own, as a read-only parent does for a spawn.
		mode = def.Mode
	}

	// The tool policy decides the set once the MCP names exist, and whether
	// MCP is dialed at all: a run under a definition that admits no tool of any
	// configured server never starts an MCP process.
	exclusions := append([]string(nil), subagentMandatoryExclusions...)
	if cfg.Subagents.EffectiveMaxDepth() <= 0 {
		exclusions = append(exclusions, tools.ToolSpawnAgent)
	}
	connectMCP := scheduledRunDialsMCP(mode, def, spec.MCPServerNames, cfg)

	model := strings.TrimSpace(spec.Model)
	var unavailableJob, unavailableDef string
	if model != "" && cfg.FindChatModel(model) == nil {
		unavailableJob, model = model, ""
		log.Warn("scheduled run: job model is unavailable", "job_id", jobID, "model", unavailableJob)
	}
	if model == "" && def != nil && def.Model != "" {
		if cfg.FindChatModel(def.Model) != nil {
			model = def.Model
		} else {
			unavailableDef = def.Model
			log.Warn("scheduled run: definition model is unavailable", "job_id", jobID, "agent", def.Name, "model", def.Model)
		}
	}
	runModel := session.ResolveModelID(cfg, model)
	// The definition's reasoning level, applied as a spawn applies it: a
	// level the run's model offers, dropped with a warning otherwise, and
	// "default" meaning the model's own. A job has no level of its own.
	reasoning := ""
	if def != nil && def.Reasoning != "" && def.Reasoning != config.ReasoningDefault {
		if containsString(cfg.ReasoningChoicesFor(cfg.FindChatModel(runModel)), def.Reasoning) {
			reasoning = def.Reasoning
		} else {
			log.Warn("scheduled run: the definition names a reasoning level its model does not offer; the default is used", "job_id", jobID, "agent", def.Name, "reasoning", def.Reasoning, "model", runModel)
		}
	}

	// The run's tool set, decided once the MCP names are known. The toolset
	// the model it runs on names (models[].toolset) applies while it runs,
	// like a spawned child's (toolsets.go); a toolset that leaves the run
	// nothing is refused here, as a definition that does is.
	registryNames := registryToolNamesForMode(cfg, mode)
	// The general search needs a web client. Only an explicit run grant
	// can offer the scoped replacement, and not every grant allows search.
	registryNames = slices.DeleteFunc(registryNames, func(name string) bool { return name == tools.ToolSessionSearch })
	runToolset := cfg.ResolveToolset(runModel, "")
	resolve := func(mcpTools []string) []string {
		all := append(append([]string(nil), registryNames...), mcpTools...)
		allowed := append([]string(nil), registryNames...)
		if (&Agent{cfg: cfg}).modeAllowsMCP(mode) {
			allowed = append(allowed, mcpTools...)
		}
		effective := subagents.EffectiveTools(all, allowed, def, exclusions)
		if len(narrowToolNamesByToolset(effective, runToolset)) == 0 {
			return nil
		}
		return effective
	}

	label := strings.TrimSpace(spec.Label)
	if label == "" {
		label = jobID
	}
	label = capRunes(label, maxTaskLabelRunes)

	pool.SetConfig(backgroundConfig(cfg))
	if dir := strings.TrimSpace(spec.JobSessionDir); dir != "" {
		pool.SetSessionDir(jobSessionID, dir)
	}

	runCtx, cancel := context.WithCancel(ctx)
	handle := &subagentHandle{cancel: cancel, done: make(chan struct{})}
	run := &subagentRun{name: name, def: def, childID: runID, prompt: spec.Instruction, parentMode: mode, handle: handle, startedAt: time.Now()}

	var finishOnce sync.Once
	finish := func() {
		finishOnce.Do(func() {
			// Work the run launched settles before its transcript is sealed,
			// its records leave the pool's memory with it, and the session
			// closes its clients: nothing of a finished run stays in memory.
			pool.StopSession(runID)
			pool.ReleaseSession(runID)
			rt.RetireSubagentSession(runID)
			cancel()
		})
	}

	taskSpec := bgtask.Spec{
		SessionID:      jobSessionID,
		Kind:           bgtask.KindAgent,
		Label:          label,
		CWD:            spec.CWD,
		TimeoutSeconds: spec.TimeoutSeconds,
		NotifyOnFinish: false,
		// An empty model follows the config; the row names the one that runs.
		Agent: &bgtask.AgentInfo{
			Name:      name,
			SessionID: runID,
			Model:     runModel,
			Reasoning: session.ResolveReasoningLevel(cfg, model, reasoning),
		},
	}
	snap, err := pool.Launch(taskSpec, func(taskID string, out io.Writer) (bgtask.Handle, error) {
		run.taskID = taskID
		if spec.ChatTools != nil && mode == string(session.ModeAgent) {
			granted := spec.ChatTools(out)
			for _, tool := range granted {
				registryNames = append(registryNames, tool.Definition.Name)
			}
			runCtx = context.WithValue(runCtx, scheduledToolsKey{}, scheduledTools{runID, granted})
		}
		// No relay: the scheduler has no parent chat to forward a prompt to,
		// so a request the gate raises under ask or accept_edits is denied.
		run.sender = newSubagentSender(out, nil)
		run.sender.onUsage = func(in, outTokens int, incomplete bool) {
			pool.SetAgentUsageStatus(jobSessionID, taskID, in, outTokens, incomplete)
		}
		_, _ = fmt.Fprintf(out, "scheduled run of job %s (%s, task %s, session %s) starting\n", jobID, spec.Trigger, taskID, runID)
		if unavailableJob != "" {
			_, _ = fmt.Fprintf(out, "job model %q is unavailable; skipping override\n", unavailableJob)
		}
		if unavailableDef != "" {
			_, _ = fmt.Fprintf(out, "definition model %q is unavailable; using the configured default\n", unavailableDef)
		}
		childSpec := session.SubagentSpec{
			ID:              runID,
			ParentSessionID: jobSessionID,
			Name:            name,
			Builtin:         def != nil && def.Builtin,
			TaskID:          taskID,
			CWD:             spec.CWD,
			Mode:            mode,
			PermissionMode:  perm,
			SelectedModelID: model,
			// Empty runs at the model's default level.
			SelectedReasoning: reasoning,
			Title:             label,
			Role:              role,
			SkillPolicy:       skillPolicy,
			Depth:             0,
			MaxTurns:          maxTurns,
			ConnectMCP:        connectMCP,
			ResolveTools:      resolve,
			Scheduler: &session.SchedulerRunMeta{
				JobID:     jobID,
				Workspace: strings.TrimSpace(spec.JobWorkspace),
				Trigger:   strings.TrimSpace(spec.Trigger),
				FireSlot:  spec.FireSlot,
			},
		}
		go executeChildRun(runCtx, rt, run, childSpec, out, finish, log, nil)
		return handle, nil
	})
	if err != nil {
		finish()
		return bgtask.Snapshot{}, err
	}
	return snap, nil
}

// scheduledRunDialsMCP reports whether a scheduled run dials the configured
// MCP servers at all: only in a mode that offers MCP tools, and under a
// definition only when it can admit a tool of one of them. The tool names are
// not known before a server is dialed, so the definition is asked about the
// server (MayAdmitServer), and the run's tool set then narrows by name.
func scheduledRunDialsMCP(mode string, def *subagents.Definition, servers []string, configs ...*config.Config) bool {
	offers := modeOffersMCP(mode)
	if len(configs) > 0 {
		offers = (&Agent{cfg: configs[0]}).modeAllowsMCP(mode)
	}
	if !offers {
		return false
	}
	if def == nil {
		return true
	}
	for _, server := range servers {
		if def.MayAdmitServer(server) {
			return true
		}
	}
	return false
}

// registryToolNamesForMode lists the built-in tools a session of the mode may
// call: every registered definition, filtered by the mode's allowlist. The
// scheduled run's tool set is intersected with it the way a spawn intersects
// with its parent's names.
func registryToolNamesForMode(cfg *config.Config, mode string) []string {
	registry := tools.NewRegistryForEnvironment(cfg, platform.CurrentEnvironment())
	if cfg != nil {
		_, _ = extensions.RegisterTools(registry, cfg.Paths.Home, nil)
	}
	agent := &Agent{cfg: cfg, registry: registry}
	defs := agent.modeToolDefinitions(mode, registry.AllToolDefinitions())
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Name)
	}
	return names
}

// lastAssistantPlainText returns the last assistant message with text, or ""
// when the transcript holds none: the report of a child run. An answer the
// output limit cut off and the model continued is several messages of the
// transcript, and the report is all of it (session.ContinuedAnswer), not the
// part after the last cut. The placement markers of shared files are for the
// web UI and stay out of it.
func lastAssistantPlainText(msgs []llm.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != llm.RoleAssistant {
			continue
		}
		if s := strings.TrimSpace(msgs[i].Content); s != "" {
			return session.StripArtifactMarkers(session.ContinuedAnswer(msgs, i))
		}
	}
	return ""
}
