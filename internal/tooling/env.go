package tooling

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// WallpaperProposal points to an original image in the current session.
type WallpaperProposal struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	ID   string `json:"id,omitempty"`
	URL  string `json:"url"`
}

// EvalRunner runs a JavaScript body and returns its serialized result.
type EvalRunner func(context.Context, string, int) (string, error)

// Env provides environmental context to tool execution.
type Env struct {
	// CWD is the session working directory.
	CWD string

	// RestoreCommandResult selects an already limited result from the active
	// transcript. Only wired for a direct keep_result call.
	RestoreCommandResult func(string) error

	// RecordFileMutation observes completed built-in filesystem operations.
	// The paths come from the tool actually run, not the original call.
	RecordFileMutation func(paths ...string)

	// RecordFileObservation receives paths covered by a successful built-in
	// read or grep, including the resolved identity when available.
	RecordFileObservation func(paths ...string)

	// SwitchWorkspace moves this session to an existing directory and reloads
	// workspace-scoped state. Nil outside a session-backed agent runtime.
	SwitchWorkspace  func(context.Context, string) error
	WorkspaceChanged bool

	// SessionsInWorkspace names the other live sessions that work in a folder
	// or below it: what removing it would strand. Nil where no session
	// manager answers; worktree_exit then sees this session alone.
	SessionsInWorkspace func(dir string) []string

	// Confined is set for a turn whose reads stay inside CWD
	// (session.TurnRestriction.ConfineToWorkspace): a tool that walks the
	// tree does not follow symbolic links out of it.
	Confined bool

	// ReadPathAllowed authorizes the root and every entry of a recursive read.
	// The agent sets it for a confined turn so search tools can prune the agent
	// home before reading it or letting its entries consume the result budget.
	ReadPathAllowed func(string) bool

	// Lang is the language of the surface running the turn (session
	// PromptRunOpts.Lang): the documentation tools read Coddy's pages in it
	// unless the call names a language. Empty when the surface named none.
	Lang string

	// PermissionMode controls when the agent requests user approval before running a tool.
	// Values mirror config.PermMode* constants: "ask", "accept_edits", "bypass".
	PermissionMode string

	// CommandAllowlist contains command prefixes/exact commands that never
	// require permission. Checked via CommandAllowed().
	CommandAllowlist []string

	// Shell is the interpreter run_command hands a command to, which decides
	// how CommandAllowed reads the command's quoting and operators. Empty
	// means platform.CurrentShell(), the one run_command uses.
	Shell platform.ShellKind

	// HTTPAllowlist is tools.http_request.allowlist: destinations an
	// http_request call reaches without a permission prompt.
	HTTPAllowlist []string

	// HTTPDefaultHeaders is tools.http_request.default_headers: headers every
	// http_request call sends unless the call names them itself. An empty
	// value leaves the header out. Nothing but http_request reads them.
	HTTPDefaultHeaders map[string]string

	// SessionID is the current session identifier (used by plan tools).
	SessionID string

	// SessionDir is the persisted session bundle (<sessionsRoot>/<id>/) when disk persistence is on.
	SessionDir string

	// RenameSchedulerJobSession updates a scheduler session after its job id changes.
	RenameSchedulerJobSession func(sessionID, jobID string) error

	// Background is the process-wide pool that owns detached commands. Optional;
	// tools must nil-check before use.
	Background *bgtask.Pool

	// BackgroundEnabled reports whether the operator allows detached execution
	// (tools.background.enable).
	BackgroundEnabled bool

	// ArchiveActiveMarkdown moves todos/active.md to todos/archive before starting a replacement list.
	// Optional; wired by the runner when persistence is enabled.
	ArchiveActiveMarkdown func() error

	// WriteArchivedPlanMarkdown persists finalized markdown to todos/archive/plan_<unix>.md when SessionDir is set.
	// Optional; returns the written filesystem path when successful.
	WriteArchivedPlanMarkdown func(markdown string) (pathWritten string, err error)

	// Sender allows tools to send session updates (e.g. PlanUpdate).
	// May be nil - tools must nil-check before use.
	Sender acp.UpdateSender

	// GetPlan returns the current plan entries from session state.
	// May be nil if plan support is not wired up.
	GetPlan func() []acp.PlanEntry

	// SetPlan replaces the plan entries in session state.
	// May be nil if plan support is not wired up.
	SetPlan func([]acp.PlanEntry)

	// ToolCallID is the active LLM tool call id for this execution, when applicable.
	ToolCallID string

	// SSHConnectTimeout is the TCP dial timeout for SSH connections in seconds.
	SSHConnectTimeout int

	// SetSessionMode switches the session operating mode (e.g. plan to agent). Optional.
	SetSessionMode func(mode string) error

	// PersistPlanDocument appends a plan_document transcript row after plan_write. Optional.
	PersistPlanDocument func(doc plans.Document)

	// SendDesignPlanUpdate publishes a design plan preview via session/update plan. Optional.
	SendDesignPlanUpdate func(doc plans.Document)

	// LoadSkillBody returns a loaded skill's full instruction body by its command
	// name, plus the list of available command names, backing the model-driven
	// load_skill tool. Optional; nil when skills auto-discovery is disabled.
	LoadSkillBody    func(name string) (body string, available []string, found bool)
	LoadProjectSkill func(project, name string) (string, error)

	// ConfigPath is the active Coddy YAML file exposed to the config_* tool family.
	ConfigPath string

	// ConfigHome and ConfigCWD preserve the path-expansion context used to load ConfigPath.
	ConfigHome string
	ConfigCWD  string

	// WorkspaceIgnoreDirs contains directory names contributed by enabled extensions.
	WorkspaceIgnoreDirs map[string]bool

	// ReloadConfig applies ConfigPath to the live process and current session.
	// config_commit and config_rollback refuse to write when this hook is unavailable.
	ReloadConfig func(ctx context.Context) (warnings []string, err error)

	// ConfigReloaded is set after a successful config_commit or config_rollback
	// so the ReAct loop can refresh definitions before the next model call in
	// the same user turn.
	ConfigReloaded bool

	// SpawnAgent runs a subagent for the spawn_agent tool. Wired by the agent
	// runtime; nil when subagents are unavailable (scheduled runs, disabled).
	SpawnAgent func(ctx context.Context, req SpawnRequest) (string, error)

	// SteerSubagent queues content in an active immediate child.
	SteerSubagent func(ctx context.Context, childID, message string, files []string) error

	// Peer hooks are bound to the calling child by the runtime, not model input.
	SubagentPeers   func() (string, error)
	SubagentMessage func(ctx context.Context, target, text string, files []string) error

	// RunEvals runs a program against the tools allowed on this turn.
	RunEvals func(context.Context, string, int) (string, error)

	// PrepareBackgroundEval snapshots the runner while the turn is still active.
	// The detached runner receives the requested timeout for reference, but must
	// use the supplied context for cancellation: the pool owns the only timer.
	PrepareBackgroundEval func() (EvalRunner, error)

	// EvalScript restricts file operations inside a bounded tool script.
	EvalScript bool

	// CompactSession folds the older history into a summary for the
	// compact_context tool, the same work /compact does. Wired by the agent
	// runtime; nil when compaction is unavailable for this turn.
	CompactSession func(ctx context.Context, req CompactRequest) (string, error)

	// ContextCompacted is set after a successful compact_context call so the
	// ReAct loop rebuilds its outgoing message slice from the shortened
	// transcript before the next model call.
	ContextCompacted bool

	// FileSession reads and writes how the session is filed - the title it is
	// listed under and the tags it is grouped by. An update that names nothing
	// is a read, which is why there is one hook and not two: the tool never
	// holds a filing it read a moment ago, so it cannot write one that another
	// surface has already moved. Wired by the agent runtime; nil where no
	// session backs the run, and session_describe refuses the call rather than
	// pretending it filed something.
	FileSession func(SessionFilingUpdate) (SessionFilingResult, error)

	// SwitchModel changes the model and/or the reasoning level the session's
	// model requests use, for the switch_model tool. Wired by the agent
	// runtime; nil for a subagent, whose model its parent chose.
	SwitchModel func(ctx context.Context, req ModelSwitch) (string, error)

	// ControlGoal reads or changes the session goal for the session_goal tool.
	// Wired by the agent runtime; nil for a subagent, whose one turn is the
	// task its parent gave it.
	ControlGoal func(ctx context.Context, req GoalControl) (string, error)

	// SubagentDepth is how deep this session sits in a spawn tree: 0 for an
	// ordinary session, 1 for its children. The runtime uses it to refuse
	// spawns past subagents.max_depth.
	SubagentDepth int

	// WakeableSession reports whether a finished background task may start a
	// turn on this session (notify_on_finish). False for every session whose
	// transcript is sealed once its one turn returns - a spawned child and a
	// scheduled run alike - so a task started there never registers a wake
	// that the read-only guard would only refuse. A scheduled run sits at
	// depth 0 and still cannot be woken, which is why this is not the depth.
	WakeableSession bool

	// WebSearch is the resolved tools.websearch section the websearch tool
	// reads its engine list and bounds from. It travels on the environment
	// rather than being captured when the registry is built, so a config
	// reload reaches the next search without rebuilding the tool set. Nil
	// means the built-in defaults.
	WebSearch *WebSearchSettings

	// AttachResultDisplay stores the optional structured, UI-only part of a tool result.
	AttachResultDisplay func(display, data json.RawMessage) error

	// PublishFileEdit reports a proposed or applied edit to extension subscribers.
	PublishFileEdit func(event, path, before, after string)

	// GeneratedWallpaper resolves a generated image in the current session.
	GeneratedWallpaper func(name string) (string, []byte, error)
	// ProposeWallpaper records a proposal from a real built-in execution.
	ProposeWallpaper func(WallpaperProposal)

	// AttachImage hands the model a picture together with the result of the
	// running tool call: read calls it for a PNG, JPEG, GIF or WebP file. The
	// agent keeps the picture on that call's result, where every surface finds
	// it (the web UI previews it, a Telegram chat is sent it), keeps a copy
	// with the session's assets, and refuses when the session's model does not
	// read images (models[].multimodal). Nil where no agent runs the call, and
	// read then refuses the file as binary.
	AttachImage func(name, mimeType string, data []byte) error

	// DesktopContext binds a desktop action to the current chat's desktop session.
	DesktopContext func(context.Context, string) (context.Context, error)

	// AttachTransientImage shows the model a frame without creating a chat asset
	// or storing its bytes in the transcript. Only the latest frame is retained.
	AttachTransientImage func(name, mime string, data []byte) error

	// ImageRefusal says why the session cannot take a picture now - its model
	// does not read images - or nil when it can. read asks it before any other
	// check of a picture, so a model that cannot see one is told that, not how
	// to make the file smaller. Nil means no refusal beyond AttachImage's own.
	ImageRefusal func() error

	// CanvasProjectTrust is tools.canvas.project_trust: which pages of a board
	// the canvas tools let run (internal/canvas, trust.go). ConfigHome holds
	// the receipts.
	CanvasProjectTrust string

	// PreviewServer is the resolved tools.preview_server section the
	// preview_server tool reads its bind host from. Like WebSearch it travels
	// on the environment so a config reload reaches the next call. Nil means
	// the built-in defaults (enabled, loopback).
	PreviewServer *PreviewServerSettings

	// PreviewPublish is the resolved tools.preview_publish section the
	// preview_publish and preview_unpublish tools read the artifact root and
	// the public address from. Nil means the channel is off: without an
	// artifact root there is nowhere to publish to.
	PreviewPublish *PreviewPublishSettings

	// OutputLineLimits caps how many lines each tool result or error may
	// contribute to the LLM context, keyed by tool name; the empty-string key
	// carries the default applied to unlisted (and MCP) tools. A positive value
	// also activates the hard byte ceiling. Nil or 0 disables both limits.
	OutputLineLimits map[string]int
}

