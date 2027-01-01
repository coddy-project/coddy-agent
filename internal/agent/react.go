// Package agent implements the ReAct (Reasoning + Acting) loop for a session turn.
// System prompts are rendered via internal/prompts (embedded templates or prompts.dir).
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/logger"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/mention"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/statistics"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	toolcanvas "github.com/EvilFreelancer/coddy-agent/internal/tools/canvas"
	fstools "github.com/EvilFreelancer/coddy-agent/internal/tools/fs"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
	toolweb "github.com/EvilFreelancer/coddy-agent/internal/tools/web"
)

// SessionState is the interface Agent needs from a session.
// It is implemented by session.State without requiring a direct import.
type SessionState interface {
	GetID() string
	GetCWD() string
	GetMode() string
	SetMode(mode string)
	EffectiveModelID(cfg *config.Config) string
	EffectiveReasoning(cfg *config.Config) string
	// EffectiveToolset is the session's toolset choice for the next request:
	// a preset by name, "default", or "" to follow the model.
	EffectiveToolset() string
	AddMessage(msg llm.Message)
	GetMessages() []llm.Message
	InsertCompactionSummary(idx int, msg llm.Message)
	GetMCPClients() []*mcp.Client
	GetMCPToolFilter() func(server, tool string) bool
	GetSkills() []*skills.Skill
	GetAgentMemory() string
	GetPlan() []acp.PlanEntry
	SetPlan([]acp.PlanEntry)
	GetPersistedSessionDir() string
	AppendPlanDocument(plans.Document)
	DiscardedPlanSlugs() []string
	PendingPlanContext() string
	ClearPendingPlanContext()
	TakePendingImageParts() []llm.ImagePart
	GetPermissionMode() string
	// The settings the running turn works with (session/settings_state.go):
	// its own when a --once / --count override, a skill or the model's
	// switch_model set one, the session's otherwise. SettingsRevision moves
	// whenever one a model request reads changes.
	EffectiveMode() string
	EffectivePermissionMode() string
	SettingsRevision() uint64
	SetTurnSetting(setting, value string)
	TurnSetting(setting string) string
	// How the session_describe tool reaches the session's own filing
	// (session_filing.go). The writers report what they moved and do their own
	// merging, so the tool never has to read a filing it is about to write.
	ConversationTitle() string
	GetTags() []string
	ReplaceTitlePinned(title string) bool
	ReplaceTags(tags []string) (stored []string, changed bool)
	UpdateTags(add, remove []string) (stored []string, changed bool)
	IsUserCancelledTurn() bool
	// SetTurnStopNotice records why the turn stopped before its answer.
	SetTurnStopNotice(msg string)
	// TakeQueuedMessages drains the follow-ups written while this turn runs
	// (session/turn_queue.go). The loop reads them between its own steps.
	TakeQueuedMessages() []session.QueuedMessage
	// QueuedMessages is what is still waiting after that drain: a message may
	// have been written while the batch was being read in.
	QueuedMessages() []session.QueuedMessage
}

// Agent runs the ReAct loop for a single session turn.
type Agent struct {
	catalog             *turnCatalog
	cfg                 *config.Config
	state               SessionState
	server              acp.UpdateSender
	log                 *slog.Logger
	cacheLog            *slog.Logger
	registry            *tools.Registry
	environment         platform.Environment
	providerFactory     func(llm.ProviderInput) (llm.Provider, error)
	configReloader      func(context.Context) (*config.Config, []string, error)
	workspaceSwitcher   func(context.Context, string) error
	workspaceContextCWD string
	workspaceContext    turnGitWorkspace
	messageTransforms   *extensionMessageStream
	// stepAgentTools are the tool calls the agent behind an acp model ran
	// during the provider call under way (agent_tools.go); what persists that
	// call's answer keeps them.
	stepAgentTools *agentToolRows

	// subagentRuntime owns child sessions; nil when this surface cannot spawn.
	subagentRuntime SubagentRuntime
	// detachedPermissions answers a child's prompt after the parent turn that
	// spawned it has ended; nil on surfaces with nowhere to put one.
	detachedPermissions DetachedPermissionBroker
	// subagent is set when this session is itself a child run (see subagent.go).
	subagent *session.SubagentMeta
	// progress is the running turn's clock and token count (turn_progress.go).
	progress           *turnProgress
	statisticsRecorder *statistics.Recorder
	// limitWaitHeartbeat overrides how often a waiting turn re-sends its
	// countdown (tests); zero means limitWaitHeartbeat.
	limitWaitHeartbeat time.Duration
	// limitLedger is the user turn's account of time spent on usage
	// limits (limit_wait.go); Run starts a fresh one.
	limitLedger *limitWaitLedger
	// currentToolCallID is the tool call being executed, so a spawn can link
	// its task to the transcript row.
	currentToolCallID string
	// callImages are the pictures the running tool call handed the model
	// (Env.AttachImage, tool_images.go); they ride on that call's result.
	callImages            []llm.ImagePart
	transientImage        *transientToolImage
	callAgentUpdate       string
	callWallpaper         *tools.WallpaperProposal
	callDisplay           json.RawMessage
	callData              json.RawMessage
	callMutationPaths     []string
	callObservationPaths  []string
	callHasHookText       bool
	callRestoredCommandID string
	// evictionTransport is the accepted transport of the live turn.
	evictionTransport *llmTransport
	// Non-session test and embedding states keep merge feedback on their agent.
	localChainMergeFeedback chainMergeFeedback
	// offer is what the tools of the request being worked on were offered
	// for (toolsets.go): the model of the turn's transport and its row's
	// lists, made again only when the loop builds a transport for another
	// model or reloads the configuration, so a call is checked against the
	// offer that produced it and not against whatever the session switched to
	// meanwhile. Nil outside a turn, where the session's current model stands in.
	offerMu sync.RWMutex
	offer   *toolOffer

	// hooks is the operator hook runner of the current turn, built on first
	// use from the definition files (hooks.go). hookStopReason carries a
	// continue:false answered by a hook to the loop, which ends the turn.
	hooks          *hooks.Runner
	hooksMu        sync.Mutex
	hooksLoaded    bool
	hookStopReason string
	// turnHookContext is what UserPromptSubmit hooks handed over for this
	// turn's system prompt (hooks.go).
	turnHookContext string
	// firstPromptContext is one-time session enrichment carried in the
	// turn-scoped context block instead of the cached system prompt.
	firstPromptContext []string
	// turnEndAssistantText is the last non-empty answer produced by this Run.
	// Unlike a transcript index it remains valid when compaction rewrites history.
	turnEndAssistantText string
	// autoCompactSkipLogged records that this turn already logged an
	// automatic compaction with nothing to fold (compact.go).
	autoCompactSkipLogged bool
	// inTurnFoldSpent records that an automatic fold of this turn's steps left
	// the request over the threshold, so the turn makes no more of them
	// (maybeAutoCompact): each would be a summarizer call per step.
	inTurnFoldSpent bool
	// evictionForced is set once the provider refused a request of this turn as
	// larger than its window: from then on result eviction projects the history
	// whatever start_percent says. The gate exists to keep the provider's prompt
	// cache, and a provider that refused the request has no use for a cache of
	// something it will not read. The Agent lives for one turn, so it needs no
	// reset (result_eviction.go, react.go).
	evictionForced bool
	// clock is the wall clock the turn context block reads; nil means
	// time.Now. Tests that assert on a rendered timestamp set it.
	clock func() time.Time
	// docKeys are the keys of the documents the system prompt this turn froze
	// carries (documentKeys, rules_prompt.go).
	docKeysMu sync.Mutex
	docKeys   map[string]bool
}

// NewAgent creates an Agent for a prompt turn.
func NewAgent(cfg *config.Config, state SessionState, server acp.UpdateSender, log *slog.Logger) *Agent {
	if log == nil {
		log = slog.Default()
	}
	environment := platform.CurrentEnvironment()
	a := &Agent{
		cfg:    cfg,
		state:  state,
		server: server,
		// Tagged here rather than at every call site, so logger.levels can
		// name "agent" whichever entrypoint built the loop.
		log:             logger.Component(log, logger.ComponentAgent),
		cacheLog:        logger.Component(log, logger.ComponentAgentCodexCache),
		registry:        tools.NewRegistryForEnvironment(cfg, environment),
		environment:     environment,
		providerFactory: llm.NewProvider,
	}
	a.registerExtensionTools()
	if st := sessionStatePtr(state); st != nil {
		a.subagent = st.Subagent()
	}
	// The system memory child gets its tools here, in its own registry;
	// nothing else ever sees them.
	a.registerMemoryChildTools()
	return a
}

// SetProviderFactory replaces the LLM provider factory used by subsequent turns.
func (a *Agent) SetProviderFactory(mk func(llm.ProviderInput) (llm.Provider, error)) {
	if a == nil || mk == nil {
		return
	}
	a.providerFactory = mk
}

// SetConfigReloader wires config_commit and config_rollback to the process/session runtime owner.
// reload returns the configuration it installed, process overrides included: the
// rest of the turn runs on it rather than on config.yaml as written.
func (a *Agent) SetConfigReloader(reload func(context.Context) (*config.Config, []string, error)) {
	if a == nil {
		return
	}
	a.configReloader = reload
}

// SetWorkspaceSwitcher connects worktree_open, worktree_exit and /worktree to the session manager's
// workspace reload path. Child sessions cannot move their inherited workspace.
func (a *Agent) SetWorkspaceSwitcher(switchTo func(context.Context, string) error) {
	if a != nil {
		a.workspaceSwitcher = switchTo
	}
}

// workspaceSessions is what a runtime that keeps the live sessions (the
// session manager) answers about who else works in a folder.
type workspaceSessions interface {
	SessionsInWorkspace(dir, self string) []string
}

func (a *Agent) wireWorkspaceTool(env *tools.Env) {
	env.LoadProjectSkill = a.loadProjectSkill
	if a.workspaceSwitcher == nil || a.subagent != nil {
		return
	}
	// The runtime that owns child sessions is the session manager on every
	// surface that wires the switcher; it knows the other live sessions.
	if rt, ok := a.subagentRuntime.(workspaceSessions); ok {
		self := a.state.GetID()
		env.SessionsInWorkspace = func(dir string) []string { return rt.SessionsInWorkspace(dir, self) }
	}
	env.SwitchWorkspace = func(ctx context.Context, dir string) error {
		if err := a.workspaceSwitcher(ctx, dir); err != nil {
			return err
		}
		a.resetHooks()
		a.workspaceContextCWD = ""
		return nil
	}
}

// Run executes the ReAct loop and returns the stop reason.
func (a *Agent) Run(ctx context.Context, prompt []acp.ContentBlock) (turnStop string, turnErr error) {
	ctx = toolcanvas.WithEditTurn(ctx)
	a.startCatalog(ctx)
	defer func() { a.catalog = nil }()
	imageGeneration := llm.ImageGenerationEnabled(ctx)
	if scoped, ok := a.state.(interface{ GetTurnImageGeneration() bool }); ok {
		imageGeneration = imageGeneration || scoped.GetTurnImageGeneration()
	}

	ctx = llm.WithoutImageGeneration(ctx)

	ctx, finishStatistics := a.beginStatistics(ctx)
	defer finishStatistics()
	mode := a.state.EffectiveMode()
	stream, err := newExtensionMessageStream(ctx, a.extensionHome(), a.state.GetID(), a.state.GetCWD(), mode, a.server, a.log)
	if err != nil && a.log != nil {
		a.log.Warn("extension streaming transformers are unavailable", "error", err)
	}
	a.messageTransforms = stream
	defer func() {
		if stream != nil {
			_ = stream.Close(context.Background())
		}
		a.messageTransforms = nil
		// The turn's extension events dispatch on their own goroutines; wait
		// them out before the turn reports done, so no store access (and no
		// event.notify call) outlives the work that produced the event.
		extensions.EventBusForHome(a.extensionHome()).WaitDispatch()
	}()
	a.publishExtensionEvent("turn.started", map[string]any{"session_id": a.state.GetID(), "mode": mode})
	defer func() {
		a.publishExtensionEvent("turn.ended", map[string]any{"session_id": a.state.GetID(), "stop_reason": turnStop, "error": turnErr != nil})
		if turnStop == string(acp.StopReasonCancelled) {
			a.publishExtensionEvent("turn.cancelled", map[string]any{"session_id": a.state.GetID()})
		}
	}()
	// Hook definitions are re-read for every turn.
	a.resetHooks()
	hasTurnEnd := a.hooksFor(mode) != nil && a.hooksFor(mode).HasHandlers(hooks.EventTurnEnd)
	a.turnEndAssistantText = ""
	// TurnEnd: the turn is over and the agent waits for the user's next
	// message - the notification source ("the agent is done"). Registered
	// early so it fires on every way out of the turn. Without a handler there
	// is no reason to copy the transcript at either boundary.
	defer func() {
		if hasTurnEnd {
			a.runTurnEndHooks(context.WithoutCancel(ctx), mode, turnStop, a.turnEndAssistantText)
		}
	}()
	// A new user turn starts its account of time spent on usage limits
	// (limit_wait.go); the built-ins below never touch it.
	a.limitLedger = &limitWaitLedger{}
	a.hookStopReason = ""
	a.turnHookContext = ""
	a.firstPromptContext = nil

	// Build the user message from prompt content blocks.
	userText := contentBlocksToText(prompt)
	a.publishExtensionEvent("message.user_received", map[string]any{"session_id": a.state.GetID(), "bytes": len(userText)})

	cacheTurnKind := llm.RequestTurnAuxiliary
	if a.subagent == nil {
		cacheTurnKind = llm.RequestTurnUser
	}
	if queued, batch := session.TakeQueuedPromptBatch(ctx, a.state.GetID()); batch {
		if !session.BeginQueuedPromptRead(ctx, a.state.GetID()) {
			return string(acp.StopReasonCancelled), nil
		}
		a.statisticsRecorder.ResetRequests()
		a.appendQueuedMessages(nil, queued)
	} else {
		// The built-in /compact, /plugin, /export and /worktree commands are operator input:
		// they run deterministically, outside the tool set and the permission
		// gate. A child's prompt is written by the parent model, so for a subagent
		// the same text is an ordinary task and never reaches the built-ins. They
		// read what the operator typed, never the attachments that came with it:
		// data piped into a one-shot run is not a /export target or /plugin
		// arguments.
		if a.subagent == nil {
			typed := typedText(prompt)
			// The built-in /compact command compacts history instead of running the
			// ReAct loop. The command text is persisted (so it shows in the transcript
			// like any other message) by runCompactCommand itself.
			if args, ok := parseCompactCommand(typed); ok {
				return a.runCompactCommand(ctx, args, userText)
			}
			// The built-in /plugin command manages skill plugins and marketplaces
			// deterministically, without an LLM turn; the command text is persisted too.
			if args, ok := parsePluginCommand(typed); ok {
				return a.runPluginCommand(ctx, args, userText)
			}
			// The built-in /export command writes the transcript to a file in the
			// workspace; the command text is persisted after the export is built.
			if args, ok := parseExportCommand(typed); ok {
				return a.runExportCommand(ctx, args, userText)
			}
			// The built-in /worktree command moves the chat between the main
			// checkout and a worktree, as worktree_open and worktree_exit do.
			if c, ok := parseWorktreeCommand(typed); ok {
				return a.runWorktreeCommand(ctx, c, userText)
			}
			if handled, stop, err := a.runExtensionCommand(ctx, typed, userText); handled {
				return stop, err
			}
		}
		// The bodies of the skills the prompt invokes as /name, and the rules its
		// mentioned paths activate, ride in this message (mentions.go), never in
		// the system prompt and never added per request.
		for _, inv := range invokedSkills(typedText(prompt), a.state.GetSkills()) {
			statistics.RecordSkill(ctx, inv.name)
			a.applySkillSettings(ctx, inv.name, inv.skill)
		}
		if extra := invokedSkillBlocks(typedText(prompt), a.state.GetSkills(), a.managedSkillsDir()); len(extra) > 0 {
			prompt = append(append([]acp.ContentBlock(nil), prompt...), extra...)
			userText = contentBlocksToText(prompt)
		}
		if withRules := a.attachActivatedRules(prompt); len(withRules) != len(prompt) {
			prompt = withRules
			userText = contentBlocksToText(prompt)
		}
		// UserPromptSubmit hooks see the prompt before it becomes a message: a
		// rejected prompt is never added, and the turn ends with the reason. The
		// attachments that came with it are dropped too, so they do not leak into
		// the next prompt.
		if reason, rejected := a.runUserPromptHooks(ctx, mode, userText); rejected {
			a.state.TakePendingImageParts()
			return string(acp.StopReasonRefused), fmt.Errorf("prompt rejected by hook: %s", reason)
		}
		imageParts := a.state.TakePendingImageParts()
		messageContent := userText
		if note := filePathsNote(imageParts); note != "" {
			messageContent = userText + "\n\n" + note
		}
		// A turn finished background tasks started opens with the wake. The pool
		// marks the tasks that woke the agent first, so a surface that reads its
		// task list again on the wake finds the mark; the clients hear the wake
		// before the message is persisted, like every frame a message describes;
		// and the message keeps the marker, so no surface shows the instruction
		// as something the operator typed, after a reload either.
		wake := a.takeTurnWake()
		if wake != nil {
			statistics.Background(ctx)
			a.markWokeTasks(wake)
			_ = a.server.SendSessionUpdate(a.state.GetID(), session.BackgroundWakeUpdate(wake))
		}
		// A goal turn the supervisor started opens with its marker the same way:
		// the clients show a one-line row, never the instruction text.
		goalTurn := a.takeTurnGoal()
		if goalTurn != nil && goalTurn.Kind != acp.GoalTurnKickoff && goalTurn.Kind != acp.GoalTurnResume {
			cacheTurnKind = llm.RequestTurnAuxiliary
		} else if wake != nil && cacheTurnKind == llm.RequestTurnUser {
			cacheTurnKind = llm.RequestTurnBackgroundWake
		}
		if goalTurn != nil && goalTurn.Kind != acp.GoalTurnKickoff {
			statistics.Background(ctx)
		}
		if goalTurn != nil {
			_ = a.server.SendSessionUpdate(a.state.GetID(), session.GoalTurnUpdate(goalTurn))
		}
		// A prompt the turn boundary started from the queue was typed into no
		// client's view of this run, unlike an ordinary prompt, which its surface
		// shows the moment it is sent. It is announced the way a steer read is
		// (message_queue.go), before it is persisted, so a live transcript shows
		// the operator's message above the answer to it.
		if !session.BeginQueuedPromptRead(ctx, a.state.GetID()) {
			return string(acp.StopReasonCancelled), nil
		}
		if wake == nil && goalTurn == nil && session.PromptEcho(ctx, a.state.GetID()) {
			_ = a.server.SendSessionUpdate(a.state.GetID(), acp.MessageChunkUpdate{
				SessionUpdate: acp.UpdateTypeUserMessageChunk,
				Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: messageContent},
				// The id this message takes in the history, so the chunks a
				// client receives of it group as one message rather than
				// running into the answer below.
				MessageID: acp.MessageID(len(a.state.GetMessages())),
			})
		}
		a.state.AddMessage(llm.Message{
			Role:           llm.RoleUser,
			Content:        messageContent,
			ImageParts:     imageParts,
			CreatedAt:      time.Now().UTC().Format(time.RFC3339),
			BackgroundWake: wake,
			GoalTurn:       goalTurn,
		})
	}
	var cacheDiag *llm.CodexCacheDiagnostics
	if st := sessionStatePtr(a.state); st != nil && cacheTurnKind != llm.RequestTurnAuxiliary {
		cacheDiag = llm.BeginCodexCacheTurn(ctx, a.cacheLog, st.RuntimeID(), cacheTurnKind)
		defer func() {
			cancelled := ctx.Err() != nil || turnStop == string(acp.StopReasonCancelled)
			if !llm.NoteRequestRunResult(ctx, cancelled, turnErr != nil) {
				cacheDiag.EndTurn(cancelled, turnErr != nil)
			}
		}()
	} else {
		cacheDiag = llm.NewCodexCacheDiagnostics(ctx, a.cacheLog)
	}
	a.setHookTurn(session.CountUserTurns(a.state.GetMessages()))
	// The turn's clock is announced before anything slow happens - the memory
	// run below, the first model call - so a surface counts from the start.
	a.beginTurnProgress()
	defer a.endTurnProgress()

	// Collect context files from the prompt for skill filtering.
	contextFiles := extractContextFiles(prompt)

	// Load skills applicable to this context.
	activeSkills := FilterSkillsForContext(a.state.GetSkills(), contextFiles)

	// Get or create LLM provider.
	transport, err := a.getProvider(mode)
	if err != nil {
		return string(acp.StopReasonRefused), fmt.Errorf("no LLM configured: %w", err)
	}
	// The tools of every request of this turn are offered for the model of the
	// transport built here, until the loop builds one for another model: a call
	// is checked against that offer (toolsets.go).
	a.setToolOffer(transport)
	a.evictionTransport = &transport
	defer func() { a.evictionTransport = nil }()
	defer a.setToolOffer(llmTransport{})
	toolDefs := a.currentToolDefinitions(mode)

	// Restore existing plan via session/update if one was set by coddy todo tools in a previous turn.
	if existing := a.state.GetPlan(); len(existing) > 0 {
		if err := a.sendPlan(a.state.GetID(), existing); err != nil {
			a.log.Warn("failed to restore plan", "error", err)
		}
	}

	// Build the full message list starting with the system prompt. It is
	// rendered once here and then frozen for the whole turn so the provider's
	// prefix cache keeps the conversation behind it (buildSystemPromptParts).
	sys := a.buildSystemPromptParts(mode, activeSkills, toolDefs)
	messages := a.buildTurnMessages(sys)
	// The hand-off belongs to this turn and to its continuation after a
	// permission prompt, and to nothing after that.
	defer a.releasePlanContext()

	maxTurns := a.turnCap()

	sd := strings.TrimSpace(a.state.GetPersistedSessionDir())

	toolEnv := &tools.Env{
		CWD:              a.state.GetCWD(),
		PermissionMode:   effectivePermMode(a.state, a.cfg),
		CommandAllowlist: a.cfg.Tools.CommandAllowlist,
		SessionID:        a.state.GetID(),
		SessionDir:       sd,
		ArchiveActiveMarkdown: func() error {
			if sd == "" {
				return nil
			}
			return session.ArchiveActiveTodo(sd)
		},
		WriteArchivedPlanMarkdown: func(md string) (string, error) {
			if sd == "" {
				return "", nil
			}
			return session.WritePlanArchivedMarkdown(sd, md)
		},
		Sender:  a.server,
		GetPlan: a.state.GetPlan,
		SetPlan: a.state.SetPlan,
		SetSessionMode: func(mode string) error {
			a.state.SetMode(strings.TrimSpace(mode))
			return nil
		},
		CompactSession: a.compactFromTool,
		FileSession: func(upd tooling.SessionFilingUpdate) (tooling.SessionFilingResult, error) {
			return applySessionFiling(a.state, upd)
		},
		PersistPlanDocument: func(doc plans.Document) {
			a.state.AppendPlanDocument(doc)
		},
		SSHConnectTimeout:   a.cfg.Tools.SSHConnectTimeout,
		LoadSkillBody:       a.loadSkillBody,
		ConfigPath:          a.cfg.Paths.ConfigPath,
		ConfigHome:          a.cfg.Paths.Home,
		ConfigCWD:           a.cfg.Paths.CWD,
		WorkspaceIgnoreDirs: extensions.WorkspaceIgnoreDirs(a.extensionHome()),
		OutputLineLimits:    a.cfg.Tools.OutputLimits.AsMap(),
		Background:          a.backgroundPool(sd),
		BackgroundEnabled:   a.cfg.Tools.Background.ResolvedEnabled(),
		WebSearch:           webSearchSettings(a.cfg),
		PreviewServer:       previewServerSettings(a.cfg),
		PreviewPublish:      previewPublishSettings(a.cfg),
		CanvasProjectTrust:  a.cfg.Tools.Canvas.ResolvedProjectTrust(),
		AttachImage:         a.attachToolImage,
		GeneratedWallpaper:  a.generatedWallpaper,
		ProposeWallpaper:    func(p tools.WallpaperProposal) { a.callWallpaper = &p },
		AttachResultDisplay: a.attachToolDisplay,
		PublishFileEdit:     a.publishFileEdit,
		ImageRefusal:        a.toolImageRefusal,
	}
	httpRequestEnv(toolEnv, a.cfg)
	a.wireWorkspaceTool(toolEnv)
	a.wireDesktop(toolEnv)
	defer func() { a.transientImage = nil }()
	// The model's own model switch; a subagent runs on what its parent chose.
	if a.subagent == nil && a.settings() != nil {
		toolEnv.SwitchModel = a.switchModel
	}
	if a.subagent == nil {
		toolEnv.ControlGoal = a.controlGoal
	}
	if a.configReloader != nil {
		toolEnv.ReloadConfig = func(ctx context.Context) ([]string, error) {
			next, warnings, err := a.configReloader(ctx)
			if err != nil {
				return warnings, err
			}
			a.cfg = next
			a.registry = tools.NewRegistryForEnvironment(next, a.environment)
			a.registerExtensionTools()
			return warnings, nil
		}
	}
	toolEnv.SendDesignPlanUpdate = func(doc plans.Document) {
		tools.SendDesignPlanUpdate(toolEnv, doc)
	}
	a.applySubagentEnv(toolEnv, mode)

	stop, err := a.runReActLoop(ctx, mode, sys, messages, toolDefs, transport, toolEnv, sd, userText, contextFiles, activeSkills, maxTurns, imageGeneration, cacheDiag)
	a.noteStopReason(stop, err, maxTurns)
	return stop, err
}

// releasePlanContext hands back the design plan hand-off once the turn that ran
// the plan is really over.
//
// A turn stopped on a permission prompt is not over: the user answers it later,
// possibly in another process, and ResumeAfterPermission renders this turn's
// system prompt again. So the gate left in the bundle is what decides - while
// one is held, the hand-off stays where the continuation can find it.
//
// A process that dies mid-turn with no gate held leaves the record behind, and
// the next turn of that session carries the plan text once more before
// releasing it. That is the right way round: the plan was not finished, and
// one extra turn of context costs less than dropping it.
func (a *Agent) releasePlanContext() {
	if sd := strings.TrimSpace(a.state.GetPersistedSessionDir()); sd != "" && session.PendingPermissionHeld(sd) {
		return
	}
	a.state.ClearPendingPlanContext()
}

// maxEmptyAssistantContinuations bounds how many times the ReAct loop re-prompts a model
// that ended a turn with no visible answer and no tool call (only reasoning, or nothing).
// It guards against dead-ending the conversation on a thinking-only bubble — seen with
// gpt-oss / harmony endpoints that leak a tool call into the reasoning channel — while
// preventing an unbounded empty-turn loop.
const maxEmptyAssistantContinuations = 2

// turnCap is how many ReAct steps this turn may take: agent.max_turns, for a
// subagent the definition's max_turns, then subagents.max_turns, then
// agent.max_turns. None of them set (the default) is no step limit, which the
// loop counts as math.MaxInt.
func (a *Agent) turnCap() int {
	limit := a.cfg.Agent.MaxTurns
	if a.subagent != nil {
		limit = a.cfg.Subagents.EffectiveMaxTurns(a.cfg.Agent.MaxTurns)
		if a.subagent.MaxTurns > 0 {
			limit = a.subagent.MaxTurns
		}
	}
	if limit <= 0 {
		return math.MaxInt
	}
	return limit
}

// noteStopReason records, for the session manager, why a turn that ended
// without error hit its step limit (issue #255), naming the key that set it.
func (a *Agent) noteStopReason(stop string, err error, maxTurns int) {
	if err != nil {
		return
	}
	switch stop {
	case string(acp.StopReasonMaxTurns):
		if a.subagent != nil {
			// A child's transcript takes no prompt: the way on is a higher
			// limit or a new run, not a message.
			key := "agent.max_turns"
			switch {
			case a.subagent.MaxTurns > 0:
				key = "the max_turns of the subagent definition"
			case a.cfg.Subagents.MaxTurns > 0:
				key = "subagents.max_turns"
			}
			a.state.SetTurnStopNotice(fmt.Sprintf(
				"The subagent stopped after %d steps, the step limit set by %s. Its report may be incomplete: raise the limit or run it again.",
				maxTurns, key))
			return
		}
		a.state.SetTurnStopNotice(fmt.Sprintf(
			"Stopped after %d steps, the step limit set by agent.max_turns. The task may be unfinished: send a message to let the agent continue, or raise the limit.",
			maxTurns))
	}
}

// outputLimitNotice words the stop notice of a turn the model's output limit
// ended. A subagent's transcript takes no message, so its notice points at the
// limit or a new run instead of "send a message".
func (a *Agent) outputLimitNotice(maxTokens int) string {
	limit := "max_tokens"
	if maxTokens > 0 {
		limit += fmt.Sprintf(": %d", maxTokens)
	}
	if a.subagent != nil {
		return "The subagent's answer was cut off at the model's output limit (" + limit + "). Its report may be incomplete: raise the model's max_tokens or run it again."
	}
	return "The answer was cut off at the model's output limit (" + limit + "). Send a message to let the agent continue, or raise the model's max_tokens."
}

// maxProviderRecoveries bounds how many consecutive calls of one turn a
// failing provider lane may cost before the turn ends with the provider's
// error: the breaker opens after this many (issue #246).
const maxProviderRecoveries = 2

// maxUnattendedProviderRecoveries is the same bound for a run nobody reads
// while it works: a subagent a parent delegated to, a scheduled job. After two
// failed calls a person reading an interactive turn decides what to do next;
// a child has nobody to type "continue", and when its turn ends the task
// fails with the work it did so far (issue #389). So it waits out a longer
// outage: with the default agent.llm_retry_base_ms the pauses run 5 s, 20 s,
// 80 s, then 2 min twice, about six minutes in all. The run's hard timeout
// still cuts a pause short, and each recovery takes one of its turns.
const maxUnattendedProviderRecoveries = 5

// providerRecoveryBudget is how many consecutive failed calls of its provider
// this turn rides out. A child the runtime shapes (Kind is set) keeps the
// interactive budget: a memory run answers to the turn that delegated to it,
// so it rides out the same two failures an interactive turn does.
func (a *Agent) providerRecoveryBudget() int {
	if a.subagent != nil && a.subagent.Kind == "" {
		return maxUnattendedProviderRecoveries
	}
	return maxProviderRecoveries
}

// providerRecoveryObserver is a sender that shows, as it happens, that the
// turn lost its provider and runs the step again after a pause: a child's
// task log says the run is reconnecting instead of going quiet for minutes.
type providerRecoveryObserver interface {
	ProviderRecovery(err error, delay time.Duration, attempt, budget int)
}

// providerRecoveryNudge asks the model to finish an answer a provider failure
// cut off. It is added to the LLM-facing messages only, after the partial
// answer the transcript keeps.
const providerRecoveryNudge = "Your previous response was cut off by a provider error before it finished. Continue exactly where it stopped, without repeating what you already wrote."

// maxProviderRecoveryDelay caps the pause before a recovery, a Retry-After
// the provider named included.
const maxProviderRecoveryDelay = 2 * time.Minute

// providerRecoveryDelay is the pause before the n-th (1-based) recovery: five
// times agent.llm_retry_base_ms, quadrupled on each further one (5 s, then
// 20 s by default) - longer than the resilient wrapper's own ladder, which
// already gave up - or the pause the provider asked for when that is longer.
func providerRecoveryDelay(baseMS, n int, err error) time.Duration {
	base := time.Duration(baseMS) * time.Millisecond
	if base <= 0 {
		base = config.AgentDefaultLLMRetryBaseMS * time.Millisecond
	}
	delay := 5 * base
	for i := 1; i < n; i++ {
		delay *= 4
	}
	if d, ok := llm.UpstreamRetryAfter(err); ok && d > delay {
		delay = d
	}
	return min(delay, maxProviderRecoveryDelay)
}

// maxSettingsRetakes bounds how many times one step is taken again from its
// top because a model switch landed between the transport check and the
// request.
const maxSettingsRetakes = 3

// keepInterruptedAnswer adds to the transcript the part of an answer a
// provider failure cut off: the text the user watched stream in and its
// reasoning, without tool calls, which never finished, under the model that
// wrote it. It reports whether any answer text was kept, which is what the
// model is then asked to continue. messageID is the id the step streamed the
// text under (see addAssistantMessage).
func (a *Agent) keepInterruptedAnswer(model, text, reasoning string, clockStart, clockEnd time.Time, messageID string) bool {
	reasonTrim := strings.TrimSpace(reasoning)
	agentTools := a.agentToolsOfStep()
	if strings.TrimSpace(text) == "" && reasonTrim == "" && len(agentTools) == 0 {
		return false
	}
	var reasoningMs int64
	if reasonTrim != "" && !clockStart.IsZero() {
		end := clockEnd
		if end.IsZero() {
			end = time.Now()
		}
		reasoningMs = max(end.Sub(clockStart), 0).Milliseconds()
	}
	a.addAssistantMessage(llm.Message{
		Role:                llm.RoleAssistant,
		Content:             text,
		Reasoning:           reasonTrim,
		ReasoningDurationMs: reasoningMs,
		// An answer of its own the failure cut off is not Truncated: the
		// provider ended the stream wherever the failure hit it, and the step
		// run again starts its answer over as often as it goes on from the last
		// character, so the history joins the two with a blank line
		// (joinAnswers). A part of a continued answer is another matter: the
		// step was asked to go on exactly where a text the output limit cut off
		// stopped, the step run again is asked to go on from this part, and
		// every reader of the answer has to walk through it to the start
		// (session.ContinuedAnswer), so it stays one text with them.
		Truncated:  strings.TrimSpace(text) != "" && session.FollowsTruncated(a.state.GetMessages()),
		Model:      model,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		AgentTools: agentTools,
	}, messageID)
	a.refreshConversationContextUsage(true)
	return strings.TrimSpace(text) != ""
}

// keptAnswerOf is the answer keepInterruptedAnswer added at the end of stored,
// as the request that runs the step again carries it: without the placement
// markers of shared files, which are for the web UI only, and with the
// whitespace it starts with when it goes on from a truncated text.
func keptAnswerOf(stored []llm.Message) llm.Message {
	n := len(stored)
	answer := stored[n-1]
	answer.Content = session.StripAssistantContent(answer.Content, session.FollowsTruncated(stored[:n-1]), answer.Truncated)
	return answer
}

// maxEmptyAssistantReissues bounds how many times an empty turn is answered by
// replaying the identical request before the model is talked to in words. One
// model name at a proxy is usually a group of interchangeable deployments, and
// a member that returns reasoning with neither text nor a tool call fails that
// way per attempt: the replay lands on another member and comes back with the
// tool call the first one lost. Only after that is the model itself nudged,
// which is the recovery that helps when the model, not the lane, is at fault.
const maxEmptyAssistantReissues = 1

// maxFirstTokenRetries bounds how many times a streamed call the first-token
// guard cut with nothing produced is re-issued before the turn gives up. Same
// reasoning as maxEmptyAssistantReissues, and safe by construction: the cut
// call emitted no chunk to the client and appended no message, so the replay
// cannot show or store anything twice.
const maxFirstTokenRetries = 1

// emptyAssistantContinuationNudge is injected into the LLM-facing message slice (never
// persisted to the transcript) to prompt the model to produce its answer or a tool call
// after an empty turn.
const emptyAssistantContinuationNudge = "Your previous message had no answer text and no tool call. Continue now: call the appropriate tool to act, or write your reply to the user."

// maxOutputLimitRecoveries bounds how many steps in a row the model's output
// limit (finish_reason "length", stop reason "max_tokens") may cut off before
// the turn ends on it instead of asking again. A model with a small max_tokens
// can spend a whole step on reasoning, stop in the middle of its answer, or run
// out of room inside a tool call, and a replay of that request would hit the
// same cap, so the recovery goes straight to words: a short message at the end
// of the history (output_limit.go has the three kinds of cut and what each is
// answered with). Like the other recoveries it takes a slot of
// agent.llm_retry_max and a ReAct iteration. The count is of consecutive cut
// steps: a step that is not cut off starts it afresh, and so does a follow-up;
// a cut step that also ran calls written whole before the cut one does not,
// those calls being progress for the allowance but the step still being cut off.
const maxOutputLimitRecoveries = 2

// outputLimitNudge is injected into the LLM-facing message slice only (never
// persisted to the transcript) after a step the output limit cut off before it
// produced anything usable.
const outputLimitNudge = "Your previous step hit the output limit (max_tokens) before it produced an answer or a tool call, so nothing from it was kept. Keep your reasoning short and act now: call the appropriate tool, or write your reply to the user. If the task needs a large file write or edit, split it into several smaller tool calls."

// emptyRecoveryProjection removes unanswered assistant messages only from the
// request, retaining their signed reasoning in session history. A rebuild after
// compaction restores that entire tail, so remove all of it and restore the
// local-only nudges the recovery has already earned.
func emptyRecoveryProjection(messages []llm.Message, nudges ...string) []llm.Message {
	for len(messages) > 0 {
		last := messages[len(messages)-1]
		if last.Role != llm.RoleAssistant || strings.TrimSpace(last.Content) != "" || len(last.ToolCalls) != 0 {
			break
		}
		messages = messages[:len(messages)-1]
	}
	for _, nudge := range nudges {
		// LLM-facing only, never persisted: marked so a provider that keeps
		// the conversation on its side does not remember having sent it.
		messages = append(messages, llm.Message{Role: llm.RoleUser, Content: nudge, Ephemeral: true})
	}
	return messages
}

// restoreRecoveries puts back, on a history rebuilt from the transcript after a
// compaction, what the recoveries in progress had done to the working slice:
// the steps that came back empty are left out of its end, and the local-only
// messages that stood there follow it. Without that the history would end on
// the very step the model was asked to redo, with the message gone. standing is
// the list the loop keeps of those messages (see runReActLoop): every recovery
// appends the message it sent, in the words it was sent in, and a step that
// leaves text or a tool call in the history clears it, since what was sent
// before such a step was answered by it and does not stand at the end anymore.
// A provider failure rebuilds nothing: the step runs again as the request that
// failed.
func restoreRecoveries(msgs []llm.Message, standing []string) []llm.Message {
	return emptyRecoveryProjection(msgs, standing...)
}

// Loop-guard nudges are injected into the LLM-facing message slice only (never
// persisted to the transcript), the same way emptyAssistantContinuationNudge is.
// The repeated passage itself is stripped from the assistant message before the
// replay, so the nudge does not carry the loop straight back into the model.
const (
	streamLoopNudge = "Your previous response was cut off because it degenerated into repeating the same passage over and over. Do not continue that text. Decide what is actually left to do, then either call the appropriate tool or write a short, concrete reply to the user."

	reasoningLoopNudge = "Your previous turn was cut off because your reasoning kept repeating the same thought without reaching a conclusion. Stop deliberating and act: call the appropriate tool, or write your reply to the user now."

	// toolLoopNudge is the result of a repeated call the guard did not execute.
	// The goal risk gate reads it as a call that never ran, so the text lives
	// with the other refusal results in the session package.
	toolLoopNudge = session.ToolResultLoopGuardNudge

	toolLoopSkippedResult = session.ToolResultNotExecutedPrefix + "the loop guard stopped this turn after repeated identical tool calls"

	// toolCallInterruptedResult is stable because it is both persisted as the
	// tool result and sent to the model on a later request. Do not add a clock
	// or other per-run detail here: the same interrupted transcript must repair
	// to the same request every time.
	toolCallInterruptedResult = session.ToolResultNotExecutedPrefix + "the turn was interrupted before this tool call ran"

	permissionBatchSkippedResult = session.ToolResultNotExecutedPrefix + "permission was resolved for another tool call in this batch"

	// permissionDeniedByUser is what a tool call gets when the gate was
	// answered with a refusal. It is matched verbatim elsewhere (the
	// context-eviction pass reads it as "this write never happened"), so it
	// stays a constant rather than a literal repeated per call site; the
	// supervisor's rules read it too (session.ToolResultDeniedByUser).
	permissionDeniedByUser = session.ToolResultDeniedByUser

	// permissionNotGrantedPrefix opens the refusals nobody actually answered -
	// a detached subagent's prompt that reached no client, say. The model must
	// not read those as a user saying no, and the eviction pass must still
	// treat the write as not done, so both share this prefix.
	permissionNotGrantedPrefix = session.ToolResultNotGrantedPrefix
)

// permissionDeniedResult renders a refused gate for the model, naming the
// reason when the refusal came from something other than a user's answer.
func permissionDeniedResult(res *acp.PermissionResult) string {
	if res != nil {
		if reason := strings.TrimSpace(res.Reason); reason != "" {
			return permissionNotGrantedPrefix + reason
		}
	}
	return permissionDeniedByUser
}

// loopAbortChannel names the streamed channel that degenerated into a loop.
type loopAbortChannel int

const (
	loopAbortNone loopAbortChannel = iota
	loopAbortText
	loopAbortReasoning
)