// OutputLineLimit returns the effective line ceiling for a tool: its own entry
// when present, otherwise the default (empty-string) entry. 0 disables all
// output limiting for that tool.
func (e *Env) OutputLineLimit(tool string) int {
	if e == nil || e.OutputLineLimits == nil {
		return 0
	}
	if v, ok := e.OutputLineLimits[tool]; ok {
		return v
	}
	return e.OutputLineLimits[""]
}

// CommandAllowed returns true if the given shell command matches an entry
// in the allowlist, meaning it can run without user permission.
//
// Matching rules (case-sensitive).
// "*" allows every command.
// Exact match ("make") matches exactly "make" but not "make build"; the whole
// command equal to an entry always counts, whatever it holds.
// Prefix match ("go test ") matches "go test ./..." via allowed entry "go test".
//
// A trailing space is implicitly added to prefix entries to prevent
// "go" from matching "golang-migrate".
//
// A prefix vouches for the arguments of one command, never for a second one
// written after them: "git status && rm -rf ~" is allowed only when every
// command it runs is (see commandSegments), and a command or process
// substitution or a redirection always asks.
func (e *Env) CommandAllowed(command string) bool {
	cmd := strings.TrimSpace(command)
	var entries []string
	for _, allowed := range e.CommandAllowlist {
		allowed = strings.TrimSpace(allowed)
		if allowed == "" {
			continue
		}
		if allowed == "*" || cmd == allowed {
			return true
		}
		entries = append(entries, allowed)
	}
	if len(entries) == 0 {
		return false
	}
	shell := e.Shell
	if shell == "" {
		shell = platform.CurrentShell().Kind
	}
	segments, ok := commandSegments(shell, cmd)
	if !ok {
		return false
	}
	for _, segment := range segments {
		if !segmentAllowed(entries, segment) {
			return false
		}
	}
	return true
}