func (a *Agent) runReActLoop(
	ctx context.Context,
	mode string,
	sys *systemPromptBuild,
	messages []llm.Message,
	toolDefs []llm.ToolDefinition,
	transport llmTransport,
	toolEnv *tools.Env,
	sd, userText string,
	contextFiles []string,
	activeSkills []*skills.Skill,
	maxTurns int,
	imageGeneration bool,
	cacheDiag *llm.CodexCacheDiagnostics,
) (string, error) {
	runID := reactRunSequence.Add(1)
	previousEvictionTransport := a.evictionTransport
	a.evictionTransport = &transport
	defer func() { a.evictionTransport = previousEvictionTransport }()
	cacheRoute := 0
	// What the last provider answer of this turn reported about its own cost,
	// which is what says whether a side call over the same context would be
	// read back from the provider's cache (session.PromptSuggestionUsage).
	var lastUsage session.PromptSuggestionUsage
	nativeImagesTurn := imageGeneration
	var appendOnlyRuntimeTurn bool
	var lastProjection llm.ResponsesProjection
	var lastAuxiliary session.AuxiliaryProvenance
	lastTransport := transport
	clock := persistentClock{start: a.turnClock(sys)}
	appendOnlyClock := clock.start.Format(time.RFC3339)
	var emptyFollowups int
	thresholdRetriedTurn := -1
	var thresholdExternal [][]string
	var thresholdResume int
	var thresholdRoute string
	var thresholdFirstTokenSpent time.Duration
	// An automatic fold (including a vetoed/failed one) spends this step's
	// budget across routes and unanswered retries, not just loop iterations.
	var compactChecked, compacted bool
	canonicalUsage := make(map[string]routeInputMeasurement)
	if b := a.lastContextBreakdown(); b != nil && !b.ResponsesEstimate && b.ProviderInputTokens > 0 {
		canonicalUsage[b.ProviderModel] = routeInputMeasurement{b.ProviderInputTokens, b.ProviderEstimateTokens}
	}
	defer func() {
		st, ok := a.state.(interface {
			SetPromptSuggestionFork(session.PromptSuggestionFork)
		})
		if !ok || !a.cfg.Agent.EffectivePromptSuggestions() {
			return
		}
		if a.transientImage != nil || nativeImagesTurn || appendOnlyRuntimeTurn && !lastProjection.CanReuse() {
			// The suggestion cannot reproduce native tools or private runtime input.
			st.SetPromptSuggestionFork(session.PromptSuggestionFork{})
			return
		}
		// The turn's own messages, tools and provider input: the side call
		// repeats this request with one message appended, so it reads the
		// prompt cache the turn wrote instead of paying for the history
		// again. The turn-context block is left out - it is request-only
		// and sits past the cache mark, so it costs its tokens on every
		// side call and tells a prediction nothing.
		st.SetPromptSuggestionFork(session.PromptSuggestionFork{
			Model:               lastTransport.model,
			Messages:            withToolImages(withToolRules(a.prunedForLLM(messages)), a.acceptedModelReadsImages(transport.model), a.loadToolImage),
			Tools:               toolDefs,
			Input:               lastTransport.in,
			Auxiliary:           lastAuxiliary,
			Usage:               lastUsage,
			ResponsesProjection: lastProjection,
		})
	}()
	var totalInputTokens, totalOutputTokens, totalCachedInputTokens int
	allUsageKnown := true
	statsWritable := true
	var previousInputTokens, previousOutputTokens, previousCachedInputTokens int
	if sd != "" {
		stats, err := session.ReadSessionStats(sd)
		if err == nil {
			previousInputTokens = stats.TokenUsageTotal.InputTokens
			previousOutputTokens = stats.TokenUsageTotal.OutputTokens
			previousCachedInputTokens = stats.TokenUsageTotal.CachedInputTokens
			if stats.TokenUsageTotal.UsageKnown != nil {
				allUsageKnown = *stats.TokenUsageTotal.UsageKnown
			}
		} else if !os.IsNotExist(err) {
			allUsageKnown = false
			statsWritable = false
			a.log.WarnContext(ctx, "read session token usage", "error", err)
		}
	}
	var turnIndex int
	var emptyContinuations int
	// Replays of a request the lane, not the model, failed to answer. Both are
	// reset alongside emptyContinuations once the model makes progress.
	var emptyReissues int
	var firstTokenRetries int
	var malformedCallNudged bool
	discardedIDs := make(map[string]bool)
	// Steps in a row the model's output limit cut off, each answered with a
	// message of output_limit.go; reset with the rest.
	var outputLimitRecoveries int
	// standing is the one ordered list of the local-only messages that stand at
	// the end of the working history: every recovery that sends a message
	// appends it, in the words it was sent in, and any step that leaves text or
	// a tool call in the history clears the list, because what was sent before
	// such a step was answered by it. It is not a budget: the counters above
	// say how many recoveries were spent, this says what a history rebuilt from
	// the transcript has to put back (restoreRecoveries). Reset with the rest.
	var standing []string
	// Consecutive calls the provider's lane failed that the turn ran again
	// after a pause (issue #246); reset once a call succeeds.
	var providerRecoveries int
	// Times the current step's request was refused as larger than the model's
	// window and the turn was compacted and asked again (compact_in_turn.go);
	// reset once a call succeeds, so two steps can each be recovered but one step
	// never twice. overflowCompacted records that the last recovery did fold the
	// history, which the end of the turn says if the smaller request was refused
	// too.
	var overflowRecoveries int
	var overflowCompacted bool
	var retryAllowance *llm.RetryAllowance
	nextCallReason := "step"
	// A new step earns a fresh allowance; consecutive unanswered requests do
	// not. Explicit continuations keep their own configured bounds.
	resetRetries := func(reason string) {
		retryAllowance = nil
		malformedCallNudged = false
		emptyContinuations, emptyReissues, firstTokenRetries, outputLimitRecoveries = 0, 0, 0, 0
		standing = nil
		nextCallReason = reason
		if reason != "quota_reset_wait" {
			compactChecked, compacted = false, false
		}
	}
	// mayAskAfterOutputLimit says whether a step the output limit cut off, at
	// iteration turn, may be answered in words rather than end the turn, and
	// takes the slot of agent.llm_retry_max the answer costs. The message needs
	// one more iteration to be read in: on the last allowed step nothing is
	// spent on it and the turn ends on the output limit, which is what cut it,
	// rather than on the step limit. A Stop ends the turn; the model is not
	// asked again behind the user's back.
	mayAskAfterOutputLimit := func(turn int) bool {
		return outputLimitRecoveries < maxOutputLimitRecoveries && turn+1 < maxTurns &&
			ctx.Err() == nil && !a.state.IsUserCancelledTurn() && retryAllowance.TakeRetry()
	}
	// endOnOutputLimit is the end of a turn whose last step the output limit cut
	// off and that may not be asked again: the turn stops on the limit with its
	// notice. A turn the user stopped is a stop, whatever cut its last step.
	endOnOutputLimit := func() (string, error) {
		if ctx.Err() != nil || a.state.IsUserCancelledTurn() {
			return string(acp.StopReasonCancelled), nil
		}
		a.state.SetTurnStopNotice(a.outputLimitNotice(lastTransport.in.MaxTokens))
		return string(acp.StopReasonMaxTokens), nil
	}
	// Tracks whether any visible answer text was streamed to the user during this
	// turn, so an all-reasoning turn that never answers surfaces a notice instead
	// of dead-ending silently.
	var turnHadVisibleText bool

	// Run opened the turn's progress already; a loop entered another way (a
	// resumed permission) opens its own.
	a.beginTurnProgress()
	defer a.endTurnProgress()

	// Runaway-loop protection. The tool detector spans the whole user turn (a model
	// can repeat the same call across ReAct rounds, not only inside one response);
	// the stream detectors are per LLM call and created below. loopNudges is the
	// shared budget: once it runs out, the next detected loop stops the turn.
	guardOn := a.cfg.Agent.LoopGuardEnabled()
	streamRepeatCycles := 0
	var toolRepeats *toolRepeatDetector
	loopNudgeBudget := 0
	if guardOn {
		streamRepeatCycles = a.cfg.Agent.EffectiveLoopStreamRepeatCycles()
		toolRepeats = newToolRepeatDetector(a.cfg.Agent.EffectiveLoopToolRepeatLimit())
		loopNudgeBudget = a.cfg.Agent.EffectiveLoopNudgeMax()
	}
	loopNudges := 0

	// Stop hooks may send the agent back to work; stopBlocks counts those
	// continuations against hooks.stop_loop_limit and stopHookActive tells
	// the hook that it already did so in this turn.
	stopHookActive := false
	stopBlocks := 0

	// The turn's account of time spent on usage limits (limit_wait.go).
	limitWait := a.limitLedgerFor()

	// settingsRetakes counts the times the current step went back to its top
	// because the settings moved after its transport was chosen.
	settingsRetakes := 0

	for turn := 0; turn < maxTurns; turn++ {
		if ctx.Err() != nil {
			return string(acp.StopReasonCancelled), nil
		}

		// A follow-up the operator wrote while the previous step ran is read
		// here, before the request that answers that step's tool results is
		// built: that is what puts the correction inside the work instead of
		// after it. It is appended before the rebuild below, so a compaction
		// that replays the transcript carries it too.
		queuedFollowup := a.readQueuedMessages(&messages)
		if queuedFollowup {
			resetRetries("queued_followup")
		}

		// A model or a reasoning level changed since the transport was built -
		// by the operator, a --once override, the model's own switch_model -
		// takes effect from this request, never inside a stream. The first
		// step compares too: a change can land between the build and it.
		rev := a.state.SettingsRevision()
		// Sample before preparing the request. A policy change during window
		// estimation or a fold must not bless a prefix prepared under old policy.
		auxiliary := a.captureAuxiliary(transport, llm.SupportsAppendOnlyResponses(transport.provider) || rev != transport.rev)
		if rev != transport.rev {
			wasPersistent := a.codexPersistent()
			hadToolset := a.activeToolset() != nil
			if key := a.transportKey(); key == transport.key {
				transport.rev = rev
			} else {
				// The request below measures its context against the new
				// model's window, which its provider's listing may be the
				// only one to know, and is built with the request parameters
				// the same listing names: read it now, bounded, before the
				// transport, rather than check the compaction threshold
				// against the default (#362) or send the level in a form the
				// model does not take (#258).
				a.awaitContextWindow(ctx, a.state.EffectiveModelID(a.cfg))
				if next, err := a.getProvider(mode); err != nil {
					transport.rev = rev
					a.log.Warn("settings changed mid-turn but the new model is unavailable; keeping the current one", "error", err)
				} else {
					a.log.Info("model settings changed mid-turn", "from", transport.key, "to", next.key)
					transport = next
					cacheDiag.BreakSequence("route_switched")
					cacheRoute++
				}
			}
			// The requests from here on are offered their tools by the toolset
			// the session's settings now resolve to for the transport's model:
			// a switch of the model or of the toolset. A call is checked
			// against the offer of the request that produced it, so the batch
			// that asked for the switch was judged by the old offer and the
			// next response is judged by this one. When either side has a
			// toolset the tool set is built again, and if it moved the request
			// below carries it and the system message that lists it is
			// rendered again. Persistent also adds or removes its local tools.
			a.setToolOffer(transport)
			if hadToolset || a.activeToolset() != nil || wasPersistent != a.codexPersistent() {
				if defs := a.currentToolDefinitions(mode); !sameToolNames(defs, toolDefs) {
					toolDefs = defs
					sys = a.buildSystemPromptParts(mode, activeSkills, toolDefs)
					if len(messages) > 0 && messages[0].Role == llm.RoleSystem {
						messages[0] = sys.message()
					}
				}
			}
		}

		// The system message stays exactly as the turn rendered it, so the
		// provider's cached copy of everything behind it survives this step.
		// What moved since - the wall clock, the todo checklist after a
		// coddy_todo_* call, the rules a filesystem tool activated - travels in
		// the turn context block appended after the history at the send
		// boundary below (turn_context.go).
		//
		// The exception is a template under prompts.dir that prints those facts
		// itself: its own conditionals have to keep matching the state, so it is
		// re-rendered here as every template was before, and carries no block.
		if sys.Volatile && len(messages) > 0 && messages[0].Role == llm.RoleSystem {
			sys = a.buildSystemPromptParts(mode, activeSkills, toolDefs)
			messages[0] = sys.message()
		}
		staticResponses := llm.SupportsAppendOnlyResponses(transport.provider)
		replayingThreshold := thresholdRetriedTurn == turn && thresholdRoute == transport.key
		var external [][]string
		if replayingThreshold && !queuedFollowup {
			external = thresholdExternal
		} else {
			external = [][]string{a.turnExternalContext(ctx, mode)}
		}
		thresholdRetriedTurn = -1 // A threshold pause only reuses its snapshot on the immediate restart.
		runtimeContext := a.buildRequestRuntimeContext(ctx, sys, toolDefs, staticResponses, external...)
		turnCtx := runtimeContext.legacy

		// The append-only lane checks compaction here, including its first call,
		// using the same projected messages it will send. Other lanes also
		// check here after a tool step or a model switch. Reuse prepared
		// external context if folding changes the history.
		latency := a.newRequestLatency(ctx)
		callID := latency.callID()
		observeCache := cacheDiag != nil && transport.in.Type == "codex" && !transport.mayFallback
		if observeCache && callID == 0 {
			callID = requestCallSequence.Add(1)
		}
		var prepared []llm.Message
		var evictedResults bool
		var estimate llm.ResponsesProjection
		prepareEstimate := func() int {
			a.addCodexTime(&clock, transport.model, messages)
			contextStart := latency.clock()
			defer func() { latency.addContext(contextStart) }()
			if runtimeContext.appendOnly != nil {
				runtimeContext.appendOnly.Workspace.UTC = appendOnlyClock
			}
			if !staticResponses || transport.mayFallback {
				a.refreshContextBreakdown(sys, turnCtx)
				return 0
			}
			prepared, estimate, evictedResults = a.prepareResponsesContext(ctx, transport, messages, toolDefs, runtimeContext, imageGeneration, cacheDiag, callID)
			if estimate.Valid() {
				a.useRouteResponsesEstimate(transport.model, estimate)
			} else {
				a.refreshContextBreakdown(sys, turnCtx)
			}
			return estimate.EstimatedTokens()
		}
		transport.commandRecovery = a.cfg.Compaction.ResultEviction.CommandPreview && offersTool(toolDefs, "keep_result")
		prepareEstimate()
		rebuildAfterFold := func() int {
			clear(canonicalUsage)
			sys = a.buildSystemPromptParts(mode, activeSkills, toolDefs)
			messages = restoreRecoveries(a.buildTurnMessages(sys), standing)
			runtimeContext = a.buildRequestRuntimeContext(ctx, sys, toolDefs, staticResponses, external...)
			turnCtx = runtimeContext.legacy
			return prepareEstimate()
		}
		if !transport.mayFallback && !compactChecked && (!staticResponses || estimate.StableEstimate()) {
			if b := a.lastContextBreakdown(); b != nil {
				used := routeContextTokens(b, transport.model)
				if _, _, limit := a.autoCompactLimit(transport.model); limit > 0 && used >= limit {
					compactChecked = true
					compacted = a.maybeAutoCompactRoute(ctx, transport.model, used, rebuildAfterFold)
				}
			}
		}

		// A switch that landed while this step waited for a window or
		// compacted is taken from the top of the step, not left for the next
		// one: the request below goes to the model the session names and is
		// measured against that model's window. Bounded, so settings that
		// keep changing cannot hold the step back for good.
		if settingsRetakes < maxSettingsRetakes && a.state.SettingsRevision() != transport.rev && a.transportKey() != transport.key {
			settingsRetakes++
			turn--
			continue
		}
		settingsRetakes = 0

		// Call LLM and stream response.
		var response *llm.Response
		var streamErr error
		var reasoningBuf strings.Builder
		// answerBuf is the answer text that reached the client from this
		// call. A provider that fails mid-stream returns no response, so this
		// is what the transcript keeps of what the user already watched.
		var answerBuf strings.Builder
		firstTextAnnounced := false

		reasonClockStart := time.Time{}
		reasonClockEnd := time.Time{}
		// streamedAny records that a chunk of any kind reached the client
		// from this call: a limit reported after that is never waited for
		// and re-issued, whatever the provider's own error carries.
		streamedAny := false
		maybeMarkReasonEnd := func(now time.Time) {
			if reasonClockStart.IsZero() || !reasonClockEnd.IsZero() {
				return
			}
			if strings.TrimSpace(reasoningBuf.String()) == "" {
				return
			}
			reasonClockEnd = now
		}

		sessionID := a.state.GetID()

		// The chunks of this call belong to the message it is about to add, so
		// they all carry the same id: ACP reads a change of messageId as the
		// start of the next message, which is exactly the boundary between two
		// model calls divided by their tool calls.
		callMessageID := acp.MessageID(len(a.state.GetMessages()))
		a.publishExtensionEvent("step.started", map[string]any{"session_id": sessionID, "step": turn + 1, "message_id": callMessageID})

		// Cancel a silent stream after agent.llm_first_token_timeout_ms.
		// Slow Codex reasoning gets a longer default. A model
		// configured with stream: false produces nothing until the whole completion is
		// ready, so the guard would cut every slow blocking answer: it is not armed for
		// that transport, and the turn context remains the bound. An explicit 0 disables
		// the guard for streaming too. firstTokenTimedOut
		// records that this timer, and not the user or the loop guard, did the
		// cancelling, which the error paths below cannot otherwise tell apart.
		var firstTokenTimeout time.Duration
		if retryAllowance == nil {
			retryAllowance = llm.NewRetryAllowance(a.cfg.Agent.EffectiveLLMRetryMax())
		}
		attemptsBefore := retryAllowance.Snapshot()
		callReason := nextCallReason
		nextCallReason = "step"
		// The conversation goes on this call's context only (providerConversation).
		conversation := a.providerConversation(mode, toolEnv)
		conversation.Restricted = conversation.Restricted || a.subagentACPRestricted(ctx)
		streamCtx, streamCancel := context.WithCancel(llm.WithConversation(llm.WithRetryAllowance(ctx, retryAllowance), conversation))
		var firstTokenTimedOut atomic.Bool
		var firstTokenTimer *time.Timer
		var firstTokenSpent time.Duration
		if replayingThreshold && !queuedFollowup {
			firstTokenSpent = thresholdFirstTokenSpent
		}
		var firstTokenStarted time.Time
		expireFirstTokenTimer := func() {
			firstTokenTimedOut.Store(true)
			streamCancel()
		}
		armFirstTokenTimer := func(attempt llmTransport) {
			if !attempt.streaming || attempt.agent || firstTokenTimer != nil || streamCtx.Err() != nil {
				return
			}
			// A fallback may have a different default. Charge the time
			// already spent on streaming attempts, including before a fold.
			firstTokenTimeout = a.firstTokenStepTimeout(attempt.in)
			if firstTokenTimeout <= 0 {
				return
			}
			firstTokenRemaining := firstTokenTimeout - firstTokenSpent
			if firstTokenRemaining <= 0 {
				expireFirstTokenTimer()
				return
			}
			firstTokenStarted = time.Now()
			firstTokenTimer = time.AfterFunc(firstTokenRemaining, expireFirstTokenTimer)
		}
		pauseFirstTokenTimer := func() {
			if firstTokenTimer == nil {
				return
			}
			if firstTokenTimer.Stop() {
				firstTokenSpent += time.Since(firstTokenStarted)
				firstTokenTimer = nil
			} else {
				firstTokenSpent = firstTokenTimeout
			}
		}
		stopFirstTokenTimer := func() {
			if firstTokenTimer != nil {
				firstTokenTimer.Stop()
			}
		}

		// One detector per streamed channel: a degenerating thinking channel burns
		// exactly as many tokens as visible text while showing nothing in the
		// transcript. Tripping cancels the stream the same way the first-token timer
		// does; the branch after the call decides whether to nudge or stop.
		textLoop := newStreamRepeatDetector(streamRepeatCycles)
		reasonLoop := newStreamRepeatDetector(streamRepeatCycles)
		loopAbort := loopAbortNone

		emitReason := func(d string, now time.Time) {
			stopFirstTokenTimer()
			streamedAny = true
			reasoningBuf.WriteString(d)
			a.progress.streamed(d, now)
			// The clock measures wall time between the first reasoning delta and the
			// first answer text. A blocking response replays both back to back once
			// generation has already finished, so the only honest reading is none:
			// leaving the clock unset omits reasoning_duration_ms instead of
			// persisting a fabricated millisecond.
			if transport.streaming && reasonClockStart.IsZero() {
				reasonClockStart = now
			}
			_ = a.server.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
				SessionUpdate: acp.UpdateTypeAgentMessageChunk,
				Content:       acp.ContentBlock{Type: acp.ContentTypeReasoning, Text: d},
				MessageID:     callMessageID,
			})
		}
		emitText := func(delta string, now time.Time, markReasonEnd bool) {
			stopFirstTokenTimer()
			streamedAny = true
			answerBuf.WriteString(delta)
			if markReasonEnd && strings.TrimSpace(delta) != "" {
				maybeMarkReasonEnd(now)
			}
			a.progress.streamed(delta, now)
			if delta != "" && !firstTextAnnounced {
				firstTextAnnounced = true
				a.publishExtensionEvent("turn.first_answer", map[string]any{"session_id": sessionID, "mode": mode})
				a.publishExtensionEvent("message.assistant_started", map[string]any{"session_id": sessionID, "message_id": callMessageID})
			}
			if a.messageTransforms != nil {
				a.messageTransforms.Delta(ctx, callMessageID, delta)
			} else {
				_ = a.server.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: acp.UpdateTypeAgentMessageChunk,
					Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: delta},
					MessageID:     callMessageID,
				})
			}
		}

		// Prune superseded read, grep and listing (glob, print_tree, websearch,
		// webfetch) results from the projection sent to the model. Stale reads
		// and greps do not wait for the start_percent gate. The working `messages`
		// slice keeps full content (copy-on-write) so state, the transcript, and
		// later appends stay intact. The rules a tool call brought in are joined
		// to its result only here, so an evicted result keeps them and every
		// request replays them byte for byte.
		projectionStart := latency.clock()
		sendMessages := prepared
		if sendMessages == nil {
			sendMessages, evictedResults = a.codexProjection(ctx, cacheDiag, transport, messages, callID)
			sendMessages = withToolRules(sendMessages)
			sendMessages = a.requestToolImages(sendMessages, transport.model)
			sendMessages = withRuntimeContext(sendMessages, runtimeContext)
		}

		latency.projected(projectionStart)
		pairingStart := latency.clock()
		// Repair only the outbound projection. The persisted transcript remains
		// unchanged; malformed IDs and misplaced/duplicate results are refused.
		prevLen := len(sendMessages)
		sendMessages, _ = session.RepairMissingToolResults(sendMessages)
		if len(sendMessages) != prevLen && a.log != nil {
			a.log.Info("repaired missing tool results in outbound history",
				"session", a.state.GetID(), "inserted", len(sendMessages)-prevLen)
		}
		if issues := session.ValidateToolPairing(sendMessages); len(issues) > 0 {
			stopFirstTokenTimer()
			streamCancel()
			if a.log != nil {
				a.log.Error("refusing malformed tool-call history",
					"session", a.state.GetID(), "issues", issues)
			}
			return string(acp.StopReasonRefused), fmt.Errorf(
				"tool-call pairing is invalid for session %s (%s); use /compact or start a new session",
				a.state.GetID(), formatToolPairingIssues(issues))
		}
		latency.paired(pairingStart)
		if imageGeneration {
			// Check the transport, not a fresh reading of the session: a skill,
			// operator or tool may have switched models since admission.
			if err := session.NativeImageGenerationError(a.cfg, transport.model); err != nil {
				stopFirstTokenTimer()
				streamCancel()
				return string(acp.StopReasonRefused), err
			}
		}
		previousSend, hadPreviousSend := a.turnSend()
		restorePreviousSend := func() {
			if st := sessionStatePtr(a.state); st != nil {
				if hadPreviousSend {
					st.SetTurnSend(previousSend)
				} else {
					st.ClearTurnSend()
				}
			}
		}
		attemptTransport := transport
		if !transport.mayFallback {
			a.noteTurnSend(transport, sendMessages, toolDefs, mode, auxiliary, evictedResults)
		}
		// The estimate the provider's incoming input_tokens is anchored to is
		// taken here, while the breakdown still describes the prompt about to
		// be sent - anything persisted or refreshed during the call must not
		// move it.
		estimateAtSend := 0
		if rs, ok := a.state.(rulesState); ok {
			if b := rs.GetLastContextBreakdown(); b != nil {
				estimateAtSend = b.EstimatedTotal
			}
		}
		// The call's own clock: when it went out, when the first chunk came
		// back and how many followed. It names the silence in the errors
		// below and is the debug-level account of every call.
		callStart := time.Now()
		var firstChunkAt time.Time
		var chunkCount int
		// Blocking replies have no delta timing; an ACP agent's call can
		// contain its own tool waits with no inner model-call boundaries.
		a.progress.beginCall(transport.streaming && !transport.agent)
		inputProgress := make(map[string]*toolInputProgress)
		// The calls this stream has announced. ACP draws a row for every
		// tool_call, so a call announced by name is not announced again when it
		// completes: everything after the first is a tool_call_update.
		announced := make(map[string]string)
		agentTools := a.newAgentToolRows(sessionID)
		a.stepAgentTools = agentTools
		// The calls of this response get ids no other call of the session
		// carries, before the stream announces any of them (tool_call_ids.go).
		callSessionDir := ""
		if st := sessionStatePtr(a.state); st != nil {
			callSessionDir = st.GetPersistedSessionDir()
		}
		callIDs := newToolCallIDs(messages, callSessionDir)
		for id := range discardedIDs {
			callIDs.reserve(id)
		}
		streamCtx = latency.begin(streamCtx, transport.agent)
		var timeoutTrace *llm.HTTPTrace
		if a.cfg.Agent.EffectiveLLMFirstTokenTimeout() > 0 && (transport.mayFallback || transport.streaming && !transport.agent) && a.log.Enabled(ctx, slog.LevelWarn) {
			streamCtx, timeoutTrace = latency.timeoutTrace(streamCtx)
		}
		streamCtx = statistics.WithReasoning(streamCtx, a.state.EffectiveReasoning(a.cfg))
		var generatedParts []llm.ImagePart
		var generatedReceived []llm.GeneratedImage
		var generatedSaveErr error
		generatedSeen := make(map[string]bool)
		keepGeneratedImage := func(img llm.GeneratedImage) {
			if generatedSeen[img.ID] || generatedSaveErr != nil {
				return
			}
			generatedSeen[img.ID] = true
			generatedReceived = append(generatedReceived, img)
			generatedParts, generatedSaveErr = a.saveGeneratedImages(generatedReceived)
			if len(generatedParts) > 0 {
				a.sendGeneratedImages(callMessageID, generatedParts)
				turnHadVisibleText = true
			}
		}
		providerCtx := streamCtx
		if imageGeneration {
			providerCtx = llm.WithImageGeneration(providerCtx)
		}
		var cacheCall *llm.CodexCacheCall
		if observeCache {
			normalStep := callReason == "step" || callReason == "queued_followup"
			providerCtx, cacheCall = cacheDiag.Begin(providerCtx, callID, turn, cacheRoute, normalStep && !compacted)
		} else {
			cacheDiag.BreakSequence("route_not_observed")
		}
		if st := sessionStatePtr(a.state); st != nil {
			providerCtx = llm.WithModelRequestDispatch(providerCtx, st.HTTPModelTurnRecorder(ctx))
		}
		var attemptedProjection llm.ResponsesProjection
		observeProjection := func(projection llm.ResponsesProjection) { attemptedProjection = projection }
		attemptIndex, thresholdUsed := 0, 0
		if transport.mayFallback {
			start := 0
			if replayingThreshold {
				start = thresholdResume
			}
			thresholdResume = 0
			providerCtx = llm.WithFallbackStreamAttempt(providerCtx, start, func(attemptCtx context.Context, index int, cand llm.FallbackCandidate) (context.Context, error) {
				// Count time waiting on streaming providers, not the bounded
				// local discovery between attempts. Keep the remaining budget.
				pauseFirstTokenTimer()
				attemptIndex = index
				attemptTransport = transport.forCandidate(cand)
				attemptedProjection = llm.ResponsesProjection{}
				if !compactChecked && a.cfg.Compaction.IsAutoEnabled() {
					a.awaitContextWindow(attemptCtx, attemptTransport.model)
					_, _, limit := a.autoCompactLimit(attemptTransport.model)
					if llm.SupportsAppendOnlyResponses(cand.Provider) {
						attemptCtx = llm.WithResponsesInputThreshold(attemptCtx, limit)
					} else if used := canonicalUsage[attemptTransport.model].contextTokens(estimateAtSend); limit > 0 && used >= limit {
						thresholdUsed = used
						return attemptCtx, errCanonicalInputThreshold
					}
				}
				a.noteTurnSend(attemptTransport, sendMessages, toolDefs, mode, auxiliary, evictedResults)
				armFirstTokenTimer(attemptTransport)
				return llm.WithResponsesProjection(attemptCtx, observeProjection), nil
			})
		} else if staticResponses {
			providerCtx = llm.WithResponsesProjection(providerCtx, observeProjection)
			if !compactChecked && !estimate.StableEstimate() {
				_, _, limit := a.autoCompactLimit(transport.model)
				providerCtx = llm.WithResponsesInputThreshold(providerCtx, limit)
			}
		}
		if !transport.mayFallback {
			armFirstTokenTimer(transport)
		}
		response, streamErr = transport.provider.Stream(providerCtx, sendMessages, toolDefs, func(chunk llm.StreamChunk) {
			if streamCtx.Err() != nil {
				return
			}
			if chunk.PrivateReasoningStarted || chunk.ImageGenerationStarted || chunk.GeneratedImage != nil {
				stopFirstTokenTimer()
				streamedAny = true
			}
			if chunk.GeneratedImage != nil {
				keepGeneratedImage(*chunk.GeneratedImage)
				if generatedSaveErr != nil {
					streamCancel()
					return
				}
			}
			chunk = callIDs.chunk(chunk)
			now := time.Now()
			latency.chunk(chunk, now)
			chunkCount++
			if firstChunkAt.IsZero() {
				firstChunkAt = now
			}
			if chunk.ReasoningDelta != "" {
				emitReason(chunk.ReasoningDelta, now)
				if _, tripped := reasonLoop.Add(chunk.ReasoningDelta); tripped && loopAbort == loopAbortNone {
					loopAbort = loopAbortReasoning
					streamCancel()
					return
				}
			}
			if chunk.TextDelta != "" {
				if _, tripped := textLoop.Add(chunk.TextDelta); tripped && loopAbort == loopAbortNone {
					loopAbort = loopAbortText
					emitText(chunk.TextDelta, now, true)
					streamCancel()
					return
				}
			}
			if chunk.TextDelta != "" && strings.TrimSpace(chunk.TextDelta) != "" {
				emitText(chunk.TextDelta, now, true)
			} else if chunk.TextDelta != "" {
				emitText(chunk.TextDelta, now, false)
			}
			if tool := chunk.AgentTool; tool != nil {
				// A tool the agent behind the provider runs: a row of its
				// own, never a call of Coddy's.
				streamedAny = true
				maybeMarkReasonEnd(now)
				// Where the answer stood when the call was announced, in
				// characters: the transcript keeps it so a surface can draw
				// the call between the lines the agent wrote around it.
				agentTools.report(*tool, utf8.RuneCountInString(answerBuf.String()))
			}
			// A call the model has only named yet announces the same pending row:
			// the arguments can take seconds to stream, and without the row the
			// transcript stands still with nothing but a Stop button. The row is
			// keyed by the call id, so the complete call updates it in place.
			announce := chunk.ToolCall
			if announce == nil {
				announce = chunk.ToolCallNamed
			}
			if announce == nil {
				announce = chunk.ToolCallDelta
			}
			if announce != nil && announce.Name != "" && announced[announce.ID] == "" {
				streamedAny = true
				maybeMarkReasonEnd(now)
				stopFirstTokenTimer()
				id := announce.ID
				announced[id] = announce.Name
				if st := sessionStatePtr(a.state); st != nil {
					if sd := strings.TrimSpace(st.GetPersistedSessionDir()); sd != "" && strings.TrimSpace(id) != "" {
						_ = session.WriteToolCallMeta(sd, id, session.ToolCallMeta{
							ToolCallID: id,
							Name:       announce.Name,
							Kind:       session.ToolKind(announce.Name),
							Status:     "pending",
						})
					}
				}
				_ = a.server.SendSessionUpdate(sessionID, acp.ToolCallUpdate{
					SessionUpdate: acp.UpdateTypeToolCall,
					ToolCallID:    id,
					Title:         announce.Name, // plain name, no "Calling: " prefix
					Name:          announce.Name,
					Kind:          session.ToolKind(announce.Name),
					Status:        "pending",
				})
			}
			if tc := chunk.ToolCallDelta; tc != nil {
				streamedAny = true
				stopFirstTokenTimer()
				p := inputProgress[tc.ID]
				if p == nil {
					name := tc.Name
					if announcedName := announced[tc.ID]; announcedName != "" {
						name = announcedName
					}
					p = newToolInputProgress(name)
					inputProgress[tc.ID] = p
				}
				p.add(tc.InputJSON)
				a.progress.streamed(tc.InputJSON, now)
				if u := p.update(tc.ID, now, false); u != nil {
					_ = a.server.SendSessionUpdate(sessionID, *u)
				}
			}
			if tc := chunk.ToolCall; tc != nil {
				// Providers without argument deltas still contribute the full count.
				// Reconcile the fallback estimate once, never count fragments twice.
				p := inputProgress[tc.ID]
				if p == nil {
					a.progress.streamed(tc.Name+tc.InputJSON, now)
				} else {
					missing := utf8.RuneCountInString(tc.InputJSON) - p.argumentRunes
					if missing > 0 {
						a.progress.streamedRunes(missing, now)
					}
					a.progress.streamed(tc.Name, now)
				}
			}
		})
		responsesThreshold := errors.Is(streamErr, llm.ErrResponsesInputThreshold) && attemptedProjection.Valid()
		thresholdPaused := responsesThreshold || errors.Is(streamErr, errCanonicalInputThreshold)
		if thresholdPaused {
			// An authenticated Responses preflight may have had a timer armed.
			// Freeze the budget before folding, even if the fold cannot run.
			pauseFirstTokenTimer()
		}
		latency.finish(ctx)
		if response != nil {
			response.ToolCalls = callIDs.calls(response.ToolCalls)
			response.CutToolCall = callIDs.retag(response.CutToolCall)
			// Flush the last draft before permission or execution. Some providers
			// include a suffix only in the completed arguments, not in deltas.
			if streamErr == nil {
				for _, tc := range response.ToolCalls {
					if p := inputProgress[tc.ID]; p != nil {
						if p.argumentBytes < len(tc.InputJSON) {
							// The completed JSON may have been normalized by the provider.
							p = newToolInputProgress(tc.Name)
							p.add(tc.InputJSON)
						}
						if u := p.update(tc.ID, time.Now(), true); u != nil {
							_ = a.server.SendSessionUpdate(sessionID, *u)
						}
					}
				}
			}
		}
		// The agent's calls the stream left open end with it.
		switch {
		case streamErr == nil:
			agentTools.close("completed")
		case streamCtx.Err() != nil:
			agentTools.close("cancelled")
		default:
			agentTools.close("failed")
		}
		var malformed *llm.StreamedToolCallError
		if errors.As(streamErr, &malformed) {
			// Discard the entire batch, including name-only and delta-only rows.
			for id := range inputProgress {
				if _, ok := announced[id]; !ok {
					announced[id] = ""
				}
			}
			for id, name := range announced {
				discardedIDs[id] = true // also reserve ids in sessions without a bundle
				a.finishDiscardedToolCall(callSessionDir, sessionID, llm.ToolCall{ID: id, Name: name}, "not run: invalid streamed tool call in this batch")
			}
		} else if llm.IsResponsesProtocolError(streamErr) {
			for id, name := range announced {
				discardedIDs[id] = true
				a.finishDiscardedToolCall(callSessionDir, sessionID, llm.ToolCall{ID: id, Name: name}, "not run: provider returned inconsistent terminal output")
			}
		} else if streamErr == nil && response != nil && response.StopReason == "content_filter" {
			// The provider can return visible text without endorsing the calls
			// it announced. Close those rows without adding them to history.
			for _, tc := range response.ToolCalls {
				delete(announced, tc.ID)
			}
			for id, name := range announced {
				discardedIDs[id] = true
				a.finishDiscardedToolCall(callSessionDir, sessionID, llm.ToolCall{ID: id, Name: name}, "not run: provider filtered the response")
			}
		} else if streamErr != nil {
			status := "failed"
			if streamCtx.Err() != nil {
				status = "cancelled"
			}
			// Every call that streamed arguments announced a pending row; the
			// stream died before any of them could execute, so none may stay
			// pending. Calls that only announced a name keep their row - the
			// same gap as before argument deltas existed.
			for id := range inputProgress {
				_ = a.server.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: acp.UpdateTypeToolCallUpdate, ToolCallID: id, Status: status,
				})
			}
		}
		if attemptedProjection.Valid() {
			estimateAtSend = attemptedProjection.EstimatedTokens()
			if !transport.mayFallback {
				a.useRouteResponsesEstimate(attemptTransport.model, attemptedProjection)
			}
		}
		if streamErr != nil && !streamedAny {
			// A failed attempt that left no output must not replace the
			// previous request available to a retry's cache-aware fold.
			restorePreviousSend()
		}
		streamSucceeded := streamErr == nil && streamCtx.Err() == nil
		stopFirstTokenTimer()
		streamCancel()
		// Settle even an interrupted call before retries, tools or permission
		// waits can add their time to the generation measurement.
		outputTokens := 0
		if response != nil {
			outputTokens = response.OutputTokens
		}
		a.progress.finishCall(outputTokens)
		attemptsAfter := retryAllowance.Snapshot()
		cacheCall.Finish(streamSucceeded && attemptsAfter.Attempts-attemptsBefore.Attempts <= 1)
		a.logLLMCall(ctx, latency, callStart, firstChunkAt, chunkCount, response, streamErr, callReason, llm.RetrySnapshot{
			Attempts:         attemptsAfter.Attempts - attemptsBefore.Attempts,
			TransportRetries: attemptsAfter.TransportRetries - attemptsBefore.TransportRetries,
			Remaining:        attemptsAfter.Remaining,
		})
		if thresholdPaused && ctx.Err() == nil && !a.state.IsUserCancelledTurn() {
			// This candidate did not dispatch. Fold against its own size,
			// keeping the last completed request available to the summarizer.
			compactChecked = true
			if responsesThreshold {
				a.useRouteResponsesEstimate(attemptTransport.model, attemptedProjection)
				thresholdUsed = attemptedProjection.EstimatedTokens()
			} else if usage := canonicalUsage[attemptTransport.model]; usage.tokens > 0 {
				a.recordRouteInputTokens(attemptTransport.model, usage.tokens, usage.estimate)
			}
			afterFold := rebuildAfterFold
			if responsesThreshold && transport.mayFallback {
				afterFold = func() int {
					rebuildAfterFold()
					projectionTransport := transport
					projectionTransport.provider = attemptTransport.provider
					_, folded, _ := a.prepareResponsesContext(ctx, projectionTransport, messages, toolDefs, runtimeContext, imageGeneration, nil, 0)
					return folded.EstimatedTokens()
				}
			}
			compacted = a.maybeAutoCompactRoute(ctx, attemptTransport.model, thresholdUsed, afterFold)
			if compacted {
				nextCallReason = "context_compaction"
				if responsesThreshold {
					nextCallReason = "responses_context_compaction"
				}
			}
			// Like ordinary automatic compaction, proceed once even if the
			// fold was vetoed or could not make space. Reuse prepared external
			// context; neither the model nor any tool has seen this step yet.
			thresholdRetriedTurn, thresholdExternal = turn, external
			thresholdRoute, thresholdResume = transport.key, attemptIndex
			thresholdFirstTokenSpent = firstTokenSpent
			turn--
			continue
		}

		// The loop guard cancelled this stream: keep the useful part of the answer,
		// drop the repeated run so it is never replayed to the model, and either nudge
		// the model back on track or stop the turn with a notice. Checked before the
		// generic cancellation handling below, which cannot tell a guard abort from a
		// user Stop. A real cancellation racing the guard wins: the user asked to stop,
		// so the turn must not be re-prompted.
		if loopAbort != loopAbortNone && !imageGeneration && len(generatedParts) == 0 && ctx.Err() == nil && !a.state.IsUserCancelledTurn() {
			a.persistLoopAbortedMessage(transport.model, response, &reasoningBuf, reasonClockStart, reasonClockEnd, streamRepeatCycles, callMessageID)
			if loopNudges >= loopNudgeBudget {
				return string(acp.StopReasonRefused), loopAbortError(loopAbort)
			}
			loopNudges++
			messages = a.buildTurnMessages(sys)
			nudge := streamLoopNudge
			if loopAbort == loopAbortReasoning {
				nudge = reasoningLoopNudge
			}
			// LLM-facing only; never persisted to the transcript.
			messages = append(messages, llm.Message{Role: llm.RoleUser, Content: nudge, Ephemeral: true})
			a.log.Warn("loop guard cut a degenerating response",
				"channel", loopAbortChannelName(loopAbort), "nudge", loopNudges)
			resetRetries("loop_guard")
			// The nudge stands at the end of the history like the messages of
			// the recoveries, so a compaction or a provider failure before the
			// next step puts it back instead of ending the request on the step
			// the guard cut.
			standing = []string{nudge}
			continue
		}

		// If the stream was cancelled by the first-token timer (no output produced, no user cancel),
		// surface a timeout error instead of a silent failure. The timer itself reports
		// that it fired, so a cancellation from anywhere else is never mislabelled.
		if firstTokenTimedOut.Load() && streamErr != nil && errors.Is(streamErr, context.Canceled) && ctx.Err() == nil && !a.state.IsUserCancelledTurn() {
			hasAnyOutput := streamedAny || strings.TrimSpace(reasoningBuf.String()) != "" ||
				(response != nil && (strings.TrimSpace(response.Content) != "" || len(response.ToolCalls) > 0))
			if !hasAnyOutput {
				// Nothing was emitted and nothing was appended, so the identical
				// request can go out again: behind one model name there is often a
				// group of deployments, and the silent one is not the whole lane.
				// This recovery consumes both retry allowance and a ReAct iteration.
				// Native generation may already be paid for remotely even when
				// no event reached us. Keep the timeout, never replay that request.
				if callID == 0 {
					// Warn-only runs have neither a latency nor a cache collector.
					callID = requestCallSequence.Add(1)
				}
				warn := func(message, recovery string) {
					limit := maxTurns
					if limit == math.MaxInt {
						limit = 0
					}
					attrs := []any{"session", sessionID, "run_id", runID,
						"call_id", callID, "step", turn + 1, "max_turns", limit,
						"reason", "first_token_timeout", "call_reason", callReason,
						"timeout", firstTokenTimeout, "recovery", recovery,
						"retries_remaining", retryAllowance.Snapshot().Remaining}
					a.log.WarnContext(ctx, message, append(attrs, firstTokenHTTPAttrs(timeoutTrace)...)...)
				}
				if !imageGeneration && firstTokenRetries < maxFirstTokenRetries && retryAllowance.TakeRetry() {
					if turn+1 >= maxTurns {
						warn("no first token from the model; step limit prevents retry", string(acp.StopReasonMaxTurns))
						return string(acp.StopReasonMaxTurns), nil
					}
					firstTokenRetries++
					nextCallReason = "first_token_retry"
					warn("no first token from the model; re-issuing the same request", nextCallReason)
					if st := sessionStatePtr(a.state); st != nil {
						notice := fmt.Sprintf("No model output within %v. Retrying this step once.", firstTokenTimeout)
						if st.GetTurnLang() == "ru" {
							notice = fmt.Sprintf("За %v модель не начала отвечать. Повторяю шаг один раз.", firstTokenTimeout)
						}
						st.AppendUILogNotice(session.CountUserTurns(a.state.GetMessages()), notice)
					}
					continue
				}
				warn("no first token from the model; ending the run", "refused")
				return string(acp.StopReasonRefused), fmt.Errorf("model did not respond (no output within %v). Check the connection or increase agent.llm_first_token_timeout_ms for a slow model", firstTokenTimeout)
			}
		}

		if response != nil {
			for _, img := range response.GeneratedImages {
				keepGeneratedImage(img)
			}
		}
		if generatedSaveErr != nil {
			streamErr = errors.Join(streamErr, generatedSaveErr)
		}
		if response == nil && len(generatedParts) > 0 {
			response = &llm.Response{Content: answerBuf.String(), Reasoning: reasoningBuf.String()}
		}

		if streamErr != nil && (len(generatedParts) > 0 || imageGeneration) {
			if response != nil && (len(generatedParts) > 0 || strings.TrimSpace(response.Content) != "") {
				a.addAssistantMessage(llm.Message{Role: llm.RoleAssistant, Content: response.Content,
					ImageParts: generatedParts, Reasoning: response.Reasoning, Model: transport.model,
					CreatedAt: time.Now().UTC().Format(time.RFC3339)}, callMessageID)
			}
			if errors.Is(streamErr, context.Canceled) {
				return string(acp.StopReasonCancelled), nil
			}
			return string(acp.StopReasonRefused), fmt.Errorf("native image generation: %w", streamErr)
		}

		if streamErr != nil {
			if malformed != nil {
				if a.keepInterruptedAnswer(transport.model, answerBuf.String(), reasoningBuf.String(), reasonClockStart, reasonClockEnd, callMessageID) {
					messages = append(messages, keptAnswerOf(a.state.GetMessages()))
					standing = nil
				}
				if a.state.IsUserCancelledTurn() || session.IsQueuedTurnInterrupt(ctx, sessionID) {
					return string(acp.StopReasonCancelled), nil
				}
				if malformedCallNudged || turn+1 >= maxTurns || ctx.Err() != nil || !retryAllowance.TakeRetry() {
					return string(acp.StopReasonRefused), fmt.Errorf("LLM error: %w", streamErr)
				}
				const nudge = "None of the tool calls from your previous step ran. Send the needed calls again with a tool name and a complete JSON object for each call's arguments."
				malformedCallNudged = true
				nextCallReason = "streamed_tool_call_nudge"
				messages = append(messages, llm.Message{Role: llm.RoleUser, Content: nudge, Ephemeral: true})
				standing = append(standing, nudge)
				continue
			}
			// The provider named the moment its limit lifts and the operator
			// asked the turn to wait for it: the countdown reaches the client,
			// then the same call runs again (nothing was persisted for the
			// failed one, so nothing repeats). A cancel during the wait ends
			// the turn as a stop. The iteration is repeated, not counted.
			if reset, ok := a.limitResetToWaitFor(streamErr, response, reasoningBuf.String(), streamedAny); ok {
				waitStart := time.Now()
				err := a.waitForLimitReset(ctx, sessionID, reset)
				limitWait.Charge(time.Since(waitStart))
				if err != nil {
					// A queue interrupt ends this run; the admitted turn owns
					// its continuation, just as full Stop owns cancellation.
					if a.state.IsUserCancelledTurn() || session.IsQueuedTurnInterrupt(ctx, a.state.GetID()) {
						return string(acp.StopReasonCancelled), nil
					}
					// A shutdown or a deadline, not the user: the turn ends with
					// the limit it was waiting on and says what cut the wait.
					return string(acp.StopReasonRefused), fmt.Errorf("LLM error: %w (the wait for the reset was interrupted: %v)", reset, err)
				}
				resetRetries("quota_reset_wait")
				turn--
				continue
			}
			// A failure of the provider's lane - a 5xx the resilient wrapper
			// could not ride out, a stream cut or gone silent, a connection
			// the remote host closed, text already shown or not - does not
			// end the turn (issues #246, #389). A limit (429) is left to the
			// wrapper and the opt-in limit wait. The text the user watched
			// stream in is kept, and after a pause the step runs again, asked
			// to go on from where the answer broke off. Twice in a row at
			// most in an interactive turn, longer in a run nobody reads
			// (providerRecoveryBudget); llm_retry_max: 0 turns it off.
			recoveryBudget := a.providerRecoveryBudget()
			if providerRecoveries < recoveryBudget && a.cfg.Agent.EffectiveLLMRetryMax() > 0 &&
				ctx.Err() == nil && !a.state.IsUserCancelledTurn() && turn+1 < maxTurns &&
				llm.IsTransientProviderError(streamErr) {
				providerRecoveries++
				kept := a.keepInterruptedAnswer(transport.model, answerBuf.String(), reasoningBuf.String(), reasonClockStart, reasonClockEnd, callMessageID)
				delay := providerRecoveryDelay(a.cfg.Agent.LLMRetryBaseMS, providerRecoveries, streamErr)
				a.log.Warn("provider failed mid-turn; running the step again after a pause",
					"error", streamErr, "delay", delay, "recovery", providerRecoveries, "budget", recoveryBudget, "kept_partial_answer", kept)
				if st := sessionStatePtr(a.state); st != nil {
					st.AppendUILogNotice(session.CountUserTurns(a.state.GetMessages()), fmt.Sprintf(
						"The provider failed mid-turn (%v). The turn went on after a %s pause (recovery %d of %d).",
						streamErr, humanDuration(delay), providerRecoveries, recoveryBudget))
				}
				if obs, ok := a.server.(providerRecoveryObserver); ok {
					obs.ProviderRecovery(streamErr, delay, providerRecoveries, recoveryBudget)
				}
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					// Leave queued continuation to the admitted turn rather
					// than surfacing the failure this run was recovering from.
					if a.state.IsUserCancelledTurn() || session.IsQueuedTurnInterrupt(ctx, a.state.GetID()) {
						return string(acp.StopReasonCancelled), nil
					}
					// A deadline or a shutdown, not the user: the turn ends
					// with the failure it was recovering from.
					return string(acp.StopReasonRefused), fmt.Errorf("LLM error: %w (the pause before running the step again was interrupted: %v)", streamErr, ctx.Err())
				case <-timer.C:
				}
				// The step runs again as the request that failed (issue #520): the
				// working slice is what that request was built from, so it is kept
				// as it is - the messages the recoveries sent still stand at its
				// end, and nothing the transcript holds that the request left out
				// (an empty step, a signed one) comes back. The answer kept above
				// goes after them, where it was written, followed by the request
				// to go on from it.
				if kept {
					// LLM-facing only; never persisted to the transcript. It stands
					// at the end of the history like the messages of the other
					// recoveries, so a compaction before the step runs again puts
					// it back after the kept answer instead of ending the request
					// on that answer. The kept answer is text, so what stood before
					// it was answered.
					messages = append(messages, keptAnswerOf(a.state.GetMessages()), llm.Message{Role: llm.RoleUser, Content: providerRecoveryNudge, Ephemeral: true})
					standing = []string{providerRecoveryNudge}
				}
				nextCallReason = "provider_recovery"
				retryAllowance = nil
				continue
			}
			// A cut, stall or invalid terminal response keeps its partial
			// answer like a user stop: the user already
			// watched the text stream in, so it must survive in the
			// transcript next to the honest error below.
			if llm.IsToolSchemaLimit(streamErr) && response == nil {
				// Some adapters report an in-band refusal with no response
				// object after deltas. The buffers are the same output the
				// caller already saw, so preserve them independently of the SDK.
				response = &llm.Response{Content: answerBuf.String(), Reasoning: reasoningBuf.String()}
			}
			if (errors.Is(streamErr, context.Canceled) || llm.IsStreamTruncated(streamErr) || llm.IsStreamStalled(streamErr) || llm.IsResponsesProtocolError(streamErr) || llm.IsToolSchemaLimit(streamErr)) && response != nil {
				reasonTrim := strings.TrimSpace(reasoningBuf.String())
				hasText := strings.TrimSpace(response.Content) != ""
				hasTools := len(response.ToolCalls) > 0
				agentToolsKept := agentTools.stored()
				if hasText || hasTools || reasonTrim != "" || len(agentToolsKept) > 0 {
					var reasoningMs int64
					if reasonTrim != "" && !reasonClockStart.IsZero() {
						end := reasonClockEnd
						if end.IsZero() {
							end = time.Now()
						}
						d := end.Sub(reasonClockStart)
						if d < 0 {
							d = 0
						}
						reasoningMs = d.Milliseconds()
					}
					reasonStore, reasonSig := reasoningForStorage(reasonTrim, reasoningBuf.String(), response)
					assistantMsg := llm.Message{
						Role:                llm.RoleAssistant,
						Content:             response.Content,
						Reasoning:           reasonStore,
						ReasoningSignature:  reasonSig,
						ToolCalls:           response.ToolCalls,
						ReasoningDurationMs: reasoningMs,
						ReasoningTokens:     response.ReasoningTokens,
						Model:               transport.model,
						CreatedAt:           time.Now().UTC().Format(time.RFC3339),
						AgentTools:          agentToolsKept,
					}
					assistantMsg = a.addAssistantMessage(assistantMsg, callMessageID)
					messages = append(messages, assistantMsg)
					if hasTools {
						// The response never reached the execution loop, so every
						// announced call is still unstarted. Keep the assistant
						// message (including its tool calls) and close the batch with
						// the normal cancelled-result/UI semantics.
						a.recordSkippedToolCalls(&messages, response.ToolCalls, toolCallInterruptedResult)
					}
					a.refreshConversationContextUsage(true)
				}
			}
			// A schema validation refusal cannot be repaired by replaying the
			// same request or compacting the conversation. Any partial answer
			// has been persisted above.
			if llm.IsToolSchemaLimit(streamErr) {
				return string(acp.StopReasonRefused), a.toolSchemaLimitError(streamErr, toolDefs)
			}
			if errors.Is(streamErr, context.Canceled) {
				// If output was already streamed, treat as a clean user-stop regardless.
				hasAnyOutput := response != nil && (strings.TrimSpace(response.Content) != "" ||
					len(response.ToolCalls) > 0 || strings.TrimSpace(reasoningBuf.String()) != "")
				if hasAnyOutput || a.state.IsUserCancelledTurn() || session.IsQueuedTurnInterrupt(ctx, a.state.GetID()) {
					return string(acp.StopReasonCancelled), nil
				}
				// Stream was interrupted before producing any output and the user did not stop it
				// (a signal, a shutdown): surface an error so the UI can show feedback instead of
				// silently completing, and say how long the model had been silent, because a
				// process killed after a long empty wait is a different story from one interrupted
				// at once.
				return string(acp.StopReasonRefused), fmt.Errorf("generation was interrupted before producing a response (the model had been silent for %s)", humanDuration(time.Since(callStart)))
			}
			// The provider refused the request as larger than the model's window.
			// The turn is compacted - the steps before the latest ones folded
			// behind the prompt, or the earlier turns when there are some - and the
			// same step is asked again, once; result eviction is switched on past
			// its gate, since the cache that gate protects is moot now. A refusal
			// after streamed output is never retried (nothing may be asked again
			// once the client has seen part of an answer). The retry uses one
			// max_turns iteration, as a provider recovery does. When there is
			// nothing to fold, the fold fails, or the smaller request is refused
			// too, the turn ends here; the error says what happened and what to
			// do instead of passing the provider's refusal on as a bare error.
			if llm.IsContextOverflow(streamErr) {
				if !streamedAny && overflowRecoveries < maxOverflowRecoveries && ctx.Err() == nil &&
					!a.state.IsUserCancelledTurn() && turn+1 < maxTurns &&
					a.cfg.Compaction.IsAutoEnabled() {
					overflowRecoveries++
					a.evictionForced = true
					if attemptedProjection.Valid() && transport.mayFallback {
						a.useRouteResponsesEstimate(attemptTransport.model, attemptedProjection)
					}
					compactChecked = true
					if a.recoverFromContextOverflow(ctx, attemptTransport.model, streamErr, estimateAtSend) {
						clear(canonicalUsage)
						compacted = true
						overflowCompacted = true
						sys = a.buildSystemPromptParts(mode, activeSkills, toolDefs)
						messages = restoreRecoveries(a.buildTurnMessages(sys), standing)
						nextCallReason = "context_overflow_recovery"
						retryAllowance = nil
						continue
					}
					if ctx.Err() != nil {
						// The user's Stop ends the turn as a stop. A deadline or
						// a shutdown does not: the turn ends with the refusal it
						// was recovering from and says what cut the compaction
						// short, as a provider recovery does. A queue interrupt
						// leaves the continuation to the admitted turn.
						if a.state.IsUserCancelledTurn() || session.IsQueuedTurnInterrupt(ctx, a.state.GetID()) {
							return string(acp.StopReasonCancelled), nil
						}
						return string(acp.StopReasonRefused), fmt.Errorf("%w (the compaction after the refusal was interrupted: %v)",
							a.contextOverflowError(attemptTransport.model, streamErr, estimateAtSend, false), ctx.Err())
					}
				}
				return string(acp.StopReasonRefused), a.contextOverflowError(attemptTransport.model, streamErr, estimateAtSend, overflowCompacted)
			}
			// The provider refused the tools the request offered. Nothing is
			// sent again: which tools a model is offered is the operator's to
			// decide, so the turn ends saying how many went out, how many the
			// provider takes and the ways to send fewer (client_tool_limit.go).
			if llm.IsClientToolLimit(streamErr) {
				return string(acp.StopReasonRefused), a.clientToolLimitError(streamErr, len(toolDefs))
			}
			if ctx.Err() != nil {
				// Context cancelled for non-context-Canceled stream error: still propagate the real error.
				return string(acp.StopReasonRefused), fmt.Errorf("LLM error: %w", streamErr)
			}
			return string(acp.StopReasonRefused), fmt.Errorf("LLM error: %w", streamErr)
		}

		lastTransport, lastAuxiliary = attemptTransport, auxiliary
		if response != nil {
			a.noteAcceptedChainPrefix(sendMessages)
		}
		appendOnlyRuntimeTurn = llm.SupportsAppendOnlyResponses(attemptTransport.provider)
		lastProjection = llm.ResponsesProjection{}
		if response != nil && response.ResponsesProjection.Valid() {
			lastProjection = response.ResponsesProjection
			estimateAtSend = lastProjection.EstimatedTokens()
			if transport.mayFallback || !attemptedProjection.Valid() {
				a.useRouteResponsesEstimate(attemptTransport.model, lastProjection)
			}
			if lastProjection.CanReuse() {
				a.noteAcceptedResponsesProjection(lastProjection)
			}
		}

		providerRecoveries = 0
		overflowRecoveries, overflowCompacted = 0, false

		// What the provider served from its prompt cache. A long conversation
		// only stays affordable while this is most of the input, which is what
		// the frozen system prompt and the trailing turn context block are for
		// (turn_context.go); a provider that reports nothing leaves it at zero.
		a.log.DebugContext(ctx, "llm call usage",
			"session", sessionID, "call_id", latency.callID(),
			"input_tokens", response.InputTokens,
			"cached_input_tokens", response.CachedInputTokens,
			"output_tokens", response.OutputTokens)
		if cacheCall != nil {
			a.cacheLog.DebugContext(ctx, "codex cache usage", "call_id", callID,
				"input_tokens", response.InputTokens,
				"cached_input_tokens", response.CachedInputTokens,
				"output_tokens", response.OutputTokens)
		}
		usageKnown := response.UsageKnown || (!response.UsageIncomplete && (response.InputTokens > 0 || response.OutputTokens > 0))
		lastUsage = session.PromptSuggestionUsage{
			InputTokens:       response.InputTokens,
			CachedInputTokens: response.CachedInputTokens,
			OutputTokens:      response.OutputTokens,
			Known:             usageKnown,
		}
		if !attemptTransport.agent && usageKnown {
			// An agent's input count measures its own context (its system
			// prompt, its tools, their results), not this transcript.
			a.recordRouteInputTokens(attemptTransport.model, response.InputTokens, estimateAtSend)
			if !lastProjection.Valid() && !appendOnlyRuntimeTurn && response.InputTokens > 0 {
				canonicalUsage[attemptTransport.model] = routeInputMeasurement{response.InputTokens, estimateAtSend}
			}
		}

		// Accumulate and broadcast token usage after each LLM call.
		totalInputTokens += response.InputTokens
		totalOutputTokens += response.OutputTokens
		totalCachedInputTokens += response.CachedInputTokens
		allUsageKnown = allUsageKnown && usageKnown
		persisted := false
		if sd != "" && statsWritable {
			now := time.Now().UTC()
			stats := session.SessionStats{
				Version:   1,
				UpdatedAt: now.Format(time.RFC3339),
				TokenUsageTotal: session.TokenUsageTotals{
					UsageKnown:        &allUsageKnown,
					InputTokens:       previousInputTokens + totalInputTokens,
					OutputTokens:      previousOutputTokens + totalOutputTokens,
					TotalTokens:       previousInputTokens + previousOutputTokens + totalInputTokens + totalOutputTokens,
					CachedInputTokens: previousCachedInputTokens + totalCachedInputTokens,
				},
				TokenUsageByTurn: []session.TokenUsageTurn{{
					UsageKnown:        &usageKnown,
					TurnIndex:         turnIndex,
					InputTokens:       response.InputTokens,
					OutputTokens:      response.OutputTokens,
					TotalTokens:       totalInputTokens + totalOutputTokens,
					CachedInputTokens: response.CachedInputTokens,
					Timestamp:         now.Format(time.RFC3339),
				}},
			}
			if rs, ok := a.state.(rulesState); ok {
				stats.ContextBreakdown = contextBreakdownForStats(rs.GetLastContextBreakdown())
			}
			if err := session.WriteSessionStats(sd, stats); err != nil {
				a.log.WarnContext(ctx, "write session token usage", "error", err)
			} else {
				persisted = true
			}
		}
		sessionUsageKnown := allUsageKnown && persisted
		var sessionTotals *acp.SessionTokenUsage
		if sessionUsageKnown {
			sessionTotals = &acp.SessionTokenUsage{
				InputTokens:       previousInputTokens + totalInputTokens,
				OutputTokens:      previousOutputTokens + totalOutputTokens,
				TotalTokens:       previousInputTokens + previousOutputTokens + totalInputTokens + totalOutputTokens,
				CachedInputTokens: previousCachedInputTokens + totalCachedInputTokens,
			}
		}
		_ = a.server.SendSessionUpdate(sessionID, acp.TokenUsageUpdate{
			SessionUpdate:     acp.UpdateTypeTokenUsage,
			UsageKnown:        &usageKnown,
			SessionUsageKnown: &sessionUsageKnown,
			InputTokens:       response.InputTokens,
			OutputTokens:      response.OutputTokens,
			TotalTokens:       totalInputTokens + totalOutputTokens,
			CachedInputTokens: response.CachedInputTokens,
			ReasoningTokens:   response.ReasoningTokens,
			SessionTotals:     sessionTotals,
		})
		turnIndex++

		reasonTrim := strings.TrimSpace(reasoningBuf.String())
		var reasoningMs int64
		if reasonTrim != "" && !reasonClockStart.IsZero() {
			end := reasonClockEnd
			if end.IsZero() {
				end = time.Now()
			}
			d := end.Sub(reasonClockStart)
			if d < 0 {
				d = 0
			}
			reasoningMs = d.Milliseconds()
		}

		// The output limit can end a step in the middle of its last tool call. The
		// call's arguments are then not a whole JSON document: it is never run
		// (a write would at best be refused as unparseable, and a permission
		// prompt would show half of it) and it is left out of the assistant
		// message below, so that neither the transcript nor a later request
		// carries arguments a provider may refuse to parse, and no tool call is
		// left without its result. The calls before it were written whole and go
		// on as usual; the step is answered after them (output_limit.go).
		// The count of output-limit recoveries is of consecutive cut-off steps:
		// a step the limit did not stop starts it afresh, whatever path answers
		// it (maxOutputLimitRecoveries).
		if response.StopReason != "max_tokens" {
			outputLimitRecoveries = 0
		}
		var cutCall *llm.ToolCall
		if tc, ok := cutOffToolCall(response); ok {
			cutCall = &tc
			if tc.ID != "" {
				discardedIDs[tc.ID] = true // The row exists even in sessions without a bundle.
			}
			a.dropCutOffToolCall(tc, attemptTransport.in.MaxTokens)
		}

		if len(generatedParts) > 0 {
			imageGeneration = false
		}

		// Append assistant message to history.
		reasonStore, reasonSig := reasoningForStorage(reasonTrim, reasoningBuf.String(), response)
		replay := response.ResponsesReplay
		if ctx.Err() != nil || a.state.IsUserCancelledTurn() {
			replay = nil
		}
		assistantMsg := llm.Message{
			Role:                llm.RoleAssistant,
			Content:             response.Content,
			ImageParts:          generatedParts,
			Reasoning:           reasonStore,
			ReasoningSignature:  reasonSig,
			ResponsesReplay:     replay,
			ToolCalls:           response.ToolCalls,
			ReasoningDurationMs: reasoningMs,
			ReasoningTokens:     response.ReasoningTokens,
			Truncated:           stopsPartway(response, cutCall),
			Model:               transport.model,
			CreatedAt:           time.Now().UTC().Format(time.RFC3339),
			AgentTools:          agentTools.stored(),
		}
		if cutCall != nil && cutCall.ID != "" {
			assistantMsg.CutOffTool = &llm.CutOffToolRef{ID: cutCall.ID, Name: cutCall.Name}
		}
		assistantMsg = a.addAssistantMessage(assistantMsg, callMessageID)
		assistantMsg.CutOffTool = nil // The working history is what the provider reads.
		if cacheCall != nil && response.ResponsesReplay != nil {
			st := sessionStatePtr(a.state)
			status := "not_retained"
			if assistantMsg.ResponsesReplay != nil {
				status = "persistence_unconfirmed"
				if st != nil && st.LatestReplayPersisted(assistantMsg.ResponsesReplay) {
					status = "persisted"
				}
			}
			a.cacheLog.DebugContext(ctx, "codex cache replay storage", "call_id", callID, "replay_storage", status)
		}
		messages = append(messages, assistantMsg)
		a.publishExtensionEvent("step.completed", map[string]any{"session_id": sessionID, "step": turn + 1, "message_id": callMessageID})
		if stored := a.state.GetMessages(); len(stored) > 0 {
			if markers := session.ArtifactMarkers(stored[len(stored)-1].Artifacts); markers != "" {
				_ = a.server.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: acp.UpdateTypeAgentMessageChunk,
					Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: "\n\n" + markers},
					MessageID:     callMessageID,
				})
			}
		}
		a.refreshConversationContextUsage(true)
		if strings.TrimSpace(response.Content) != "" {
			turnHadVisibleText = true
		}
		// A step that leaves text or a tool call in the history answers the
		// messages recoveries sent before it: they no longer stand at its end.
		if strings.TrimSpace(response.Content) != "" || len(response.ToolCalls) > 0 {
			standing = nil
		}

		// A completed Codex step can explicitly leave the turn open even when
		// it only sent progress. Continue with the same history and step cap.
		if a.codexPersistent() && response.StopReason == "continue" && len(response.ToolCalls) == 0 {
			if ctx.Err() != nil || a.state.IsUserCancelledTurn() {
				return string(acp.StopReasonCancelled), nil
			}
			if strings.TrimSpace(response.Content) == "" && len(generatedParts) == 0 {
				emptyFollowups++
				if emptyFollowups > maxEmptyAssistantContinuations {
					return string(acp.StopReasonRefused), fmt.Errorf("codex: repeated continuation without progress")
				}
			} else {
				emptyFollowups = 0
			}
			resetRetries("codex_continue")
			continue
		}
		emptyFollowups = 0

		// If no tool calls, we're done — unless the model produced no visible answer at
		// all (empty content). Some models (notably gpt-oss / harmony endpoints) sometimes
		// end a turn with only internal reasoning — occasionally leaking a tool call into
		// the reasoning channel — emitting neither final content nor a tool_calls array.
		// Returning here would dead-end the conversation on a lone "thinking" bubble, so
		// re-prompt the model a bounded number of times before giving up.
		if len(response.ToolCalls) == 0 {
			if response.StopReason == "max_tokens" {
				if imageGeneration || len(generatedParts) > 0 {
					return endOnOutputLimit()
				}
				// A step the output limit cut off is not an answer to end the turn
				// on, and a replay of the same request would hit the same cap, so
				// the model is asked again in words, a bounded number of times
				// (output_limit.go): to be brief and split large writes when the
				// step produced nothing the agent can act on - no visible text,
				// only thinking or nothing at all - or when its last tool call was
				// cut off and dropped; to go on exactly where it stopped when it
				// was cut off in the middle of visible text. A step that said
				// nothing stays in the transcript and leaves the LLM-facing
				// history, like the empty-answer recovery below; text stays in
				// both, the user having read it.
				if mayAskAfterOutputLimit(turn) {
					nudge := outputLimitStepNudge(response.Content, cutCall)
					outputLimitRecoveries++
					standing = append(standing, nudge)
					messages = emptyRecoveryProjection(messages, nudge)
					nextCallReason = "output_limit_nudge"
					a.log.Warn("model hit its output limit; asking it again in words",
						"recovery", nextCallReason, "attempt", outputLimitRecoveries, "output_tokens", response.OutputTokens,
						"visible_text", strings.TrimSpace(response.Content) != "", "cut_tool_call", cutCall != nil,
						"retries_remaining", retryAllowance.Snapshot().Remaining)
					continue
				}
				return endOnOutputLimit()
			}
			if ctx.Err() != nil || a.state.IsUserCancelledTurn() {
				return string(acp.StopReasonCancelled), nil
			}
			// First recovery is the plain replay: drop the empty turn from the
			// LLM-facing slice so the request going out is byte for byte the one
			// that failed, and let the proxy hand it to another deployment. The
			// transcript keeps that turn, because the user watched its reasoning
			// stream in. Words come next, once a replay has not helped.
			if strings.TrimSpace(response.Content) == "" && !imageGeneration && len(generatedParts) == 0 && emptyReissues < maxEmptyAssistantReissues &&
				len(messages) > 0 && messages[len(messages)-1].Role == llm.RoleAssistant && retryAllowance.TakeRetry() {
				if turn+1 >= maxTurns {
					return string(acp.StopReasonMaxTurns), nil
				}
				emptyReissues++
				messages = emptyRecoveryProjection(messages)
				nextCallReason = "empty_reissue"
				a.log.Warn("model answered with no text and no tool call; re-issuing the same request",
					"recovery", nextCallReason, "retries_remaining", retryAllowance.Snapshot().Remaining)
				continue
			}
			if strings.TrimSpace(response.Content) == "" && !imageGeneration && len(generatedParts) == 0 && emptyContinuations < maxEmptyAssistantContinuations && retryAllowance.TakeRetry() {
				if turn+1 >= maxTurns {
					return string(acp.StopReasonMaxTurns), nil
				}
				emptyContinuations++
				standing = append(standing, emptyAssistantContinuationNudge)
				messages = emptyRecoveryProjection(messages, emptyAssistantContinuationNudge)
				nextCallReason = "empty_nudge"
				a.log.Warn("model answered with no text and no tool call; nudging for an answer",
					"recovery", nextCallReason, "retries_remaining", retryAllowance.Snapshot().Remaining)
				continue
			}
			// The turn produced no visible answer at all (only reasoning / empty
			// content) and the model never recovered after the continuation nudges.
			// Surface a clear notice (rendered as a system message with a Retry
			// control in the UI) instead of dead-ending silently on a thinking-only
			// turn — otherwise the user sees no assistant reply. Seen with gpt-oss /
			// harmony endpoints that route the tool call through the reasoning channel.
			if strings.TrimSpace(response.Content) == "" && !turnHadVisibleText {
				return string(acp.StopReasonRefused), fmt.Errorf("model produced no reply: only internal reasoning, with no answer text or tool call")
			}
			// A Stop hook may send the agent back to work with a follow-up that
			// is submitted as the next user message (persisted, so the transcript
			// explains the continuation), bounded by hooks.stop_loop_limit. It is
			// handed the whole answer: the step that ends the turn may go on from
			// text the output limit cut off (session.ContinuedAnswer).
			lastAnswer := response.Content
			if stored := a.state.GetMessages(); len(stored) > 0 && stored[len(stored)-1].Role == llm.RoleAssistant {
				lastAnswer = session.StripArtifactMarkers(session.ContinuedAnswer(stored, len(stored)-1))
			}
			if followUp, again := a.runStopHooks(ctx, mode, lastAnswer, stopHookActive); again {
				limit := a.cfg.Hooks.EffectiveStopLoopLimit()
				if stopBlocks >= limit {
					a.log.Warn("stop hook loop limit reached; ending the turn", "limit", limit)
					return string(acp.StopReasonEndTurn), nil
				}
				// The follow-up needs an iteration to be read in; on the last one
				// it would only leave a dangling user message behind.
				if turn+1 >= maxTurns {
					a.log.Warn("stop hook follow-up dropped: the turn cap is reached", "max_turns", maxTurns)
					return string(acp.StopReasonEndTurn), nil
				}
				stopBlocks++
				stopHookActive = true
				follow := llm.Message{
					Role:      llm.RoleUser,
					Content:   stopHookPrefix + followUp,
					CreatedAt: time.Now().UTC().Format(time.RFC3339),
				}
				messages = append(messages, follow)
				a.state.AddMessage(follow)
				a.refreshConversationContextUsage(true)
				resetRetries("stop_hook")
				continue
			}

			// The turn is about to end with an answer, and the Stop hooks have
			// had their say. Anything the operator queued while that answer was
			// being written is read now, so it is answered by this turn rather
			// than waiting for the next prompt. One iteration is needed to read
			// it in; on the last one it would only leave a dangling user
			// message behind, and the manager's boundary drain takes it.
			if turn+1 < maxTurns && a.readQueuedMessages(&messages) {
				resetRetries("queued_followup")
				continue
			}
			return string(acp.StopReasonEndTurn), nil
		}

		// Execute all tool calls. The repeat detector tracks a call across ReAct
		// responses, not duplicates a model intentionally put in one batch (for
		// example, parallel subagents with the same prompt).
		seenInResponse := make(map[string]bool, len(response.ToolCalls))
		blockedInResponse := make(map[string]bool, len(response.ToolCalls))
		peerPollSeen := false
		for i, tc := range response.ToolCalls {
			if ctx.Err() != nil {
				a.recordSkippedToolCalls(&messages, response.ToolCalls[i:], toolCallInterruptedResult)
				return string(acp.StopReasonCancelled), nil
			}

			key := canonicalToolCallKey(tc.Name, tc.InputJSON)
			if !seenInResponse[key] {
				seenInResponse[key] = true
				// A model stuck on the identical call (same name, same canonical arguments)
				// across ReAct responses would otherwise burn the whole max_turns budget
				// without an answer. Skip the execution and tell it so; every tool_call_id
				// still gets a result, because OpenAI-compatible endpoints reject the next
				// request otherwise.
				if tc.Name != session.SubagentPeersToolName {
					_, tripped := toolRepeats.Observe(tc.Name, tc.InputJSON)
					if tripped {
						blockedInResponse[key] = true
						if loopNudges >= loopNudgeBudget {
							a.recordSkippedToolCalls(&messages, response.ToolCalls[i:], toolLoopSkippedResult)
							return string(acp.StopReasonRefused), &session.LoopStopError{Msg: fmt.Sprintf(
								"stopped: the model kept requesting the same %s call with identical arguments", tc.Name)}
						}
						loopNudges++
						// The counter deliberately keeps running: clearing it here (as Roo does,
						// where the trip is a blocking question to the user) would let the model
						// execute the same call limit-1 more times per nudge. A genuinely
						// different call resets the counter on its own.
						a.log.Warn("loop guard blocked a repeated tool call", "tool", tc.Name, "nudge", loopNudges)
						a.recordSkippedToolCalls(&messages, response.ToolCalls[i:i+1], toolLoopNudge)
						continue
					}
				}
			} else if blockedInResponse[key] {
				a.recordSkippedToolCalls(&messages, response.ToolCalls[i:i+1], toolLoopNudge)
				continue
			}

			// The rules the call brings into play are read before it runs, on
			// the paths the model aimed it at: the call may write the very
			// AGENTS.md it would otherwise bring back.
			callRules := a.toolCallRules(mode, tc, toolEnv.CWD)
			result, execErr := a.executeToolCall(latency.dispatchContext(ctx), tc, toolEnv, mode, a.state.GetID(), false)
			toolResultMsg := a.callResultMessage(tc, result, execErr, callRules)
			stopPeerPolling := false
			if tc.Name == session.SubagentPeersToolName && !peerPollSeen && a.hookStopReason == "" {
				peerPollSeen = true
				// The same poll can return new mail or a changed peer roster.
				// Compare the result before adding a nudge, not the arguments.
				if _, tripped := toolRepeats.observeKey(tc.Name + "\x00" + toolResultMsg.Content); tripped {
					if loopNudges >= loopNudgeBudget {
						stopPeerPolling = true
					} else {
						loopNudges++
						toolResultMsg.Content += "\n\nLoop guard: consecutive subagent_peers polls returned the same result. Stop polling repeatedly; do other work or finish with the information you have."
						a.log.Warn("loop guard nudged unchanged peer polling", "nudge", loopNudges)
					}
				}
			}

			messages = append(messages, toolResultMsg)
			a.state.AddMessage(toolResultMsg)
			a.refreshConversationContextUsage(true)
			if stopPeerPolling {
				a.recordSkippedToolCalls(&messages, response.ToolCalls[i+1:], session.ToolResultNotExecutedPrefix+"the loop guard stopped this turn after repeated unchanged peer polls")
				return string(acp.StopReasonRefused), &session.LoopStopError{Msg: "stopped: the model kept polling subagent_peers with unchanged results"}
			}

			// A hook answered continue: false. The remaining calls of the batch
			// still get a result, because OpenAI-compatible endpoints reject the
			// next request otherwise; then the turn ends with the hook's reason.
			if reason := a.hookStopReason; reason != "" {
				a.hookStopReason = ""
				a.recordSkippedToolCalls(&messages, response.ToolCalls[i+1:], session.ToolResultNotExecutedPrefix+"a hook stopped the turn")
				return string(acp.StopReasonRefused), fmt.Errorf("stopped by hook: %s", reason)
			}
		}
		if a.catalog != nil && a.catalog.changed {
			a.catalog.changed = false
			clear(canonicalUsage)
			toolDefs = a.currentToolDefinitions(mode)
			sys = a.buildSystemPromptParts(mode, activeSkills, toolDefs)
			if len(messages) > 0 && messages[0].Role == llm.RoleSystem {
				messages[0] = sys.message()
			}
		}
		// The model folded its own history: the transcript the loop replays is
		// shorter now, so the outgoing slice is rebuilt from it before the next
		// call, the way an automatic compaction between steps rebuilds it. Done
		// after the whole batch, so a tool result already appended is picked up
		// from the transcript rather than dropped.
		if toolEnv.ContextCompacted {
			clear(canonicalUsage)
			toolEnv.ContextCompacted = false
			messages = a.buildTurnMessages(sys)
			turnCtx = a.buildRequestRuntimeContext(ctx, sys, toolDefs, false, external...).legacy
			a.refreshContextBreakdown(sys, turnCtx)
		}
		if toolEnv.WorkspaceChanged {
			clear(canonicalUsage)
			activeSkills = FilterSkillsForContext(a.state.GetSkills(), contextFiles)
			toolDefs = a.currentToolDefinitions(mode)
			sys = a.buildSystemPromptParts(mode, activeSkills, toolDefs)
			messages = a.buildTurnMessages(sys)
			turnCtx = a.buildRequestRuntimeContext(ctx, sys, toolDefs, false, nil).legacy
			a.refreshContextBreakdown(sys, turnCtx)
			toolEnv.WorkspaceChanged = false
		}
		if toolEnv.ConfigReloaded {
			clear(canonicalUsage)
			activeSkills = FilterSkillsForContext(a.state.GetSkills(), contextFiles)
			// The batch that committed was judged by the lists it was offered;
			// the next request is offered, and judged, by the lists the model
			// carries now. When the reload moved the set, the system message
			// that lists it is rendered again, as a model switch does.
			a.setToolOffer(transport)
			defs := a.currentToolDefinitions(mode)
			if !sameToolNames(defs, toolDefs) {
				sys = a.buildSystemPromptParts(mode, activeSkills, defs)
				if len(messages) > 0 && messages[0].Role == llm.RoleSystem {
					messages[0] = sys.message()
				}
			}
			toolDefs = defs
			toolEnv.PermissionMode = effectivePermMode(a.state, a.cfg)
			toolEnv.CommandAllowlist = append([]string(nil), a.cfg.Tools.CommandAllowlist...)
			httpRequestEnv(toolEnv, a.cfg)
			toolEnv.SSHConnectTimeout = a.cfg.Tools.SSHConnectTimeout
			toolEnv.OutputLineLimits = a.cfg.Tools.OutputLimits.AsMap()
			toolEnv.Background = a.backgroundPool(sd)
			toolEnv.BackgroundEnabled = a.cfg.Tools.Background.ResolvedEnabled()
			toolEnv.WebSearch = webSearchSettings(a.cfg)
			toolEnv.PreviewServer = previewServerSettings(a.cfg)
			toolEnv.PreviewPublish = previewPublishSettings(a.cfg)
			toolEnv.ConfigReloaded = false
		}
		// A step the output limit cut off inside its last tool call. The calls
		// before that one have run and their results are in the history; the cut
		// call is left out of it, so the model is told, after those results,
		// that it was dropped. The calls that ran are progress for the allowance
		// of agent.llm_retry_max, which starts afresh below, but the step was
		// cut off all the same: the count of consecutive cut-off steps goes on,
		// and so does the message standing at the end of the history, which a
		// rebuild from the transcript puts back.
		if cutCall != nil {
			// The calls before the cut one ran: that is progress, so the message
			// is paid from a fresh allowance, as a step after any other progress
			// is, and the request it asks for goes on with what is left of it.
			fresh := llm.NewRetryAllowance(a.cfg.Agent.EffectiveLLMRetryMax())
			retryAllowance = fresh
			if mayAskAfterOutputLimit(turn) {
				nudge := cutOffToolCallNudge(cutCall.Name)
				messages = append(messages, llm.Message{Role: llm.RoleUser, Content: nudge, Ephemeral: true})
				recoveries := outputLimitRecoveries + 1
				resetRetries("output_limit_nudge")
				outputLimitRecoveries, standing, retryAllowance = recoveries, []string{nudge}, fresh
				a.log.Warn("model hit its output limit inside a tool call; asking it again in words",
					"recovery", nextCallReason, "attempt", recoveries, "output_tokens", response.OutputTokens,
					"tool", cutCall.Name, "calls_run", len(response.ToolCalls))
				continue
			}
			return endOnOutputLimit()
		}
		// The model made progress (executed tool calls), so reset the empty-turn
		// counter. The give-up notice is for CONSECUTIVE stalls (no answer and no
		// tool call), not for a slow multi-step task that keeps acting between
		// reasoning-only thoughts — otherwise a model that alternates thinking and
		// tool calls (gpt-oss / harmony) is abandoned mid-task. The replay budgets
		// follow the same rule: a lane that answered once earns a fresh one.
		resetRetries("step")
	}

	return string(acp.StopReasonMaxTurns), nil
}

// logLLMCall is the debug-level account of one model call: how long it took,
// how long the first chunk took to arrive, how many chunks followed, and how
// it ended. It is what -log-level debug shows for a call that hangs or is
// cut, where the transcript alone shows nothing at all.
func (a *Agent) logLLMCall(ctx context.Context, latency *requestLatency, callStart, firstChunkAt time.Time, chunks int, response *llm.Response, err error, reason string, attempts llm.RetrySnapshot) {
	if a.log == nil || !a.log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	attrs := []any{
		"session", a.state.GetID(), "call_id", latency.callID(),
		"duration", humanDuration(time.Since(callStart)),
		"chunks", chunks,
		"call_reason", reason,
		"provider_attempts", attempts.Attempts,
		"transport_retries", attempts.TransportRetries,
		"retries_remaining", attempts.Remaining,
	}
	if firstChunkAt.IsZero() {
		attrs = append(attrs, "first_chunk", "none")
	} else {
		attrs = append(attrs, "first_chunk", humanDuration(firstChunkAt.Sub(callStart)))
	}
	if response != nil {
		attrs = append(attrs, "stop_reason", response.StopReason,
			"content_bytes", len(response.Content), "tool_calls", len(response.ToolCalls))
	}
	if err != nil {
		attrs = append(attrs, "error", err.Error())
	}
	a.log.DebugContext(ctx, "llm call finished", attrs...)
}