// segmentAllowed reports whether one simple command is an entry or an entry
// followed by arguments.
func segmentAllowed(entries []string, segment string) bool {
	for _, allowed := range entries {
		if segment == allowed || strings.HasPrefix(segment, allowed+" ") {
			return true
		}
	}
	return false
}

// ModelChoiceRule is part of the description of the tool arguments that pick
// the model or the reasoning level the session itself runs on (switch_model)
// or summarizes with (compact_context): that choice is the user's, and the
// model never makes it on its own for a hard step or a routine one. A
// subagent is different - spawn_agent lets the model pick the child's.
const ModelChoiceRule = "only when the user asked for it"

// SpawnRequest is what the spawn_agent tool asks the runtime to run.
type SpawnRequest struct {
	// Agent is the definition name.
	Agent string
	// Project selects an attached workspace folder by name, never a path.
	Project string
	// Model and Reasoning pick the child's model and reasoning level; empty
	// follows the definition, then the parent's model.
	Model     string
	Reasoning string
	// Prompt is the child's task, self-contained.
	Prompt string
	// Files are workspace-relative paths, read only after authorization.
	Files []string
	// Description is a short label (3 to 5 words) for the task row and the
	// child session title.
	Description string
	// Background detaches the run and returns the task id at once.
	Background bool
	// ExpectedSeconds, TimeoutSeconds and NotifyOnFinish carry the same
	// meaning as for a background run_command.
	ExpectedSeconds int
	TimeoutSeconds  int
	NotifyOnFinish  bool
	// Isolation is "worktree" to run the child in a git worktree of its own
	// (subagents.IsolationWorktree), whatever its definition says; empty
	// follows the definition.
	Isolation string
	// Skills narrows the allowed set. An empty list selects none. Nil
	// preserves the last explicit selection on resume.
	Skills []string
	// Resume names an earlier run of this session to continue instead of
	// starting a new child: the task id or the child session id a spawn_agent
	// result named. The child keeps its transcript and takes Prompt as its
	// next message.
	Resume string
}