// humanDuration rounds a duration for a message a person reads: whole
// seconds once it is a second or more, milliseconds below that.
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d >= time.Second {
		return d.Round(time.Second).String()
	}
	return d.Round(time.Millisecond).String()
}

// persistLoopAbortedMessage stores the partial assistant message from a stream the
// loop guard cut, with the repeated run removed from both the answer text and the
// reasoning. Trimming here is what keeps the loop out of the context: buildMessages
// replays the transcript from session state, so a looped passage left in place would
// be fed straight back to the model on the nudge call (and to the compaction
// summarizer, and to every later turn) and would immediately re-seed the loop.
func (a *Agent) persistLoopAbortedMessage(
	model string,
	response *llm.Response,
	reasoningBuf *strings.Builder,
	reasonClockStart, reasonClockEnd time.Time,
	minCycles int,
	messageID string,
) {
	content := ""
	var toolCalls []llm.ToolCall
	if response != nil {
		content = response.Content
		toolCalls = response.ToolCalls
	}
	content, _ = trimRepeatedTail(content, minCycles)

	// Trim the raw buffer before trimming whitespace: dropping a trailing space
	// first would truncate the last cycle and misalign the repeat detection.
	reasonRaw := reasoningBuf.String()
	reasonRaw, reasonCut := trimRepeatedTail(reasonRaw, minCycles)
	reasonTrim := strings.TrimSpace(reasonRaw)

	var reasonStore, reasonSig string
	if reasonCut {
		// The Anthropic signature only validates against the exact reasoning text,
		// so a trimmed block must be replayed unsigned.
		reasonStore, reasonSig = reasonTrim, ""
	} else {
		reasonStore, reasonSig = reasoningForStorage(reasonTrim, reasonRaw, response)
	}

	agentTools := a.agentToolsOfStep()
	if strings.TrimSpace(content) == "" && strings.TrimSpace(reasonStore) == "" && len(toolCalls) == 0 && len(agentTools) == 0 {
		return
	}

	var reasoningMs int64
	if reasonTrim != "" && !reasonClockStart.IsZero() {
		end := reasonClockEnd
		if end.IsZero() {
			end = time.Now()
		}
		if d := end.Sub(reasonClockStart); d > 0 {
			reasoningMs = d.Milliseconds()
		}
	}

	msg := llm.Message{
		Role:                llm.RoleAssistant,
		Content:             content,
		Reasoning:           reasonStore,
		ReasoningSignature:  reasonSig,
		ToolCalls:           toolCalls,
		ReasoningDurationMs: reasoningMs,
		Model:               model,
		CreatedAt:           time.Now().UTC().Format(time.RFC3339),
		AgentTools:          agentTools,
	}
	a.addAssistantMessage(msg, messageID)
	if len(toolCalls) > 0 {
		a.recordSkippedToolCalls(nil, toolCalls, toolCallInterruptedResult)
	}
	a.refreshConversationContextUsage(true)
}

// recordSkippedToolCalls answers tool calls the loop guard refused to execute.
// Every tool_call_id an assistant message announced must get a result, otherwise
// OpenAI-compatible endpoints reject the next request in the conversation.
func (a *Agent) recordSkippedToolCalls(messages *[]llm.Message, calls []llm.ToolCall, reason string) {
	for _, tc := range calls {
		if strings.TrimSpace(tc.ID) == "" {
			continue
		}
		msg := llm.Message{
			Role:              llm.RoleTool,
			Content:           reason,
			ToolCallID:        tc.ID,
			FileMutationPaths: emptyFileMutationPaths(tc.Name),
		}
		if messages != nil {
			*messages = append(*messages, msg)
		}
		a.state.AddMessage(msg)
	}
	a.sendSkippedToolCallUpdates(calls, reason)
	a.persistSkippedToolCallResults(calls, reason)
}

func (a *Agent) sendSkippedToolCallUpdates(calls []llm.ToolCall, reason string) {
	for _, tc := range calls {
		_ = a.server.SendSessionUpdate(a.state.GetID(), acp.ToolCallStatusUpdate{
			SessionUpdate: acp.UpdateTypeToolCallUpdate,
			ToolCallID:    tc.ID,
			Status:        "cancelled",
			Content: []acp.ToolCallResultItem{
				{Type: "content", Content: acp.ContentBlock{Type: "text", Text: reason}},
			},
		})
	}
	a.refreshConversationContextUsage(true)
}

func (a *Agent) persistSkippedToolCallResults(calls []llm.ToolCall, reason string) {
	sessionDir := strings.TrimSpace(a.state.GetPersistedSessionDir())
	if sessionDir == "" {
		return
	}
	for _, tc := range calls {
		if strings.TrimSpace(tc.ID) == "" {
			continue
		}
		if err := session.WriteToolCallResult(sessionDir, tc.ID, reason); err != nil && a.log != nil {
			a.log.Error("failed to persist skipped tool result", "tool_call_id", tc.ID, "error", err)
		}
		if err := session.MarkToolCallFinished(sessionDir, tc.ID, tc.Name, a.toolKind(tc.Name), "cancelled"); err != nil && a.log != nil {
			a.log.Error("failed to persist skipped tool metadata", "tool_call_id", tc.ID, "error", err)
		}
	}
}

// loopAbortChannelName labels the streamed channel that looped, for logs.
func loopAbortChannelName(c loopAbortChannel) string {
	if c == loopAbortReasoning {
		return "reasoning"
	}
	return "text"
}

// loopAbortError is the notice surfaced when a turn keeps looping after every
// nudge. The session manager records it as a UI log entry with a Retry control.
func loopAbortError(c loopAbortChannel) error {
	if c == loopAbortReasoning {
		return &session.LoopStopError{Msg: "stopped: the model kept repeating the same reasoning without reaching an answer"}
	}
	return &session.LoopStopError{Msg: "stopped: the model kept repeating the same output instead of finishing the task"}
}

// updateSender is the nil-safe view of the session update surface. Tests and
// server-side extension invocations may run without an interactive client;
// that absence must refuse permission prompts, not panic or be patched into
// the agent permanently.
func (a *Agent) updateSender() acp.UpdateSender {
	if a.server != nil {
		return a.server
	}
	return extensionUnavailableSender{}
}

// executeToolCall runs a single tool call and reports updates to the client.
func (a *Agent) executeToolCall(ctx context.Context, tc llm.ToolCall, env *tools.Env, mode, sessionID string, skipPermission bool) (string, error) {
	a.publishExtensionEvent("tool.started", map[string]any{"session_id": sessionID, "name": tc.Name, "call_id": tc.ID})
	noteRequestToolDispatch(ctx)
	// The permission mode is read on every call, not once per turn: the
	// operator may have switched the session to bypass from the previous
	// call's dialog, and the rest of the batch runs under that.
	env.PermissionMode = effectivePermMode(a.state, a.cfg)
	env.Confined = false
	env.ReadPathAllowed = nil
	env.Lang = ""
	discovery := a.catalog.discovery(tc.Name)
	if st := sessionStatePtr(a.state); st != nil {
		env.Lang = st.GetTurnLang()
		if r := st.GetTurnRestriction(); r != nil {
			env.Confined = r.ConfineToWorkspace
			additionalDirs := st.GetAdditionalDirectories()
			if env.Confined {
				home := ""
				if a.cfg != nil {
					home = a.cfg.Paths.Home
				}
				env.ReadPathAllowed = func(p string) bool {
					return session.PathInWorkspace(p, env.CWD, home, additionalDirs)
				}
			}
			if err := checkRestrictedCall(r, tc, env.CWD, additionalDirs, a.cfg); err != nil {
				return "", err
			}
		}
	}
	env.ToolCallID = strings.TrimSpace(tc.ID)
	a.currentToolCallID = env.ToolCallID
	a.callAgentUpdate = ""
	a.callImages = nil
	a.callWallpaper = nil
	a.callMutationPaths = nil
	a.callObservationPaths = nil
	a.callHasHookText = false
	a.callRestoredCommandID = ""
	a.callDisplay = nil
	a.callData = nil
	defer func() {
		env.ToolCallID = ""
		a.currentToolCallID = ""
	}()
	// Every call ends in one outcome for the observers (tool_observer.go):
	// refused until the person declines it or it runs.
	outcome, ranFor := ToolOutcomeRefused, time.Duration(0)
	defer func() { a.observeToolCall(tc.Name, outcome, ranFor) }()

	sessionDir := ""
	if st := sessionStatePtr(a.state); st != nil {
		sessionDir = strings.TrimSpace(st.GetPersistedSessionDir())
	}

	// The persisted arguments are what a permission answered later resumes
	// on, so a write that fails is remembered and cancels the call before
	// any prompt instead of leaving a resume nothing trustworthy to run.
	var argsPersistErr error
	if sessionDir != "" && strings.TrimSpace(tc.ID) != "" {
		_ = session.MarkToolCallStarted(sessionDir, tc.ID, tc.Name, a.toolKind(tc.Name), "in_progress")
		argsPersistErr = session.WriteToolCallArgs(sessionDir, tc.ID, tc.InputJSON)
	}

	// Mark as in_progress, include raw InputJSON so connected clients can show args.
	_ = a.updateSender().SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
		SessionUpdate: acp.UpdateTypeToolCallUpdate,
		ToolCallID:    tc.ID,
		Status:        "in_progress",
		Content: []acp.ToolCallResultItem{
			{Type: "content", Content: acp.ContentBlock{Type: "text", Text: tc.InputJSON}},
		},
	})

	// A child may only call what its effective tool set admits: the
	// advertised definitions are filtered the same way, so this catches a
	// hallucinated or replayed call, MCP tools included, before anything runs
	// or asks for permission. The refusal goes through the same bookkeeping
	// as every other outcome, so the child's transcript records it as failed.
	if a.subagent != nil && !a.subagentAllows(tc.Name) {
		reason := fmt.Sprintf(session.ToolResultSubagentToolFormat, tc.Name)
		a.finishToolCall(sessionDir, sessionID, tc, reason, nil, "failed")
		return "", fmt.Errorf("%s", reason)
	}

	// A restricted mode filters tool definitions before the LLM sees them, but a
	// call replayed from history can still name a hidden tool; refuse it here so
	// the mode boundary holds at execution time too. The session's toolset is
	// checked right after the mode, before any hook or permission prompt.
	if a.catalog != nil && offersTool(a.catalog.deferred, tc.Name) {
		reason := "Discover this tool with " + a.catalog.discoveryName() + " before calling it."
		a.finishToolCall(sessionDir, sessionID, tc, reason, nil, "cancelled")
		return reason, nil
	}
	if refusal, refused := a.toolCallRefused(mode, tc.Name); refused {
		a.finishToolCall(sessionDir, sessionID, tc, refusal, nil, "cancelled")
		return refusal, nil
	}
	if a.desktopEvalUnavailable(mode, tc) {
		err := errors.New("computer_use is unavailable this turn")
		a.finishToolCall(sessionDir, sessionID, tc, err.Error(), err, "failed")
		return "", err
	}

	// Operator hooks see the call before the permission gate, whatever the
	// permission mode: a hook can deny it, approve it past the prompt, force
	// the prompt, rewrite its arguments or add context to its result. They run
	// on the permission resume path as well (the history holds the model's
	// original arguments, so a rewrite must be applied again to what runs);
	// there allow and ask are moot, because the user already answered.
	var hookRes preToolUseOutcome
	{
		original := tc.InputJSON
		var ran bool
		hookRes, ran = a.runPreToolUseHooks(ctx, &tc, mode)
		if ran && hookRes.blocked {
			result := session.ToolResultHookBlockedPrefix + hookRes.reason
			a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
			return result, nil
		}
		// The turn was cancelled while a hook was running: the hooks answered
		// nothing, and the call must not run on the strength of that silence.
		if ran && ctx.Err() != nil {
			result := session.ToolResultCancelledBeforeRun
			a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
			return result, nil
		}
		if ran && skipPermission && !sameToolArgs(tc.InputJSON, original) {
			// The user approved the arguments the prompt showed; a hook that
			// changes them again on the resume is not covered by that answer.
			result := session.ToolResultHookChangedArguments
			a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
			return result, nil
		}
		if ran && !sameToolArgs(tc.InputJSON, original) {
			// The rewritten arguments are what runs and what the operator must
			// see on the tool call card; the model's own message keeps the
			// original call, as it must for the transcript to replay. A
			// permission answered later resumes on this persisted value, so a
			// write that fails cancels the call before any prompt instead of
			// letting the resume fall back to arguments nobody saw.
			if sessionDir != "" && strings.TrimSpace(tc.ID) != "" {
				argsPersistErr = session.WriteToolCallArgs(sessionDir, tc.ID, tc.InputJSON)
			}
			_ = a.updateSender().SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
				SessionUpdate: acp.UpdateTypeToolCallUpdate,
				ToolCallID:    tc.ID,
				Status:        "in_progress",
				Content: []acp.ToolCallResultItem{
					{Type: "content", Content: acp.ContentBlock{Type: "text", Text: tc.InputJSON}},
				},
			})
		}
	}

	if discovery {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		result, err := a.catalog.search(tc.InputJSON)
		outcome = ToolOutcomeOK
		if err != nil {
			outcome = ToolOutcomeError
		}
		return a.completeToolCall(ctx, sessionDir, sessionID, tc, hookRes, mode, result, err, 0)
	}
	if err := a.checkReadOnlyHTTP(mode, tc, env); err != nil {
		a.finishToolCall(sessionDir, sessionID, tc, err.Error(), nil, "cancelled")
		return err.Error(), nil
	}

	decision := a.toolPermission(ctx, tc, env, mode, hookRes, skipPermission)
	if decision.canvasError != nil {
		result := decision.canvasError.Error()
		a.finishDiscardedToolCall(sessionDir, sessionID, tc, result)
		return result, nil
	}
	// Use the same cancellation signal as the external executor. Once the
	// executor returns a handled result, that result takes precedence below.
	select {
	case <-ctx.Done():
		result := session.ToolResultCancelledBeforeRun
		a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
		return result, nil
	default:
	}
	if decision.blocked != "" {
		result := session.ToolResultHookBlockedPrefix + decision.blocked
		a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
		return result, nil
	}
	requiresPerm, forced, transferFiles := decision.required, decision.forced, decision.transferFiles
	safetyNote, safetyRefusal := decision.safetyNote, decision.safetyRefusal

	if requiresPerm && !skipPermission {
		promptBody := permission.PromptBody(tc.Name, tc.InputJSON)
		if decision.canvasEdit != nil {
			scope := decision.canvasEdit.Scope
			promptBody = fmt.Sprintf("Canvas: %s in %s\n%s", scope.File, scope.Workspace, promptBody)
		}
		if n := a.desktopLimit(tc); n > 0 {
			promptBody = fmt.Sprintf("Allow up to %d desktop calls in this script? It can read windows, send mouse and keyboard input, and share the last screenshot with the model and session.\n\n%s", n, tc.InputJSON)
		} else if tc.Name == tools.ToolComputerUse && a.hasDesktopTool() {
			promptBody = "Allow one host desktop action? The model and session may receive the screenshot or window details.\n\n" + tc.InputJSON
		}
		if transferFiles {
			promptBody = fmt.Sprintf("Copy workspace files from %q to a subagent.\nArguments: %s", env.CWD, tc.InputJSON)
		}
		if safetyNote != "" {
			promptBody += "\n\n" + safetyNote
		}
		if tc.Name == toolweb.ToolHTTPRequest {
			// Raw arguments would bury the address and the files in JSON;
			// the prompt shows the request as it would go out.
			promptBody = permission.HTTPRequestPromptBody(env, tc.InputJSON)
		}
		if tc.Name == "config_commit" {
			// The commit call itself carries no arguments, so the dialog must
			// show the staged commands it would apply (secrets redacted) -
			// otherwise the operator confirms blindly.
			if pending := tools.PendingConfigSummary(env); len(pending) > 0 {
				promptBody += "\n\nStaged config commands to be committed:\n" + strings.Join(pending, "\n")
			}
		}
		if tc.Name == "config_rollback" {
			promptBody += "\n\nRestores the pre-commit snapshot (config.yaml.prev) over the active configuration; " +
				"changes committed after that snapshot leave the active file."
		}
		if argsPersistErr != nil {
			result := session.ToolResultArgsNotPersistedPrefix + argsPersistErr.Error()
			a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
			return result, nil
		}
		// Notification hooks learn that a prompt is about to wait for the
		// operator (a chat ping, a desktop notification); they cannot answer it.
		a.runNotificationHooks(ctx, mode, hookNotificationPermissionPrompt, tc, promptBody)
		a.publishExtensionEvent("permission.requested", map[string]any{"session_id": sessionID, "name": tc.Name, "call_id": tc.ID, "forced": forced})
		// The mode this prompt is asked under: the session's, or ask when the
		// prompt is forced - a sender must not wave that one through.
		askedUnder := env.PermissionMode
		if forced {
			askedUnder = config.PermModeAsk
		}
		answered := waitingFor(&pendingPermissions)
		defer answered()
		resumeStatistics := statistics.Pause(ctx)
		permResult, err := a.updateSender().RequestPermission(ctx, acp.PermissionRequestParams{
			SessionID: sessionID,
			ToolCall: acp.PermissionToolCall{
				ToolCallID: tc.ID,
				Title:      fmt.Sprintf("Run: %s", tc.Name),
				Name:       tc.Name,
				Kind:       a.toolKind(tc.Name),
				Status:     "pending",
				Content: []acp.ToolCallResultItem{
					{Type: "content", Content: acp.ContentBlock{Type: "text", Text: promptBody}},
				},
			},
			Options: toolPermissionOptions(tc, decision, permission.OptionContext{
				Mode:           env.PermissionMode,
				SessionSwitch:  a.subagent == nil && !hookRes.ask && !transferFiles,
				ExactGrantOnly: safetyNote != "",
			}),
			SessionPermissionMode: askedUnder,
			Forced:                forced,
		})
		answered()
		resumeStatistics()
		a.publishExtensionEvent("permission.answered", map[string]any{"session_id": sessionID, "name": tc.Name, "call_id": tc.ID, "answered": err == nil && permResult != nil})
		a.publishExtensionEvent("tool.updated", map[string]any{"session_id": sessionID, "name": tc.Name, "call_id": tc.ID, "status": "permission_answered"})

		if err == nil && safetyRefusal != "" && (permResult == nil || permResult.Outcome == permission.OutcomeCancelled) {
			// Nobody answered the check's prompt: its verdict is the call's
			// result, kept in the history the model reasons on, with the
			// reason nobody could when the sender gave one.
			if permResult != nil && strings.TrimSpace(permResult.Reason) != "" {
				safetyRefusal += "; " + strings.TrimSpace(permResult.Reason)
			}
			a.finishToolCall(sessionDir, sessionID, tc, safetyRefusal, nil, "cancelled")
			return safetyRefusal, nil
		}
		if err != nil || !permission.Approved(permResult) {
			// A prompt nobody answered is resumed later and counted when it
			// runs; only an answer is a decline.
			outcome = ToolOutcomeDenied
			if err != nil {
				outcome = ""
			}
			_ = a.updateSender().SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
				SessionUpdate: acp.UpdateTypeToolCallUpdate,
				ToolCallID:    tc.ID,
				Status:        "cancelled",
			})
			return permissionDeniedResult(permResult), nil
		}
		if decision.canvasEdit != nil {
			if st := sessionStatePtr(a.state); st != nil && decision.canvasGrant != "" && permResult.OptionID == permission.OptionAllowAlways {
				st.AddWriteGrantIfNew(decision.canvasGrant)
			}
		} else {
			if st := sessionStatePtr(a.state); st != nil {
				permission.RecordAllowAlways(st, tc.Name, tc.InputJSON, env.CWD, permResult)
			}
			a.switchPermissionModeFromDialog(ctx, env, permResult)
		}
	}
	if decision.canvasEdit != nil {
		ctx = toolcanvas.AuthorizeEdit(ctx, decision.canvasEdit)
	}

	// Execute the tool.
	var result string
	var execErr error
	started := time.Now()

	if external, ran := a.runToolExecuteHooks(ctx, tc, mode); ran {
		switch {
		case external.Stop:
			a.hookStopReason = stopReasonOr(external.StopReason)
			result := "the turn was stopped by a hook: " + a.hookStopReason
			a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
			return result, nil
		case external.Blocked():
			result := session.ToolResultHookBlockedPrefix + reasonOr(external.Reason, "blocked by a hook")
			a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
			return result, nil
		case external.Handled:
			if msg := strings.TrimSpace(external.ToolError); msg != "" {
				execErr = tools.ApplyOutputLimitError(errors.New(msg), tc.Name, env)
			} else {
				result = tools.ApplyOutputLimit(external.ToolResult, tc.Name, env)
			}
			ranFor = time.Since(started)
			outcome = ToolOutcomeOK
			if execErr != nil {
				outcome = ToolOutcomeError
			}
			return a.completeToolCall(ctx, sessionDir, sessionID, tc, hookRes, mode, result, execErr, ranFor)
		case ctx.Err() != nil:
			result := session.ToolResultCancelledBeforeRun
			a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
			return result, nil
		}
	}

	if handled, output, editorErr := a.executeEditor(ctx, tc); handled {
		ranFor = time.Since(started)
		outcome = ToolOutcomeOK
		if editorErr != nil {
			outcome = ToolOutcomeError
			execErr = tools.ApplyOutputLimitError(editorErr, tc.Name, env)
		} else {
			result = tools.ApplyOutputLimit(output, tc.Name, env)
		}
		return a.completeToolCall(ctx, sessionDir, sessionID, tc, hookRes, mode, result, execErr, ranFor)
	}
	// Both host-side controls and MCP tools still pass the same gates above.
	if persistentTool(tc.Name) && a.codexPersistent() {
		result, execErr = a.runPersistentTool(ctx, tc)
	} else if idx := strings.Index(tc.Name, "__"); idx >= 0 {
		serverName := tc.Name[:idx]
		toolName := tc.Name[idx+2:]
		result, execErr = a.callMCPTool(ctx, serverName, toolName, tc.InputJSON)
		// MCP calls bypass the registry, so apply the output ceiling here (the
		// "default" knob, since MCP tool names are not individually configured).
		if execErr == nil {
			result = tools.ApplyOutputLimit(result, tc.Name, env)
		} else {
			execErr = tools.ApplyOutputLimitError(execErr, tc.Name, env)
		}
	} else {
		// A question waits for the person for the whole of its run. Question
		// hooks fire only when the local tool will actually ask it.
		answered := func() {}
		if tc.Name == "question" {
			a.runQuestionHooks(ctx, mode, tc)
			a.publishExtensionEvent("question.asked", map[string]any{"session_id": sessionID, "call_id": tc.ID})
			answered = waitingFor(&pendingQuestions)
			defer answered()
		}
		if filesystemWriteTool(tc.Name) {
			if ctx.Err() != nil {
				result := session.ToolResultCancelledBeforeRun
				a.finishToolCall(sessionDir, sessionID, tc, result, nil, "cancelled")
				return result, nil
			}
			previous := env.RecordFileMutation
			env.RecordFileMutation = a.recordFileMutation
			defer func() { env.RecordFileMutation = previous }()
		}
		if tc.Name == "read" || tc.Name == "grep" {
			previous := env.RecordFileObservation
			env.RecordFileObservation = func(paths ...string) {
				a.callObservationPaths = append(a.callObservationPaths, paths...)
			}
			defer func() { env.RecordFileObservation = previous }()
		}
		var restored, restoredID string
		if tc.Name == "keep_result" {
			// Delegated calls must not retrieve output from the host session.
			if stack, _ := ctx.Value(extensionToolCallStackKey{}).([]string); len(stack) == 0 {
				previous := env.RestoreCommandResult
				env.RestoreCommandResult = func(id string) error {
					var err error
					restored, err = a.commandResult(id)
					restoredID = id
					return err
				}
				defer func() { env.RestoreCommandResult = previous }()
			}
		}
		if tc.Name == tools.ToolRunEvals {
			// Extension grants do not delegate the session's tool set.
			if stack, _ := ctx.Value(extensionToolCallStackKey{}).([]string); len(stack) == 0 {
				env.RunEvals = a.evalRunnerWithDesktop(mode, env, a.desktopLimit(tc))
				env.PrepareBackgroundEval = func() (tooling.EvalRunner, error) {
					return a.prepareBackgroundEval(mode, env)
				}
				defer func() { env.RunEvals, env.PrepareBackgroundEval = nil, nil }()
			}
		}
		result, execErr = a.registry.Execute(ctx, tc.Name, tc.InputJSON, env)
		if execErr == nil && restored != "" {
			// The original run_command limits already applied. Do not truncate
			// the retained output again with the generic keep_result limit.
			result = restored
			a.callRestoredCommandID = restoredID
		}
		answered()
		if tc.Name == "question" {
			a.publishExtensionEvent("question.answered", map[string]any{"session_id": sessionID, "call_id": tc.ID, "answered": execErr == nil})
		}
	}
	ranFor = time.Since(started)
	outcome = ToolOutcomeOK
	if execErr != nil {
		outcome = ToolOutcomeError
	}
	return a.completeToolCall(ctx, sessionDir, sessionID, tc, hookRes, mode, result, execErr, ranFor)
}

func (a *Agent) recordFileMutation(paths ...string) {
	for _, path := range paths {
		if abs, err := filepath.Abs(path); err == nil {
			a.callMutationPaths = append(a.callMutationPaths, abs)
		}
	}
}

type toolPermissionDecision struct {
	required, forced, transferFiles    bool
	safetyNote, safetyRefusal, blocked string
	canvasEdit                         *toolcanvas.PreparedEdit
	canvasGrant                        string
	canvasError                        error
}