// CompactRequest is one compact_context call.
type CompactRequest struct {
	// Instructions is optional guidance for the summary.
	Instructions string
	// Model names the summarizer for this one compaction; empty follows the
	// configuration (compaction.model, else the session's model).
	Model string
}

// ModelSwitch is one switch_model call: a model, a reasoning level, or both,
// for the rest of the turn or for the session.
type ModelSwitch struct {
	Model     string
	Reasoning string
	// Session keeps the change for the conversation, as the operator's /model
	// would; false lasts until the current turn ends.
	Session bool
}

// GoalControl is one session_goal call. Set and resume start their goal turn
// after the current one; the other actions answer immediately.
type GoalControl struct {
	Action    string
	Objective string
	Model     string
	Reasoning string
	ThenFile  string
}

// SessionFiling is how one conversation is filed: the title it is listed under
// (the pinned one, or the one derived from the first message) and the tags it
// is grouped by. It is what session_describe reads and reports.
type SessionFiling struct {
	Title string
	Tags  []string
}

// SessionFilingUpdate names the parts of the filing a call changes. A nil field
// is left alone: that is what lets a call add a label without touching a title
// the operator pinned by hand. Tags replaces the whole set, AddTags and
// RemoveTags change it in place, and the two ways are never combined. An update
// naming nothing at all reads the filing without writing it.
type SessionFilingUpdate struct {
	Title      *string
	Tags       *[]string
	AddTags    []string
	RemoveTags []string
}