func (a *Agent) toolPermission(ctx context.Context, tc llm.ToolCall, env *tools.Env, mode string, hookRes preToolUseOutcome, skipPermission bool) toolPermissionDecision {
	// Check if tool requires permission.
	tool, ok := a.registry.Get(tc.Name)
	requiresPerm := (ok && tool.RequiresPermission) || a.desktopLimit(tc) > 0

	var sessCmdGrants, sessWriteGrants, sessHTTPGrants []string
	// A restricted turn is not the turn of whoever granted "always allow":
	// the grants of the session stay with the people who gave them.
	askAlways := askAlwaysTurn(a.state)
	if st := sessionStatePtr(a.state); st != nil && !askAlways {
		sessCmdGrants = st.GetPermissionCommandGrants()
		sessWriteGrants = st.GetPermissionWriteGrants()
		sessHTTPGrants = st.GetPermissionHTTPGrants()
	}

	if tc.Name == toolcanvas.ToolEdit {
		d := canvasEditPermission(ctx, tc, env, hookRes, askAlways, skipPermission, sessWriteGrants)
		return a.interceptCanvasEditPermission(ctx, mode, env.PermissionMode, tc, d, askAlways || hookRes.ask)
	}

	if tc.Name == "run_command" {
		switch env.PermissionMode {
		case config.PermModeBypass:
			requiresPerm = false
		case config.PermModeAcceptEdits:
			cmd := permission.ExtractRunCommand(tc.InputJSON)
			if permission.CommandAllowedWithSession(env, sessCmdGrants, cmd) {
				requiresPerm = false
			} else {
				requiresPerm = true
			}
		default: // ask
			cmd := permission.ExtractRunCommand(tc.InputJSON)
			if permission.CommandAllowedWithSession(env, sessCmdGrants, cmd) {
				requiresPerm = false
			} else {
				requiresPerm = true
			}
		}
	} else if tc.Name == toolweb.ToolHTTPRequest {
		// The gate decides on where the request goes and on what it carries
		// beyond that - files, a proxy, an unchecked certificate, a file it
		// writes - so an approved origin never approves an upload by itself.
		requiresPerm = !permission.HTTPRequestAllowedWithSession(env, sessHTTPGrants, tc.InputJSON)
	} else if configWriteTool(tc.Name) {
		// Committing or rolling back the agent's own configuration can start
		// new MCP processes and change the permission policy itself, so
		// accept_edits does NOT auto-approve it the way it approves project
		// file writes. Only the explicit bypass mode skips the prompt.
		requiresPerm = env.PermissionMode != config.PermModeBypass
	} else if filesystemWriteTool(tc.Name) {
		switch env.PermissionMode {
		case config.PermModeBypass:
			requiresPerm = false
		case config.PermModeAcceptEdits:
			// accept_edits approves the edits of the project. A write into
			// the agent's home (hooks.json, mcp.json, config.yaml, the trust
			// receipts) or anywhere outside the workspace reaches what
			// config_commit asks about, and one into git's own directory
			// (hooks, core.sshCommand) runs at the next git command, so they
			// ask too.
			keys := permission.WriteGrantKeys(tc.Name, tc.InputJSON, env.CWD)
			if permission.AllWriteKeysGranted(sessWriteGrants, keys) {
				requiresPerm = false
			} else {
				requiresPerm = !a.writeStaysInWorkspace(tc, env.CWD)
			}
		default: // ask
			keys := permission.WriteGrantKeys(tc.Name, tc.InputJSON, env.CWD)
			if permission.AllWriteKeysGranted(sessWriteGrants, keys) {
				requiresPerm = false
			} else {
				requiresPerm = true
			}
		}
	}

	// A hook's allow skips the prompt; its ask forces one even in a mode that
	// would auto-approve.
	if hookRes.allow && !askAlways {
		requiresPerm = false
	}
	if hookRes.ask {
		requiresPerm = true
	}
	transferFiles := tools.SubagentCallTransfersFiles(tc.Name, tc.InputJSON)
	if transferFiles {
		requiresPerm = true
	}

	d := toolPermissionDecision{required: requiresPerm, forced: hookRes.ask || transferFiles, transferFiles: transferFiles}
	if skipPermission || hookRes.allow || hookRes.ask || transferFiles || askAlways {
		return d
	}
	subject, command := commandSafetySubject(tc.Name, tc.InputJSON, env)
	check := a.cfg.Decisions.Enabled && command && !commandAllowlisted(tc, env, sessCmdGrants)
	if !check && !requiresPerm && (!ok || !tool.RequiresPermission) {
		return d
	}
	if a.interceptPermission(ctx, mode, env.PermissionMode, tc, &d, check, nil) || !check || ctx.Err() != nil {
		return d
	}
	verdict := a.classifyCommand(ctx, subject)
	d.required, d.forced = !verdict.safe, !verdict.safe
	if !verdict.safe {
		d.safetyNote = "Safety check: " + verdict.reason + "."
		d.safetyRefusal = verdict.refusal()
	}
	if ctx.Err() == nil {
		a.interceptPermission(ctx, mode, env.PermissionMode, tc, &d, true, &verdict)
	}
	return d
}

// completeToolCall closes one tool call: PostToolUse feedback and the
// PreToolUse context travel with the result, then the outcome is persisted and
// announced. Shared by a local run and a ToolExecute handler's external run.
func (a *Agent) completeToolCall(ctx context.Context, sessionDir, sessionID string, tc llm.ToolCall, hookRes preToolUseOutcome, mode string, result string, execErr error, ranFor time.Duration) (string, error) {
	// PostToolUse (or PostToolUseFailure) feedback and the PreToolUse
	// context travel with the result, so the model reads them next to the
	// output they refer to.
	feedback := a.runPostToolUseHooks(ctx, tc, result, execErr, ranFor, mode)
	a.callHasHookText = feedback != "" || len(hookRes.context) > 0
	if feedback != "" {
		if execErr != nil {
			execErr = fmt.Errorf("%w\n\n%s", execErr, feedback)
		} else {
			result = joinHookText(result, feedback)
		}
	}
	if len(hookRes.context) > 0 {
		text := hookContextText(hookRes.context)
		if execErr != nil {
			execErr = fmt.Errorf("%w\n\n%s", execErr, text)
		} else {
			result = joinHookText(result, text)
		}
	}

	status := "completed"
	if tc.Name == llm.CodexClockSleep && ctx.Err() != nil && errors.Is(execErr, ctx.Err()) {
		status = "cancelled"
	} else if execErr != nil {
		status = "failed"
	}
	a.finishToolCall(sessionDir, sessionID, tc, result, execErr, status)
	return result, execErr
}

// toolResultMessage is the transcript row of a tool call's outcome: the output,
// or the error, and the rules the call brought into play for the first time
// (toolCallRules). The rules travel whatever the outcome: a denied or failed
// call was still aimed at that path.
func toolResultMessage(tc llm.ToolCall, result string, execErr error, callRules string) llm.Message {
	content := result
	if execErr != nil {
		content = fmt.Sprintf("error: %v", execErr)
	}
	return llm.Message{
		Role:       llm.RoleTool,
		Content:    content,
		ToolCallID: tc.ID,
		Rules:      callRules,
	}
}

// finishToolCall persists the outcome of one tool call and publishes the final
// tool_call_update: the normal completed/failed path and the mode refusal
// (status cancelled, result carrying the refusal text) share it so the
// transcript, the tool_calls store, and the preview stay consistent.
func (a *Agent) finishToolCall(sessionDir, sessionID string, tc llm.ToolCall, result string, execErr error, status string) {
	a.finishToolCallWithDisplay(sessionDir, sessionID, tc, result, execErr, status, a.callDisplay, a.callData)
}

func (a *Agent) finishDiscardedToolCall(sessionDir, sessionID string, tc llm.ToolCall, result string) {
	// This call never ran. The agent's display and data may still belong to the previous call.
	a.finishToolCallWithDisplay(sessionDir, sessionID, tc, result, nil, "failed", nil, nil)
}

func (a *Agent) finishToolCallWithDisplay(sessionDir, sessionID string, tc llm.ToolCall, result string, execErr error, status string, display, data json.RawMessage) {
	defer func() { a.callWallpaper = nil }()
	var todoPlanSnapshot []acp.PlanEntry
	if status == "completed" {
		todoPlanSnapshot = todoPlanSnapshotAfterToolCall(tc.Name, a.state, execErr)
	}

	if sessionDir != "" && strings.TrimSpace(tc.ID) != "" {
		finalText := result
		if execErr != nil {
			finalText = fmt.Sprintf("error: %v", execErr)
		}
		_ = session.WriteToolCallResult(sessionDir, tc.ID, finalText)
		_ = session.MarkToolCallFinished(sessionDir, tc.ID, tc.Name, a.toolKind(tc.Name), status)
		if len(display)+len(data) > 0 {
			_ = session.WriteToolCallDisplay(sessionDir, tc.ID, display, data)
		}
		if len(todoPlanSnapshot) > 0 {
			_ = session.WriteToolCallPlanSnapshot(sessionDir, tc.ID, todoPlanSnapshot)
		}
	}

	payload := result
	if execErr != nil {
		payload = fmt.Sprintf("error: %v", execErr)
	}
	var content []acp.ToolCallResultItem
	var previewMeta map[string]interface{}
	if strings.TrimSpace(payload) != "" {
		display, meta := session.PreviewToolResultForSessionUpdate(tc.Name, payload)
		previewMeta = meta
		content = []acp.ToolCallResultItem{
			{Type: "content", Content: acp.ContentBlock{Type: "text", Text: display}},
		}
	}
	if len(todoPlanSnapshot) > 0 {
		if previewMeta == nil {
			previewMeta = map[string]interface{}{}
		}
		coddyMeta, _ := previewMeta["coddy"].(map[string]interface{})
		if coddyMeta == nil {
			coddyMeta = map[string]interface{}{}
			previewMeta["coddy"] = coddyMeta
		}
		coddyMeta["todoPlan"] = todoPlanSnapshot
	}
	if status == "completed" && execErr == nil {
		if tc.Name == tools.WallpaperSetToolName && a.callWallpaper != nil {
			previewMeta = wallpaperProposalMeta(previewMeta, *a.callWallpaper)
		}
		if tc.Name == tools.ShareFileToolName {
			if artifact, ok := sharedArtifact(sessionDir, result); ok {
				previewMeta = sharedArtifactMeta(previewMeta, sessionID, artifact)
			}
		}
		// The pictures the call returned (read or MCP), for
		// the surfaces that preview them: the web UI on the call's row, a
		// Telegram chat as photos. After a reload they come from the result
		// message itself, which keeps them.
		previewMeta = session.ToolImagesMeta(previewMeta, toolImagesForSurfaces(sessionID, a.callImages))
	}

	previewMeta = toolDisplayMeta(previewMeta, display, data)

	// The digest of the whole result, not of the preview the update carries:
	// the session supervisor tells a repeated call that returned the same
	// thing from one whose output changed past the preview's lines.
	if payload != "" {
		if previewMeta == nil {
			previewMeta = map[string]interface{}{}
		}
		coddyMeta, _ := previewMeta["coddy"].(map[string]interface{})
		if coddyMeta == nil {
			coddyMeta = map[string]interface{}{}
			previewMeta["coddy"] = coddyMeta
		}
		coddyMeta[session.ToolResultDigestMetaKey] = session.ToolResultDigest(payload)
	}

	a.publishExtensionEvent("tool.finished", map[string]any{"session_id": sessionID, "name": tc.Name, "call_id": tc.ID, "status": status})
	_ = a.updateSender().SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
		SessionUpdate: acp.UpdateTypeToolCallUpdate,
		ToolCallID:    tc.ID,
		Status:        status,
		Content:       content,
		Meta:          previewMeta,
	})
}

func todoPlanSnapshotAfterToolCall(toolName string, state SessionState, execErr error) []acp.PlanEntry {
	if execErr != nil || state == nil {
		return nil
	}
	switch toolName {
	case todo.ToolNameItemUpdate, todo.ToolNamePlanReplace:
		entries := state.GetPlan()
		if len(entries) == 0 {
			return nil
		}
		return append([]acp.PlanEntry(nil), entries...)
	default:
		return nil
	}
}

// mcpToolDefinitions converts the tools of connected MCP clients into LLM
// tool definitions, hiding entries the filter disallows. Shared by the main
// prompt path and the permission-resume path.
func mcpToolDefinitions(clients []*mcp.Client, allowed func(server, tool string) bool) []llm.ToolDefinition {
	var defs []llm.ToolDefinition
	for _, client := range clients {
		for _, t := range client.Tools() {
			if !allowed(client.Name(), t.Name) {
				continue
			}
			defs = append(defs, t.ToLLMToolDefinition(client.Name()))
		}
	}
	return defs
}

// callMCPTool routes a tool call to the appropriate MCP client. Disabled
// tools are rejected here too so stale history cannot invoke them.
func (a *Agent) callMCPTool(ctx context.Context, serverName, toolName, argsJSON string) (string, error) {
	if allowed := a.state.GetMCPToolFilter(); !allowed(serverName, toolName) {
		return "", fmt.Errorf("MCP tool %s__%s is disabled", serverName, toolName)
	}
	for _, client := range a.state.GetMCPClients() {
		if client.Name() == serverName {
			result, err := client.CallToolResult(ctx, toolName, argsJSON)
			if err != nil {
				return "", err
			}
			// The pictures go the way a read's do (tool_images.go), checked
			// against what every provider takes and told by their content;
			// one no provider would take is named in the result instead.
			// A picture keeps the number of its block in the result.
			var kept, notes []string
			for _, img := range result.Images {
				data, mimeType, err := fstools.PrepareImageForModel(img.Data)
				if err != nil {
					// A picture no model would take still reaches the agent,
					// as a file it can open (and, say, scale down).
					note := fmt.Sprintf("[MCP image %d omitted: %v]", img.Index, err)
					if path, saveErr := session.SaveToolFileAsset(a.state.GetPersistedSessionDir(),
						fmt.Sprintf("%s-%s-image-%d", serverName, toolName, img.Index), img.MIMEType, img.Data); saveErr == nil {
						note = fmt.Sprintf("[MCP image %d omitted: %v; the data is kept as %s]", img.Index, err, path)
					}
					notes = append(notes, note)
					continue
				}
				name := fmt.Sprintf("%s-%s-%d%s", serverName, toolName, img.Index, session.ToolImageExt(mimeType))
				if err := a.recordToolImage(name, mimeType, data); err != nil {
					return "", err
				}
				kept = append(kept, fmt.Sprintf("[MCP image %d: %s]", img.Index, name))
			}
			// A file no model is shown is kept with the session, where the
			// agent can open it, and named in the result.
			for _, f := range result.Files {
				notes = append(notes, a.keepToolFile(serverName, toolName, f))
			}
			lines := []string{result.Text}
			if strings.TrimSpace(result.Text) == "" {
				// A result with no text of its own still says what it
				// returned: an empty tool result shows nothing in the console
				// or an editor, and not every provider takes one.
				lines = kept
			}
			lines = append(lines, notes...)
			var text []string
			for _, line := range lines {
				if line != "" {
					text = append(text, line)
				}
			}
			return strings.Join(text, "\n"), nil
		}
	}
	return "", fmt.Errorf("MCP server not found: %s", serverName)
}

// currentToolDefinitions is the tool set a request carries: what the session
// could call in the mode (sessionToolDefinitions), narrowed by the toolset the
// session runs with (toolsets.go). It is resolved on every call, so a switch of
// the model or of the toolset changes the set from the next request.
func (a *Agent) currentToolDefinitions(mode string) []llm.ToolDefinition {
	defs := a.availableToolDefinitions(mode)
	if a.catalog == nil {
		return defs
	}
	name := a.catalog.discoveryName()
	allowed := false
	if name != "" {
		_, refused := a.toolCallRefused(mode, name)
		allowed = !refused
		if st := sessionStatePtr(a.state); st != nil {
			allowed = allowed && st.GetTurnRestriction().Allows(name)
		}
	}
	return a.catalog.project(defs, allowed)
}

// Internal dispatch and child agents need the actual tools, independent of
// which descriptions the model has requested so far.
func (a *Agent) availableToolDefinitions(mode string) []llm.ToolDefinition {
	ts := a.activeToolset()
	defs := filterToolDefsByToolset(a.sessionToolDefinitions(mode), ts)
	if st := sessionStatePtr(a.state); st != nil && (a.catalog != nil || st.ReadOnlyWorkspaceGroup() || st.WorkspaceTab() != nil) {
		restriction := st.GetTurnRestriction()
		filtered := defs[:0]
		for _, def := range defs {
			if restriction.Allows(def.Name) {
				filtered = append(filtered, def)
			}
		}
		defs = filtered
	}
	if !toolsetAllows(ts, session.SubagentPeersToolName) {
		defs = withoutSiblingTools(defs)
	}
	return defs
}

func withoutSiblingTools(defs []llm.ToolDefinition) []llm.ToolDefinition {
	filtered := defs[:0]
	for _, d := range defs {
		if !isSiblingTool(d.Name) {
			filtered = append(filtered, d)
		}
	}
	return filtered
}

// sessionToolDefinitions is the tool set of the session in a mode before the
// model's lists apply: the mode's allowlist, the registry as the
// configuration leaves it, MCP tools and, in a child, its effective set.
func (a *Agent) sessionToolDefinitions(mode string) []llm.ToolDefinition {
	defs := a.inheritableToolDefinitions(mode)
	if a.codexPersistent() {
		defs = append(defs, a.modeToolDefinitions(mode, persistentTools())...)
	}
	if !a.canUseSiblingTools() {
		return withoutSiblingTools(defs)
	}
	return defs
}

// inheritableToolDefinitions includes child-only tools in the spawn candidates;
// mode, registry and definition restrictions still apply.
func (a *Agent) inheritableToolDefinitions(mode string) []llm.ToolDefinition {
	available := a.registry.AllToolDefinitions()
	if a.configReloader == nil {
		// Without a runtime reloader the staged config flow cannot commit, so
		// the whole editing family is hidden; config_get stays read-only.
		filtered := available[:0]
		for _, definition := range available {
			switch definition.Name {
			case "config_set", "config_changes", "config_commit", "config_revert", "config_rollback":
			default:
				filtered = append(filtered, definition)
			}
		}
		available = filtered
	}
	defs := a.modeToolDefinitions(mode, available)
	if a.workspaceSwitcher == nil || a.subagent != nil {
		filtered := defs[:0]
		for _, def := range defs {
			if def.Name != tools.ToolWorktreeOpen && def.Name != tools.ToolWorktreeExit {
				filtered = append(filtered, def)
			}
		}
		defs = filtered
	}
	if !a.canSteerOwnSubagent(mode) {
		filtered := defs[:0]
		for _, d := range defs {
			if d.Name != tools.ToolSubagentSteer {
				filtered = append(filtered, d)
			}
		}
		defs = filtered
	}
	if a.modeAllowsMCP(mode) {
		defs = append(defs, mcpToolDefinitions(a.state.GetMCPClients(), a.state.GetMCPToolFilter())...)
	}
	if a.subagent != nil {
		filtered := defs[:0]
		for _, def := range defs {
			if def.Name != tools.ShareFileToolName && def.Name != tools.WallpaperSetToolName {
				filtered = append(filtered, def)
			}
		}
		defs = filtered
		// An empty effective set means no tools at all, not "unrestricted" as
		// the nil ToolSet would read; the spawn refuses such a set up front,
		// this keeps a replayed or restored child honest too.
		if len(a.subagent.Tools) == 0 {
			return nil
		}
		defs = FilterToolDefinitions(defs, ToolSet(a.subagent.Tools))
	} else if !a.canSpawnInMode(mode) {
		// spawn_agent is registered whenever the feature is on; a surface with no
		// runtime (a scheduled run), a session at the depth limit or an ask-mode
		// turn must not advertise it.
		filtered := make([]llm.ToolDefinition, 0, len(defs))
		for _, d := range defs {
			if d.Name != tools.ToolSpawnAgent {
				filtered = append(filtered, d)
			}
		}
		defs = filtered
	}
	return defs
}

func (a *Agent) buildTurnMessages(sys *systemPromptBuild) []llm.Message {
	msgs := a.buildMessages(sys.Content)
	msgs[0].DynamicSystem = sys.DynamicSystem
	return msgs
}

// buildMessages constructs the message slice to send to the LLM.
// The most recent user message is augmented with bodies of any explicitly invoked (/name) skills
// so the LLM sees the full skill instructions immediately before the user's request.
// The stored history content is never modified — only the slice sent to the LLM differs.
func (a *Agent) buildMessages(systemPrompt string) []llm.Message {
	// After a compaction only the last summary and the messages after it are
	// replayed to the LLM; earlier history stays in the transcript for the UI.
	// Tool result eviction (read, grep and the listing tools) is applied at the
	// provider.Stream send boundary (see runReActLoop), not here, so the working
	// message slice keeps full content while the projection sent to the model
	// is pruned. A message is
	// replayed exactly as it was stored: what a /skill or an @mention brought
	// was written into it when it was sent (mentions.go), so no request
	// rewrites an earlier message and the provider's cached prefix holds.
	filtered := llmHistoryMessages(session.MessagesForLLM(a.state.GetMessages()))
	repaired, _ := session.RepairMissingToolResults(filtered)
	if a.log != nil {
		if issues := session.ValidateToolPairing(repaired); len(issues) > 0 {
			a.log.Warn("unrepairable tool-call pairing in LLM history",
				"session", a.state.GetID(), "issues", issues)
		} else if len(repaired) != len(filtered) {
			a.log.Info("repaired missing tool results in LLM history",
				"session", a.state.GetID(), "inserted", len(repaired)-len(filtered))
		}
	}
	msgs := make([]llm.Message, 0, len(repaired)+1)
	msgs = append(msgs, llm.Message{Role: llm.RoleSystem, Content: systemPrompt})
	msgs = append(msgs, repaired...)
	return msgs
}

// llmHistoryMessages is the window of a session as the model reads it back:
// the UI-only rows dropped, the assistant text stripped the way a continued
// answer needs it, and the two messages a recovery left in a row folded into
// one. A compaction builds the same list when it repeats the turn's own
// request (compact_cached.go), so both agree on the bytes the provider cached.
func llmHistoryMessages(history []llm.Message) []llm.Message {
	// UI-only rows (a bare plan document between a call and its result) must be
	// out of the analysis: they would cut a batch's contiguous result chain and
	// make a healthy pair look misplaced.
	filtered := make([]llm.Message, 0, len(history))
	// afterTruncated: the last assistant message kept so far stops partway, so
	// the one that follows goes on from it and keeps the whitespace it starts with.
	afterTruncated := false
	for _, m := range history {
		if isLLMHistoryMessage(m) {
			m.CutOffTool = nil
			if m.Role == llm.RoleAssistant {
				m.Content = session.StripAssistantContent(m.Content, afterTruncated, m.Truncated)
				// A step that came back empty stays in the transcript, where the
				// user watched it think, but says nothing the model could read
				// back; replayed, it makes two assistant turns in a row, which chat
				// templates that insist on alternation refuse. Dropped by this
				// rule from every history built here, the same way each time, the
				// requests of a turn and the next turn's agree on the prefix.
				if repliesNothing(m) {
					continue
				}
				afterTruncated = m.Truncated
			} else {
				afterTruncated = false
			}
			filtered = append(filtered, m)
		}
	}
	// What the recoveries left as two assistant messages in a row goes out as one,
	// the same way each time (foldSplitAnswers).
	return foldSplitAnswers(filtered)
}

func formatToolPairingIssues(issues []session.ToolPairingIssue) string {
	parts := make([]string, 0, len(issues))
	for _, issue := range issues {
		parts = append(parts, fmt.Sprintf("%s at message %d (call %q)", issue.Kind, issue.MessageIndex, issue.ToolCallID))
	}
	return strings.Join(parts, "; ")
}

// invokedSkillBlocks returns an attachment carrying the body of every skill
// the typed text invokes as /name. It rides in the message that invoked it,
// written once, so the next turn replays the same bytes rather than a message
// that lost the body it was sent with.
func invokedSkillBlocks(text string, allSkills []*skills.Skill, managedDir string) []acp.ContentBlock {
	var out []acp.ContentBlock
	for _, inv := range invokedSkills(text, allSkills) {
		n, sk := inv.name, inv.skill
		if strings.TrimSpace(sk.Content) == "" {
			continue
		}
		body := skillBodyForModel(sk, managedDir)
		out = append(out, acp.ContentBlock{Type: acp.ContentTypeResource, Resource: &acp.Resource{
			URI:      "skill:" + n,
			MimeType: "text/markdown; charset=utf-8",
			Text:     body,
			Mention:  &acp.ResourceMention{Kind: mention.KindSkill, Name: n},
		}})
	}
	return out
}

// skillBodyForModel is the text a model reads of a skill it was handed, by a
// /name invocation or by load_skill: the body, headed by the folder the skill
// lives in when it is a SKILL.md folder on disk. A skill names its own files
// (scripts/, references/) by relative path, and neither the attachment nor the
// tool result says where SKILL.md was read from; without the line a model goes
// searching the disk for them. A skill read out of the binary has no folder.
//
// A skill served out of the binary has no folder of its own, but the standard
// delivery writes the same skill into managedDir: when that copy is on disk,
// its folder is the one named.
func skillBodyForModel(sk *skills.Skill, managedDir string) string {
	body := strings.TrimSpace(sk.Content)
	if body == "" || !strings.EqualFold(filepath.Base(sk.FilePath), "SKILL.md") {
		return body
	}
	dir := filepath.Dir(sk.FilePath)
	if skills.SkillReadonly(sk) {
		if managedDir == "" {
			return body
		}
		dir = filepath.Join(managedDir, filepath.Base(dir))
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
			return body
		}
	}
	return "Skill directory: " + dir + "\n\n" + body
}

// managedSkillsDir is where the standard delivery writes the skills it hands
// over, "" without a configuration.
func (a *Agent) managedSkillsDir() string {
	if a.cfg == nil {
		return ""
	}
	return a.cfg.Skills.ManagedDir(a.cfg.Paths.Home)
}

// invokedSkill is one skill a prompt invokes, under the name it was invoked by.
type invokedSkill struct {
	name  string
	skill *skills.Skill
}

// invokedSkills resolves the /name tokens of the typed text to skills, in the
// order they appear.
func invokedSkills(text string, allSkills []*skills.Skill) []invokedSkill {
	if len(allSkills) == 0 {
		return nil
	}
	names := skills.ParseInvokedCommandNames(text)
	if len(names) == 0 {
		return nil
	}
	idx := skills.SkillBySlashName(allSkills)
	var out []invokedSkill
	for _, n := range names {
		if sk, ok := idx[n]; ok {
			out = append(out, invokedSkill{name: n, skill: sk})
		}
	}
	return out
}

// applySkillSettings runs the rest of the turn on the model and reasoning
// level a skill's frontmatter names, whether the operator invoked the skill
// or the model loaded it. A setting the turn already holds - the operator's
// --once, the model's own switch - is not overridden, and a value the
// configuration cannot honour is logged and skipped: a skill never fails the
// turn it helps.
func (a *Agent) applySkillSettings(ctx context.Context, name string, sk *skills.Skill) {
	if sk == nil || a.subagent != nil || (sk.Model == "" && sk.Reasoning == "") {
		return
	}
	ap := a.settings()
	if ap == nil {
		return
	}
	ch := session.SettingsChange{Source: session.SettingsSourceSkill + name}
	if m := sk.Model; m != "" && a.state.TurnSetting(session.SettingModel) == "" {
		ch.Model = &m
	}
	if r := sk.Reasoning; r != "" && a.state.TurnSetting(session.SettingReasoning) == "" {
		ch.Reasoning = &r
	}
	if ch.Empty() {
		return
	}
	if _, err := ap.ApplyTurnSettings(ctx, a.state.GetID(), ch); err != nil {
		a.log.Warn("skill frontmatter settings skipped", "skill", name, "error", err)
	}
}

// typedText is what the user wrote: the text blocks of a prompt, without the
// attachments resolved for it, so a "/name" inside an attached file invokes
// nothing.
func typedText(blocks []acp.ContentBlock) string {
	var parts []string
	for _, b := range blocks {
		if b.Type == acp.ContentTypeText {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// repliesNothing reports an assistant message that has no text, no tool call
// and no signed reasoning. Unsigned thinking is never sent back for such a
// message (an OpenAI-compatible request carries reasoning only next to tool
// calls), so nothing of it would reach the provider but an empty turn. Signed
// reasoning is what Anthropic, Codex and Devin replay, so a message carrying it
// stays in the history.
func repliesNothing(m llm.Message) bool {
	return m.Role == llm.RoleAssistant && strings.TrimSpace(m.Content) == "" &&
		len(m.ToolCalls) == 0 && m.ReasoningSignature == "" && m.ResponsesReplay == nil
}

func isLLMHistoryMessage(m llm.Message) bool {
	if m.PlanDocument != nil && strings.TrimSpace(m.Content) == "" && len(m.ToolCalls) == 0 && strings.TrimSpace(m.Reasoning) == "" {
		return false
	}
	return true
}

// sendPlan sends the plan update to the client.
func (a *Agent) sendPlan(sessionID string, entries []acp.PlanEntry) error {
	return a.server.SendSessionUpdate(sessionID, acp.PlanUpdate{
		SessionUpdate: acp.UpdateTypePlan,
		Entries:       entries,
	})
}

// reasoningForStorage picks the reasoning text and signature to persist on an assistant message.
// When the provider signs the reasoning (Anthropic extended thinking), the exact unmodified text
// must be stored so the signature validates on replay; otherwise the trimmed text is used for display.
func reasoningForStorage(trimmed, exact string, response *llm.Response) (text, signature string) {
	if response != nil && response.ResponsesReplay != nil {
		return response.Reasoning, ""
	}
	if response != nil && response.ReasoningSignature != "" {
		return exact, response.ReasoningSignature
	}
	return trimmed, ""
}

// llmTransport pairs a provider with the transport it was built for. The ReAct
// loop needs the distinction: a provider for a model with stream: false answers
// in one piece after the whole completion is generated, so guards that expect
// chunks to arrive progressively do not apply to it.
type llmTransport struct {
	provider  llm.Provider
	streaming bool
	// model is the models[].model the transport was built for: the name an
	// answer it wrote is stored under, whatever the session switched to while
	// the answer streamed (#362).
	model string
	// key is transportKey as the build read it, and rev the settings revision
	// read before it: a change that lands after the build, even before the
	// first request, moves the revision past rev and makes the loop compare.
	key string
	rev uint64
	// agent marks a model served by a local ACP agent (providers[].type:
	// acp). Its context is the agent's own: the loop records no provider
	// input count for it and runs no automatic compaction, and arms no
	// first-token timer, whose budget the agent's start, handshake and the
	// replay of a history into a new session would spend.
	agent bool
	// in is the input this transport's provider was built from, reasoning
	// level included. A side call over the same context (the prompt
	// suggestion) reuses it, so its request differs from the turn's in
	// nothing the provider's prompt cache keys on.
	in             llm.ProviderInput
	config         *config.Config // snapshot used to build in, even if the agent later reloads config
	mayFallback    bool
	fallbackInputs map[string]llm.ProviderInput
	// Only the accepted, explicitly configured model can establish a budget.
	evictionWindow int
	// commandRecovery enables previews when the request offers keep_result.
	commandRecovery bool
}

func (t llmTransport) forCandidate(cand llm.FallbackCandidate) llmTransport {
	t.provider = cand.Provider
	if in, ok := t.fallbackInputs[cand.Model]; ok {
		t.model, t.in = cand.Model, in
		t.streaming = !in.DisableStream
		t.agent = in.Type == "acp" || in.Type == config.CursorProviderType
	}
	return t
}

func memoryACPModelError(model string) error {
	return fmt.Errorf("the memory subagent cannot use ACP-backed model %q; set memory.model to a non-ACP model", model)
}

func (a *Agent) memoryUsesACPModel(model string) bool {
	return a.subagent != nil && a.subagent.Kind == session.SubagentKindMemory && a.cfg.ModelRunsACPAgent(model)
}

// getProvider creates the LLM provider for the given mode.
func (a *Agent) getProvider(mode string) (llmTransport, error) {
	rev := a.state.SettingsRevision()
	modelID := a.state.EffectiveModelID(a.cfg)
	if modelID == "" {
		return llmTransport{}, fmt.Errorf("no model configured: set agent.model in config.yaml or pass a model explicitly")
	}
	if a.memoryUsesACPModel(modelID) {
		return llmTransport{}, memoryACPModelError(modelID)
	}

	rm, err := a.cfg.ResolveLLM(modelID)
	if err != nil {
		return llmTransport{}, err
	}

	mk := a.providerFactory
	if mk == nil {
		mk = llm.NewProvider
	}
	reasoning := a.state.EffectiveReasoning(a.cfg)
	in := a.childProviderInput(a.turnProviderInputWithReasoning(rm, reasoning))
	var window int
	if ent := a.cfg.FindModelEntry(modelID); ent != nil {
		window = ent.MaxContextTokens
	}
	provider, err := mk(in)
	if err != nil {
		return llmTransport{}, err
	}
	provider, fallbackInputs := a.withChildFallbacks(provider, modelID, mk)
	mayFallback := llm.HasFallbackCandidates(provider)
	if mayFallback {
		window = 0 // The projection is reused unchanged if the primary fails.
	}
	tier := ""
	if in.ServiceTier != nil {
		tier = *in.ServiceTier
	}
	return llmTransport{
		provider:       provider,
		streaming:      rm.Stream,
		model:          modelID,
		key:            modelID + "|" + reasoning + "|" + tier,
		rev:            rev,
		agent:          rm.ProviderType == "acp" || rm.ProviderType == config.CursorProviderType,
		in:             in,
		config:         a.cfg,
		mayFallback:    mayFallback,
		fallbackInputs: fallbackInputs,
		evictionWindow: window,
	}, nil
}

// settingsApplier is the manager's setter for session settings. The agent
// reaches it through its subagent runtime, which is the manager on every
// surface; without one (a bare agent in a test) the state is written directly.
type settingsApplier interface {
	ApplySessionSettings(ctx context.Context, sessionID string, ch session.SettingsChange) (acp.SessionSettings, error)
	ApplyTurnSettings(ctx context.Context, sessionID string, ch session.SettingsChange) (acp.SessionSettings, error)
}

// settings returns the manager's setter, or nil when the agent runs without one.
func (a *Agent) settings() settingsApplier {
	if ap, ok := a.subagentRuntime.(settingsApplier); ok {
		return ap
	}
	return nil
}

// switchModel backs a user-requested change through the switch_model tool:
// the model and reasoning level apply for the rest of the turn or session. It goes
// through the manager's setter like the operator's command, so it is checked
// against the configuration, logged and shown on every surface; the loop
// builds the new transport before its next request.
func (a *Agent) switchModel(ctx context.Context, req tooling.ModelSwitch) (string, error) {
	ap := a.settings()
	if ap == nil {
		return "", fmt.Errorf("switch_model is not available in this session")
	}
	ch := session.SettingsChange{Source: session.SettingsSourceModel}
	if req.Model != "" {
		ch.Model = &req.Model
	}
	if req.Reasoning != "" {
		ch.Reasoning = &req.Reasoning
	}
	scope := "for the rest of this turn"
	var err error
	if req.Session {
		scope = "for the rest of the session"
		_, err = ap.ApplySessionSettings(ctx, a.state.GetID(), ch)
	} else {
		_, err = ap.ApplyTurnSettings(ctx, a.state.GetID(), ch)
	}
	if err != nil {
		return "", err
	}
	model := a.state.EffectiveModelID(a.cfg)
	reasoning := a.state.EffectiveReasoning(a.cfg)
	if reasoning == "" {
		reasoning = "none offered"
	}
	return fmt.Sprintf("Switched %s: model %s, reasoning %s. It applies from your next request.", scope, model, reasoning), nil
}

// controlGoal adapts the tool's string actions to the manager's typed /goal
// command. A main session owns its goal; a child has no goal of its own.
func (a *Agent) controlGoal(ctx context.Context, req tooling.GoalControl) (string, error) {
	runtime, ok := a.subagentRuntime.(interface {
		ControlGoal(context.Context, string, session.GoalCommand) (string, error)
	})
	if !ok {
		return "", fmt.Errorf("session_goal is not available in this runtime")
	}
	cmd := session.GoalCommand{
		Objective: req.Objective,
		Model:     req.Model,
		Reasoning: req.Reasoning,
		ThenFile:  req.ThenFile,
	}
	switch req.Action {
	case "show":
		cmd.Kind = session.GoalCommandShow
	case "set":
		cmd.Kind = session.GoalCommandSet
	case "pause":
		cmd.Kind = session.GoalCommandPause
	case "resume":
		cmd.Kind = session.GoalCommandResume
	case "clear":
		cmd.Kind = session.GoalCommandClear
	default:
		return "", fmt.Errorf("unknown goal action %q", req.Action)
	}
	if req.Action != "set" && (req.Objective != "" || req.ThenFile != "") {
		return "", fmt.Errorf("objective and then_file go with set")
	}
	if (req.Action == "show" || req.Action == "pause" || req.Action == "clear") && (req.Model != "" || req.Reasoning != "") {
		return "", fmt.Errorf("model and reasoning go with set or resume")
	}
	return runtime.ControlGoal(ctx, a.state.GetID(), cmd)
}

// switchPermissionModeFromDialog applies a permission answer that also
// switches the session's permission mode ("bypass for this session",
// "allow edits for this session", #292). The change goes through
// the manager's setter, so every surface shows it and the log records it,
// and the tool environment follows at once: the rest of this turn runs under
// the new mode.
func (a *Agent) switchPermissionModeFromDialog(ctx context.Context, env *tools.Env, res *acp.PermissionResult) {
	mode := permission.SessionModeOption(res)
	if mode == "" || a.subagent != nil {
		return
	}
	if ap := a.settings(); ap != nil {
		if _, err := ap.ApplySessionSettings(ctx, a.state.GetID(), session.SettingsChange{PermissionMode: &mode, Source: "permission_dialog"}); err != nil {
			a.log.Warn("permission dialog: the session's permission mode could not be switched", "mode", mode, "error", err)
			return
		}
	} else if st := sessionStatePtr(a.state); st != nil {
		st.SetPermissionMode(mode)
		st.ClearTurnOverride(session.SettingPermissionMode)
		a.log.Info("permission mode switched from the permission dialog", "session", a.state.GetID(), "mode", mode)
	}
	if env != nil {
		env.PermissionMode = effectivePermMode(a.state, a.cfg)
	}
}

// transportKey names what a model request is built for: the model and the
// reasoning level. The transport is rebuilt only when it changes.
func (a *Agent) transportKey() string {
	return a.state.EffectiveModelID(a.cfg) + "|" + a.state.EffectiveReasoning(a.cfg) + "|" + a.serviceTier()
}

func (a *Agent) serviceTier() string {
	if st := sessionStatePtr(a.state); st != nil {
		return st.EffectiveServiceTier(a.cfg)
	}
	return ""
}

// childProviderInput applies what a system child's spec says about its
// model calls: the completion cap of memory.copilot_max_tokens, clamped the
// way the copilot pass clamped it.
func (a *Agent) childProviderInput(in llm.ProviderInput) llm.ProviderInput {
	if a.subagent == nil || a.subagent.MaxTokens <= 0 {
		return in
	}
	if in.MaxTokens <= 0 || in.MaxTokens > a.subagent.MaxTokens {
		in.MaxTokens = a.subagent.MaxTokens
	}
	return in
}

// withChildFallbacks wraps a child's provider in the fallback chain its spec
// names (memory.fallback_models, then the session's model): a call that
// fails before producing any output moves to the next model, a stream that
// broke after output does not. An entry that resolves to nothing is skipped
// and logged; an ordinary session, or a child without fallbacks, gets its
// provider back untouched.
func (a *Agent) withChildFallbacks(primary llm.Provider, modelID string, mk func(llm.ProviderInput) (llm.Provider, error)) (llm.Provider, map[string]llm.ProviderInput) {
	if a.subagent == nil || len(a.subagent.FallbackModels) == 0 {
		return primary, nil
	}
	candidates := []llm.FallbackCandidate{{Provider: primary, Model: modelID}}
	inputs := make(map[string]llm.ProviderInput)
	seen := map[string]bool{modelID: true}
	for _, ref := range a.subagent.FallbackModels {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		// A provider row may have changed since the parent built the chain.
		if a.memoryUsesACPModel(ref) {
			a.log.Warn("fallback model unavailable; skipped", "model", ref, "error", memoryACPModelError(ref))
			continue
		}
		rm, err := a.cfg.ResolveLLM(ref)
		if err != nil {
			a.log.Warn("fallback model unavailable; skipped", "model", ref, "error", err)
			continue
		}
		in := a.childProviderInput(a.turnProviderInputWithReasoning(rm, a.state.EffectiveReasoning(a.cfg)))
		provider, err := mk(in)
		if err != nil {
			a.log.Warn("fallback model unavailable; skipped", "model", ref, "error", err)
			continue
		}
		if provider != nil {
			candidates = append(candidates, llm.FallbackCandidate{Provider: provider, Model: ref})
			inputs[ref] = in
		}
	}
	return llm.NewFallbackChain(candidates, func(from, to string, err error) {
		a.log.Warn("model failed before answering; falling back to the next one", "model", from, "next", to, "error", err)
	}), inputs
}

// turnProviderInput is llmProviderInput plus the bounds of a user turn: the
// first-token timer as the call's own budget, and with the wait on, the
// wait's maximum as the turn's budget and the turn's ledger. Helpers
// (compaction, the memory subagent) use llmProviderInput alone and never
// see the option.
func (a *Agent) turnProviderInput(rm *config.ResolvedLLM) llm.ProviderInput {
	return a.turnProviderInputWithReasoning(rm, "")
}

// The retry budget and the request must use the same setting even when the
// user switches reasoning levels while the provider is being built.
func (a *Agent) turnProviderInputWithReasoning(rm *config.ResolvedLLM, effort string) llm.ProviderInput {
	in := a.llmProviderInput(rm)
	// Only root Codex turns offer the local Persistent tools and continuation.
	if effort == config.ReasoningPersistent && (a.subagent != nil || rm.ProviderType != "codex") {
		effort = ""
	}
	in.ReasoningEffort = effort
	// Bound quota waits independently of the extra time allowed for
	// high-effort Codex output. A longer pause surfaces as a quota reset.
	if rm.Stream && rm.ProviderType != "acp" && rm.ProviderType != config.CursorProviderType {
		if timeout := a.firstTokenTimeout(rm.ProviderType, effort); timeout > 0 {
			in.CallBudget = timeout
		}
	}
	// With the wait on, its maximum bounds every sleep the turn spends on a
	// limit, the wrapper's retries included: a pause beyond it comes back
	// as a quota reset and ends the turn at once instead of being slept
	// through by the retries first, and an explicit zero means no sleep on
	// a limit anywhere. The wrapper's sleeps count against the turn's
	// total, calls that succeed afterwards included.
	if a.cfg.Agent.WaitForLimitReset {
		in.RetryBudget, in.RetryBudgetSet = a.cfg.Agent.EffectiveWaitForLimitResetMax(), true
		in.LimitLedger = a.limitLedgerFor()
	}
	return in
}

func (a *Agent) llmProviderInput(rm *config.ResolvedLLM) llm.ProviderInput {
	in := llm.ProviderInput{
		Name:          rm.ProviderName,
		Type:          rm.ProviderType,
		Mode:          rm.Mode,
		Region:        rm.Region,
		KimiIdentity:  rm.KimiIdentity,
		Model:         rm.Model,
		KimiMetadata:  rm.KimiMetadata,
		Responses:     rm.Responses,
		APIKey:        rm.APIKey,
		BaseURL:       rm.BaseURL,
		UserAgent:     rm.UserAgent,
		CacheTTL:      rm.CacheTTL,
		ProxyURL:      rm.ProxyURL,
		AuthPath:      rm.AuthPath,
		NoCLILogin:    rm.NoCLILogin,
		MaxTokens:     rm.MaxTokens,
		Temperature:   rm.Temperature,
		DisableStream: !rm.Stream,
		Timeout:       time.Duration(rm.TimeoutMS) * time.Millisecond,
		ACP:           rm.ACP,

		CodexUltraEffort: a.cfg.CodexUltraFor(rm.ProviderName, rm.Model),
		// OpenCode, Codex and OpenAI Responses use this for a stable conversation identity.
		SessionID: a.state.GetID(),
	}
	if st := sessionStatePtr(a.state); st != nil {
		in.ServiceTier = st.ServiceTierForProvider(a.cfg, rm)
	}
	// What the provider's model listing says the model takes, read on the
	// manager's cache: an OpenRouter-style aggregator gets the reasoning level
	// in the form its listing names (issue #258).
	if mp, ok := a.state.(modelParametersState); ok {
		in.SupportedParameters = mp.ModelParameters(a.cfg, rm.ProviderName, rm.Model)
	}
	// The stall guard (agent.llm_stream_idle_timeout_ms) watches the gaps
	// between the bytes of a streamed answer; a blocking answer arrives in
	// one piece and has no gaps to watch.
	if rm.Stream {
		in.StreamIdleTimeout = a.cfg.Agent.EffectiveLLMStreamIdleTimeout()
	}
	return llm.WithAgentResilience(in, a.cfg.Agent.EffectiveLLMRetryMax(), a.cfg.Agent.LLMRetryBaseMS, a.cfg.Agent.LLMMinIntervalMS)
}

// contentBlocksToText converts ACP content blocks to a plain text string.
// Attachments - a mentioned file, folder, session, rule or subagent, or a
// resource an editor sent - become <coddy_attachment ...> elements with the
// body in CDATA (resourceAttachmentXML), so the SPA and the console can
// collapse them for display while the model retains full context.
func contentBlocksToText(blocks []acp.ContentBlock) string {
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case acp.ContentTypeText:
			parts = append(parts, b.Text)
		case acp.ContentTypeResource:
			if b.Resource != nil {
				parts = append(parts, resourceAttachmentXML(b.Resource))
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// wrapXMLCDATA wraps body in CDATA, split where the body itself holds the
// terminator sequence.
func wrapXMLCDATA(body string) string {
	escaped := strings.ReplaceAll(body, "]]>", "]]]]><![CDATA[>")
	return "<![CDATA[" + escaped + "]]>"
}

// extractContextFiles returns the local files and folders the prompt's
// attachments read: a file:// resource an editor sent, and every file or
// folder a mention resolved to. Path-scoped rules activate on them.
func extractContextFiles(blocks []acp.ContentBlock) []string {
	var files []string
	for _, b := range blocks {
		if b.Type != acp.ContentTypeResource || b.Resource == nil {
			continue
		}
		if m := b.Resource.Mention; m != nil && m.Path != "" && (m.Kind == mention.KindFile || m.Kind == mention.KindDirectory) {
			files = append(files, m.Path)
			continue
		}
		if uri := b.Resource.URI; strings.HasPrefix(uri, "file://") {
			base, _, _ := session.SplitLineRangeURI(uri)
			files = append(files, fileURIPath(base))
		}
	}
	return files
}

// fileURIPath turns a file:// URI into a filesystem path. On Windows the
// authority-less form is file:///C:/proj/x.go, whose leading slash must go —
// "/C:/proj/x.go" matches no rule scope and no glob. A POSIX path that merely
// contains a colon (/a:b) keeps its slash: the drive form requires a separator
// after the colon, or nothing at all.
func fileURIPath(uri string) string {
	p := strings.TrimPrefix(uri, "file://")
	if len(p) >= 3 && p[0] == '/' && isASCIILetter(p[1]) && p[2] == ':' &&
		(len(p) == 3 || p[3] == '/' || p[3] == '\\') {
		p = p[1:]
	}
	return p
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func filesystemWriteTool(name string) bool {
	switch name {
	case "write", "edit", "apply_patch", "mkdir", "rmdir", "touch", "rm", "mv", toolcanvas.ToolEdit:
		return true
	default:
		return false
	}
}

// writeStaysInWorkspace reports whether every path a filesystem write names
// lies inside the session's workspace (its working directory and the
// additionalDirectories it carries), outside the agent's home and outside git's
// own directory, links resolved. A call whose paths cannot be read is not.
func (a *Agent) writeStaysInWorkspace(tc llm.ToolCall, cwd string) bool {
	paths := fstools.ToolCallPaths(tc.Name, tc.InputJSON, cwd)
	if len(paths) == 0 {
		return false
	}
	var additional []string
	if st := sessionStatePtr(a.state); st != nil {
		additional = st.GetAdditionalDirectories()
	}
	home := ""
	if a.cfg != nil {
		home = a.cfg.Paths.Home
	}
	for i, p := range paths {
		if !session.PathInWorkspace(p, cwd, home, additional) || session.PathInGitDir(p) {
			return false
		}
		// The source of a move and the target of a removal take their whole
		// tree with them.
		if (tc.Name == "rm" || (tc.Name == "mv" && i == 0)) && session.TreeHoldsGitDirOrHome(p, home) {
			return false
		}
	}
	return true
}

// configWriteTool names the tools that write the agent's own configuration.
// They get a stricter permission policy than project file writes: accept_edits
// never auto-approves them (see executeToolCall).
func configWriteTool(name string) bool {
	switch name {
	case "config_commit", "config_rollback":
		return true
	default:
		return false
	}
}

// effectivePermMode returns the session-level permission mode override, falling back to the config default.
func effectivePermMode(state SessionState, cfg *config.Config) string {
	// A restricted turn asks the surface before anything that needs approval:
	// the surface knows who wrote the message, the session's mode does not.
	if st := sessionStatePtr(state); st != nil {
		if r := st.GetTurnRestriction(); r != nil && r.AskAlways {
			return config.PermModeAsk
		}
	}
	if m := state.EffectivePermissionMode(); m != "" {
		return m
	}
	return cfg.Tools.ResolvedPermMode()
}

// checkRestrictedCall refuses a call the turn's restriction does not allow:
// a tool outside its list, or a read outside the session's workspace (its
// working directory plus the additionalDirectories it carries) or inside the
// agent's home.
func checkRestrictedCall(r *session.TurnRestriction, tc llm.ToolCall, cwd string, additionalDirs []string, cfg *config.Config) error {
	note := strings.TrimSpace(r.Note)
	if note == "" {
		note = session.ToolResultTurnNoteDefault
	}
	if !r.Allows(tc.Name) {
		return fmt.Errorf("%s: %s", tc.Name, note)
	}
	if !r.ConfineToWorkspace {
		return nil
	}
	paths := fstools.ToolCallPaths(tc.Name, tc.InputJSON, cwd)
	if tc.Name == "glob" {
		var a struct {
			Pattern string `json:"pattern"`
		}
		if json.Unmarshal([]byte(tc.InputJSON), &a) == nil && (filepath.IsAbs(a.Pattern) || strings.HasPrefix(a.Pattern, "~") || strings.Contains(a.Pattern, "..")) {
			paths = append(paths, a.Pattern)
		}
	}
	home := ""
	if cfg != nil {
		home = cfg.Paths.Home
	}
	for _, p := range paths {
		if !session.PathInWorkspace(p, cwd, home, additionalDirs) {
			return fmt.Errorf(session.ToolResultOutsideWorkspaceFormat, tc.Name, note, p)
		}
	}
	return nil
}

// extractCommand parses the "command" field from run_command JSON args.
func extractCommand(argsJSON string) string {
	return permission.ExtractRunCommand(argsJSON)
}

func sessionStatePtr(s SessionState) *session.State {
	st, ok := s.(*session.State)
	if !ok {
		return nil
	}
	return st
}

// filePathsNote builds an XML annotation listing the on-disk paths where
// uploaded files were saved.  Returns an empty string when no part has a
// FilePath set (e.g. sessions without a persistent directory).
// The tag is stripped from the user-visible bubble by the SPA's
// stripCoddyAttachmentsForUserDisplay function.
func filePathsNote(parts []llm.ImagePart) string {
	var lines []string
	for _, p := range parts {
		if p.FilePath == "" {
			continue
		}
		line := "- " + p.FilePath
		if p.Name != "" && p.Name != filepath.Base(p.FilePath) {
			line += " (" + p.Name + ")"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<coddy_session_assets>Uploaded files saved to session assets (read-only). You can read or copy them:\n")
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	b.WriteString("</coddy_session_assets>")
	return b.String()
}