// SessionFilingResult is what a write answers with: the filing the session
// carries afterwards, and which of its two parts this call actually moved.
// Changed comes from the writes themselves rather than from comparing a filing
// read before and after, so a pin cleared behind a derived title of the same
// words is still reported as a change.
type SessionFilingResult struct {
	Filing  SessionFiling
	Changed []string
}

// WebSearchSettings is the resolved tools.websearch section as the search tool
// receives it. The field order is part of the contract: internal/tools/web
// converts this value to its own Settings type directly, which keeps the
// engine logic in the package that owns it without importing config here.
type WebSearchSettings struct {
	// Engines is the backends to ask, in merge order; empty means the default set.
	Engines []string
	// EngineTimeoutSeconds bounds one backend, TotalTimeoutSeconds the whole call.
	EngineTimeoutSeconds int
	TotalTimeoutSeconds  int
	// MaxConcurrentEngines caps the fan-out when many engines are configured.
	MaxConcurrentEngines int
	// SnippetChars caps one result's description.
	SnippetChars int
	// CacheTTLSeconds is how long one engine's answer is reused; negative
	// turns caching off.
	CacheTTLSeconds int
	// SearXNGURL is an operator's own SearXNG instance, asked over its JSON API.
	SearXNGURL string
	// BraveAPIKey routes the Brave backend to the official Search API.
	BraveAPIKey string
	// DeepSeekAPIKey is the DeepSeek Search API key.
	DeepSeekAPIKey string
}

// PreviewServerSettings is the resolved tools.preview_server section as the
// preview_server tool receives it. The field order is part of the contract:
// the agent converts config.ToolPreviewServerSettings to this type directly.
type PreviewServerSettings struct {
	// Enabled is false when the operator turned the tool off.
	Enabled bool
	// Host is the address the server binds.
	Host string
	// PublicHost replaces the bind host in the URL handed to the operator.
	PublicHost string
}

// PreviewPublishSettings is the resolved tools.preview_publish section as the
// publishing tools receive it. The field order is part of the contract: the
// agent converts config.ToolPreviewPublishSettings to this type directly.
type PreviewPublishSettings struct {
	// Enabled is false when the operator did not turn the channel on.
	Enabled bool
	// Root is the artifact root a publish materialises into, resolved.
	Root string
	// PublicURL is the address the edge serves the root under, ending in a
	// slash.
	PublicURL string
	// TTLSeconds is how long an artifact lives when the call names no
	// lifetime of its own.
	TTLSeconds int
	// MaxBytes bounds one artifact.
	MaxBytes int64
}
