package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
)

// Protocol version supported by this agent.
const ProtocolVersion = 1

// AgentName is the agent's identifier.
const AgentName = "coddy-agent"

// AgentTitle is the human-readable agent name.
const AgentTitle = "Coddy Agent"

// ---- JSON-RPC 2.0 base types ----

// Request represents an incoming JSON-RPC request.
type Request struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      *RequestID  `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

// RequestID identifies a JSON-RPC request on the wire as a number or string.
// The server decodes ids from raw JSON in Server.processLine.
type RequestID struct{}

// Response is a JSON-RPC response.
type Response struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id"`
	Result  interface{} `json:"result,omitempty"`
	Error   *RPCError   `json:"error,omitempty"`
}

// Notification is a JSON-RPC notification (no id, no response expected).
type Notification struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

// RPCError represents a JSON-RPC error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Standard JSON-RPC error codes.
const (
	ErrParseError     = -32700
	ErrInvalidRequest = -32600
	ErrMethodNotFound = -32601
	ErrInvalidParams  = -32602
	ErrInternalError  = -32603
	// ErrResourceNotFound answers a session-scoped method that names a session
	// this agent does not hold. ACP reserves it for exactly that, and tells a
	// client the difference between "this session is gone" and "the agent
	// failed", so it can offer to reopen the session instead of retrying.
	ErrResourceNotFound = -32002
)

// CodedError is an error a handler returns when the JSON-RPC code the client
// deserves is not the generic internal error: an unknown session answers
// ErrResourceNotFound with the id it named, a value the method does not accept
// answers ErrInvalidParams. The server keeps the default code for every other
// error, so a handler that returns a plain error is answered as before.
type CodedError struct {
	Code    int
	Message string
	Data    any
}

// Error implements error.
func (e *CodedError) Error() string { return e.Message }

// RPCError converts the coded error into the wire object.
func (e *CodedError) RPCError() *RPCError {
	return &RPCError{Code: e.Code, Message: e.Message, Data: e.Data}
}

// SessionNotFound is the error a session-scoped method returns for a session
// that does not exist or is not active on this connection. ACP asks for
// ErrResourceNotFound and for the requested id in data.sessionId.
func SessionNotFound(sessionID string) *CodedError {
	id := sessionID
	return &CodedError{
		Code:    ErrResourceNotFound,
		Message: fmt.Sprintf("session not found: %s", sessionID),
		Data:    map[string]any{"sessionId": id},
	}
}

// InvalidParams is the error a method returns for a parameter value it cannot
// accept: an unknown mode or config option, a malformed additional directory.
func InvalidParams(format string, args ...any) *CodedError {
	return &CodedError{Code: ErrInvalidParams, Message: fmt.Sprintf(format, args...)}
}

// ---- ACP initialize ----

// InitializeParams are the parameters for the initialize method.
type InitializeParams struct {
	ProtocolVersion    int                 `json:"protocolVersion"`
	ClientCapabilities ClientCapabilities  `json:"clientCapabilities"`
	ClientInfo         *ImplementationInfo `json:"clientInfo,omitempty"`
}

// ClientCapabilities describes what the client supports.
type ClientCapabilities struct {
	FS          *FSCapabilities          `json:"fs,omitempty"`
	Terminal    bool                     `json:"terminal,omitempty"`
	Elicitation *ElicitationCapabilities `json:"elicitation,omitempty"`
	Session     *ClientSessionCaps       `json:"session,omitempty"`
}

// ClientSessionCaps names the session extensions the client renders. A nil
// entry means the client did not advertise that extension, and the agent must
// not send it: an update a client cannot draw is a line nobody reads.
type ClientSessionCaps struct {
	// Notices advertises the standard notice update, which Coddy then sends
	// instead of the notice field of its own updates.
	Notices *NoticeCapabilities `json:"notices,omitempty"`
	// Compaction advertises the ID-addressed compaction entity. Coddy does not
	// use it yet: a compaction is an ordinary message row, which replays.
	Compaction *CompactionCapabilities `json:"compaction,omitempty"`
}

// NoticeCapabilities advertises the standard notice update.
type NoticeCapabilities struct{}

// CompactionCapabilities advertises the standard compaction updates.
type CompactionCapabilities struct{}

// FSCapabilities describes filesystem capabilities of the client.
type FSCapabilities struct {
	ReadTextFile  bool `json:"readTextFile,omitempty"`
	WriteTextFile bool `json:"writeTextFile,omitempty"`
}

// ElicitationCapabilities names the elicitation modes the client renders. A
// nil entry means the client did not advertise that mode, and the agent must
// not send a request in it.
type ElicitationCapabilities struct {
	Form *ElicitationFormCapabilities `json:"form,omitempty"`
	URL  *ElicitationURLCapabilities  `json:"url,omitempty"`
}

// ElicitationFormCapabilities advertises form-based elicitation: the client
// renders the requested schema and answers with its values.
type ElicitationFormCapabilities struct{}

// ElicitationURLCapabilities advertises URL-based elicitation. Coddy sends
// forms only, so it reads this flag and never acts on it.
type ElicitationURLCapabilities struct{}

// InitializeResult is returned in response to initialize.
type InitializeResult struct {
	ProtocolVersion   int                `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities  `json:"agentCapabilities"`
	AgentInfo         ImplementationInfo `json:"agentInfo"`
	AuthMethods       []AuthMethod       `json:"authMethods"`
}

// AuthMethod is one way a client can authenticate, tagged by its type. ACP
// describes the agent-handled, environment and terminal methods this way; Coddy
// needs no sign-in of its own, so the list it sends is empty.
type AuthMethod struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// SessionCaps is advertised during initialize (sessionCapabilities in ACP).
// A nil entry means the agent does not advertise that session method, so the
// client must not call it; a non-nil empty marker advertises it as `{}`.
type SessionCaps struct {
	List                  *SessionListCapabilities                  `json:"list,omitempty"`
	Delete                *SessionDeleteCapabilities                `json:"delete,omitempty"`
	AdditionalDirectories *SessionAdditionalDirectoriesCapabilities `json:"additionalDirectories,omitempty"`
	Resume                *SessionResumeCapabilities                `json:"resume,omitempty"`
	Close                 *SessionCloseCapabilities                 `json:"close,omitempty"`
	SystemPrompt          *SessionSystemPromptCapabilities          `json:"systemPrompt,omitempty"`
}

// FullSessionCaps advertises every session capability Coddy implements:
// listing, deleting, closing, resuming, the additionalDirectories fields those
// requests and the listing rows carry, and a client-supplied system prompt in
// append mode.
func FullSessionCaps() *SessionCaps {
	return &SessionCaps{
		List:                  &SessionListCapabilities{},
		Delete:                &SessionDeleteCapabilities{},
		AdditionalDirectories: &SessionAdditionalDirectoriesCapabilities{},
		Resume:                &SessionResumeCapabilities{},
		Close:                 &SessionCloseCapabilities{},
		SystemPrompt:          &SessionSystemPromptCapabilities{},
	}
}

// SessionListCapabilities advertises session/list.
type SessionListCapabilities struct{}

// SessionDeleteCapabilities advertises session/delete.
type SessionDeleteCapabilities struct{}

// SessionAdditionalDirectoriesCapabilities advertises the
// additionalDirectories field of the session lifecycle requests and of the
// session/list rows.
type SessionAdditionalDirectoriesCapabilities struct{}

// SessionResumeCapabilities advertises session/resume.
type SessionResumeCapabilities struct{}

// AgentCapabilities describes what this agent supports.
type AgentCapabilities struct {
	LoadSession         bool                `json:"loadSession,omitempty"`
	SessionCapabilities *SessionCaps        `json:"sessionCapabilities,omitempty"`
	PromptCapabilities  *PromptCapabilities `json:"promptCapabilities,omitempty"`
	MCPCapabilities     *MCPCapabilities    `json:"mcpCapabilities,omitempty"`
}

// PromptCapabilities lists supported prompt content types.
type PromptCapabilities struct {
	Image           bool `json:"image,omitempty"`
	Audio           bool `json:"audio,omitempty"`
	EmbeddedContext bool `json:"embeddedContext,omitempty"`
}

// MCPCapabilities lists supported MCP transports.
type MCPCapabilities struct {
	HTTP bool `json:"http,omitempty"`
	SSE  bool `json:"sse,omitempty"`
}

// ImplementationInfo describes a client or agent implementation.
type ImplementationInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

// ---- ACP session/new ----

// SessionNewParams are the parameters for session/new.
type SessionNewParams struct {
	CWD string `json:"cwd"`
	// AdditionalDirectories are extra workspace roots the client activates for
	// the session, on top of CWD. Each path must be absolute.
	AdditionalDirectories []string    `json:"additionalDirectories,omitempty"`
	MCPServers            []MCPServer `json:"mcpServers,omitempty"`
	// SystemPrompt is the system-level instruction block the client asks for.
	// Coddy applies it in append mode: the text follows its own instructions,
	// it never replaces them.
	SystemPrompt *SystemPrompt `json:"systemPrompt,omitempty"`
}

// SystemPrompt is a client's system-level instructions for a session (ACP:
// systemPrompt). Content carries text blocks; any other type is refused, as
// the specification asks until a capability allows one.
type SystemPrompt struct {
	Mode    string         `json:"mode"`
	Content []ContentBlock `json:"content"`
}

// SessionNewResult is returned by session/new.
type SessionNewResult struct {
	SessionID     string         `json:"sessionId"`
	Modes         *ModeState     `json:"modes,omitempty"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

// ConfigOption is a session-level configuration selector (Session Config Options in ACP).
type ConfigOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	Category     string              `json:"category,omitempty"`
	Type         string              `json:"type,omitempty"` // "select"
	CurrentValue string              `json:"currentValue"`
	Options      []ConfigOptionValue `json:"options"`
}

// ConfigOptionValue is one selectable value for a config option.
type ConfigOptionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// MCPServer represents an MCP server configuration.
type MCPServer struct {
	// Common fields
	Type string `json:"type,omitempty"` // "stdio" (default), "http", "sse"
	Name string `json:"name"`

	// stdio transport
	Command string        `json:"command,omitempty"`
	Args    []string      `json:"args,omitempty"`
	Env     []EnvVariable `json:"env,omitempty"`

	// http/sse transport
	URL     string       `json:"url,omitempty"`
	Headers []HTTPHeader `json:"headers,omitempty"`
}

// EnvVariable is a name-value environment variable pair.
type EnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HTTPHeader is a name-value HTTP header pair.
type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ModeState holds current and available session modes.
type ModeState struct {
	CurrentModeID  string        `json:"currentModeId"`
	AvailableModes []SessionMode `json:"availableModes"`
}

// SessionMode describes an available operating mode.
type SessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ---- ACP session/load ----

// SessionLoadParams are the parameters for session/load.
type SessionLoadParams struct {
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	// AdditionalDirectories are extra workspace roots the client activates for
	// the session, on top of CWD. Each path must be absolute.
	AdditionalDirectories []string    `json:"additionalDirectories,omitempty"`
	MCPServers            []MCPServer `json:"mcpServers,omitempty"`
	// SystemPrompt is the client's system-level instruction block for this
	// session. A request that omits it keeps the block the session already
	// carries; one that sends it replaces that block.
	SystemPrompt *SystemPrompt `json:"systemPrompt,omitempty"`
}

// SessionLoadResult is returned by session/load after restoring state.
type SessionLoadResult struct {
	Modes         *ModeState     `json:"modes,omitempty"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

// ---- ACP session/resume ----

// SessionResumeParams are the parameters for session/resume. Resume brings a
// stored session back without replaying its transcript, unlike session/load.
type SessionResumeParams struct {
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	// AdditionalDirectories replace the session's extra workspace roots for
	// this resume: the list below is the complete one, and an empty list turns
	// the extra roots off. Each path must be absolute.
	AdditionalDirectories []string    `json:"additionalDirectories,omitempty"`
	MCPServers            []MCPServer `json:"mcpServers,omitempty"`
	// SystemPrompt is the client's system-level instruction block for this
	// session, with the same rule as on session/load.
	SystemPrompt *SystemPrompt `json:"systemPrompt,omitempty"`
}

// SessionResumeResult is returned by session/resume.
type SessionResumeResult struct {
	Modes         *ModeState     `json:"modes,omitempty"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

// ---- ACP session/delete ----

// SessionDeleteParams are the parameters for session/delete.
type SessionDeleteParams struct {
	SessionID string `json:"sessionId"`
}

// SessionDeleteResult is returned by session/delete: the session and every
// bundle nested under it are gone.
type SessionDeleteResult struct{}

// ---- ACP session/close ----

// SessionCloseParams are the parameters for session/close. Closing lets go of
// a session this connection holds: the running turn is cancelled and the state
// is freed, while the bundle on disk is untouched, so the same session can be
// loaded again later.
type SessionCloseParams struct {
	SessionID string `json:"sessionId"`
}

// SessionCloseResult is returned by session/close. Closing is idempotent: a
// session that is not active any more answers with the same empty object.
type SessionCloseResult struct{}

// SessionCloseCapabilities advertises session/close.
type SessionCloseCapabilities struct{}

// SessionSystemPromptCapabilities advertises the systemPrompt field of the
// session lifecycle requests. The empty marker means append mode, which is the
// only mode Coddy accepts: a prompt that replaced its own instructions would
// take away the tool guidance and the rules the agent runs on. Override would
// be advertised as mode.override.
type SessionSystemPromptCapabilities struct{}

// ---- ACP session/list ----

// SessionListParams are parameters for session/list.
type SessionListParams struct {
	Cursor *string `json:"cursor,omitempty"`
	CWD    *string `json:"cwd,omitempty"`
}

// SessionListInfo is one row returned from session/list.
type SessionListInfo struct {
	SessionID string  `json:"sessionId"`
	CWD       string  `json:"cwd"`
	Title     *string `json:"title,omitempty"`
	UpdatedAt *string `json:"updatedAt,omitempty"`
	// AdditionalDirectories is the complete ordered list of extra workspace
	// roots the session carries. Omitted when it carries none.
	AdditionalDirectories []string `json:"additionalDirectories,omitempty"`
}

// SessionListResult is the response payload for session/list.
type SessionListResult struct {
	Sessions   []SessionListInfo `json:"sessions"`
	NextCursor *string           `json:"nextCursor,omitempty"`
}

// ---- ACP session/prompt ----

// SessionPromptParams are the parameters for session/prompt.
type SessionPromptParams struct {
	SessionID  string                 `json:"sessionId"`
	Prompt     []ContentBlock         `json:"prompt"`
	Meta       map[string]interface{} `json:"_meta,omitempty"`
	ImageParts []ImagePartRef         `json:"imageParts,omitempty"`
}

// ImagePartRef carries an inline image or file for a multimodal agent prompt.
type ImagePartRef struct {
	// DataURL is a data URI ("data:<mime>;base64,<bytes>") or an HTTPS image URL.
	DataURL string `json:"data_url"`
	// Name is the original file name (informational).
	Name string `json:"name,omitempty"`
}

// SessionPromptResult is the response to session/prompt.
type SessionPromptResult struct {
	StopReason StopReason `json:"stopReason"`

	// SettingsNotice is set when the prompt was only settings commands: no
	// turn ran, and this is the answer (in-process callers only, never
	// serialised; a client over the wire got it as an agent message chunk).
	SettingsNotice string `json:"-"`

	// StopNotice says, in words for the user, why a turn that ended with
	// max_turns or max_tokens stopped before its answer (in-process callers
	// only, never serialised; the session's UI log keeps it as a notice).
	StopNotice string `json:"-"`
}

// StopReason describes why a prompt turn ended.
type StopReason string

const (
	StopReasonEndTurn   StopReason = "end_turn"
	StopReasonMaxTokens StopReason = "max_tokens"
	StopReasonMaxTurns  StopReason = "max_turns"
	StopReasonRefused   StopReason = "agent_refused"
	StopReasonCancelled StopReason = "cancelled"
)

// ---- ACP session/cancel ----

// SessionCancelParams are the parameters for the session/cancel notification.
type SessionCancelParams struct {
	SessionID string `json:"sessionId"`
}

// ---- ACP session/set_mode ----

// SessionSetModeParams are the parameters for session/set_mode.
type SessionSetModeParams struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

// SessionSetConfigOptionParams are the parameters for session/set_config_option.
type SessionSetConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

// SessionSetConfigOptionResult is returned by session/set_config_option.
type SessionSetConfigOptionResult struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

// ---- ACP session/update ----

// SessionUpdateParams wraps a session update notification.
type SessionUpdateParams struct {
	SessionID string        `json:"sessionId"`
	Update    SessionUpdate `json:"update"`
}

// SessionUpdate is the discriminated union of all update types.
// The SessionUpdateType field selects the concrete type.
type SessionUpdate map[string]interface{}

// Update type constants for the "sessionUpdate" discriminator field.
const (
	UpdateTypePlan                    = "plan"
	UpdateTypeAgentMessageChunk       = "agent_message_chunk"
	UpdateTypeMessagePatch            = "message_patch"
	UpdateTypeUserMessageChunk        = "user_message_chunk"
	UpdateTypeToolCall                = "tool_call"
	UpdateTypeToolCallUpdate          = "tool_call_update"
	UpdateTypeCurrentModeUpdate       = "current_mode_update"
	UpdateTypeConfigOptionUpdate      = "config_option_update"
	UpdateTypeTokenUsage              = "token_usage"
	UpdateTypeUsage                   = "usage_update"
	UpdateTypeProviderUsage           = "provider_usage"
	UpdateTypeAvailableCommandsUpdate = "available_commands_update"
	UpdateTypeMessageQueue            = "message_queue"
	UpdateTypeTurnProgress            = "turn_progress"
	UpdateTypeBackgroundWake          = "background_wake"
	UpdateTypeSessionSettings         = "session_settings"
	UpdateTypeSessionGoal             = "session_goal"
	UpdateTypeGoalTurn                = "goal_turn"
	UpdateTypeSessionInfoUpdate       = "session_info_update"
	// UpdateTypeNotice is the standard live notice, a line for the person that
	// is not part of the transcript. Coddy sends it only to a client that
	// advertised clientCapabilities.session.notices.
	UpdateTypeNotice = "notice"
)

// NoticeUpdate is the standard live notice (ACP: notice). It reports something
// the person should see now - a settings change the agent made, a goal that
// paused - without it becoming part of the conversation: a client that keeps a
// transcript keeps none of it.
type NoticeUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // "notice"
	// Severity is a presentation hint: "info", "warning" or "error".
	Severity string `json:"severity"`
	// Title is the plain-text line that stands alone; Description adds a detail
	// a client may show under it or on demand.
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// Notice severities ACP names. They are a presentation hint and nothing else:
// a client draws them differently and decides what to do with them.
const (
	NoticeSeverityInfo    = "info"
	NoticeSeverityWarning = "warning"
	NoticeSeverityError   = "error"
)

// TurnOverride is a setting changed for a number of operator turns rather
// than for the session (--once, --count=N, a skill's frontmatter, the model's
// own switch_model call).
type TurnOverride struct {
	Setting string `json:"setting"`
	Value   string `json:"value"`
	// TurnsLeft counts the turns that have not started yet.
	TurnsLeft int `json:"turnsLeft"`
	// Active says the running turn holds this value.
	Active bool `json:"active,omitempty"`
}

// SessionSettings is the whole of a session's settings at one moment, what
// every surface mirrors: the session's own values, the permission mode the
// configuration would give back after a restart, and what is changed for the
// running and the next turns.
type SessionSettings struct {
	SessionID string `json:"sessionId"`
	// Version orders snapshots of one session that reach a client down more
	// than one connection; a client keeps the highest it has seen.
	Version            uint64   `json:"version"`
	Model              string   `json:"model"`
	Reasoning          string   `json:"reasoning,omitempty"`
	ServiceTier        string   `json:"serviceTier"`
	ServiceTierChoices []string `json:"serviceTierChoices,omitempty"`
	// ReasoningChoices are the levels the session's model offers, "off"
	// last where its provider can turn thinking off.
	ReasoningChoices         []string       `json:"reasoningChoices,omitempty"`
	Mode                     string         `json:"mode"`
	PermissionMode           string         `json:"permissionMode"`
	ConfiguredPermissionMode string         `json:"configuredPermissionMode"`
	Overrides                []TurnOverride `json:"overrides,omitempty"`
	// Toolset is the toolsets[] preset the session runs with, "default" for
	// none; empty, with ToolsetChoices, when the configuration has no preset.
	Toolset string `json:"toolset,omitempty"`
	// ToolsetChoices are the presets by name, then "default".
	ToolsetChoices []string `json:"toolsetChoices,omitempty"`
}

// SessionSettingsUpdate announces a change of a session's settings with the
// whole snapshot, and a one-line notice when the agent made the change itself.
type SessionSettingsUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"` // "session_settings"
	Settings      SessionSettings `json:"settings"`
	// Notice says what the agent changed itself - its switch_model call, a
	// skill's frontmatter - for a surface that shows it ("Model: qwen3.8-27b
	// for this session"); empty for a plain resend and for a change the
	// operator made, which the surface's selectors show already.
	Notice string `json:"notice,omitempty"`
	// Source names who asked for the change.
	Source string `json:"source,omitempty"`
}

// Goal statuses: what the supervisor does after the next turn of a session
// with a goal (docs/features/session-supervisor.md).
const (
	// GoalStatusActive: every turn end is checked against the objective and
	// unfinished work gets an automatic continuation.
	GoalStatusActive = "active"
	// GoalStatusPaused: kept, but nothing is checked or continued until it is
	// resumed - by the operator, or by the system with a reason (a usage
	// limit, turns that kept failing, a check that kept failing).
	GoalStatusPaused = "paused"
	// GoalStatusBlocked: the supervisor found that the work needs the
	// operator (a question, missing access, a conflict between the request
	// and the tests) or cannot be done, or continuations stopped making
	// progress. The reason says which.
	GoalStatusBlocked = "blocked"
	// GoalStatusComplete: the supervisor checked the result as met.
	GoalStatusComplete = "complete"
	// GoalStatusLimited: the continuation or token budget ran out first.
	GoalStatusLimited = "limited"
)

// SessionGoal is a session's goal as every surface shows it: the objective,
// where the supervisor stands, and what it found the last time it checked.
type SessionGoal struct {
	ID        string `json:"id"`
	Objective string `json:"objective"`
	Status    string `json:"status"`
	// StatusReason says why a goal is paused, blocked or limited: the
	// supervisor's question, the error that paused it.
	StatusReason string `json:"statusReason,omitempty"`
	SetAt        string `json:"setAt"`
	UpdatedAt    string `json:"updatedAt,omitempty"`
	// Continuations counts the automatic turns the goal has used, out of
	// MaxContinuations (supervisor.max_continuations).
	Continuations    int `json:"continuations"`
	MaxContinuations int `json:"maxContinuations"`
	// Checks counts the supervisor's verdicts.
	Checks int `json:"checks"`
	// ActiveMs is the wall time the goal's turns have run.
	ActiveMs int64 `json:"activeMs"`
	// TokensUsed sums uncached input and output tokens of the goal's turns;
	// TokenBudget is supervisor.token_budget, 0 for none.
	TokensUsed  int        `json:"tokensUsed"`
	TokenBudget int        `json:"tokenBudget,omitempty"`
	LastCheck   *GoalCheck `json:"lastCheck,omitempty"`
	Checklist   []GoalItem `json:"checklist,omitempty"`
	// Model and Reasoning are what /goal --model and --reasoning chose to
	// check this goal; empty when the goal follows supervisor.model or the
	// session's model and its default level.
	Model     string `json:"model,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
	// CheckModel and CheckReasoning are what the next check runs on: Model,
	// else supervisor.model, else the session's model; Reasoning, else that
	// model's default level, "default" when it offers levels but configures
	// no default, empty when it offers none.
	CheckModel     string `json:"checkModel,omitempty"`
	CheckReasoning string `json:"checkReasoning,omitempty"`
	// ThenFile is the follow-up file of a goal chain (/goal --then-file):
	// once the goal is met, its text becomes the goal of a new session.
	// ChainIndex is the goal's place in its chain: 0 for a goal the operator
	// set, N in the N-th session the chain opened. ContinuedFrom and
	// ContinuedIn are the sessions on either side.
	ThenFile      string `json:"thenFile,omitempty"`
	ChainIndex    int    `json:"chainIndex,omitempty"`
	ContinuedFrom string `json:"continuedFrom,omitempty"`
	ContinuedIn   string `json:"continuedIn,omitempty"`
}

// GoalCheck is one supervisor verdict.
type GoalCheck struct {
	// Verdict is met, not_met, needs_user or impossible.
	Verdict   string   `json:"verdict"`
	Reason    string   `json:"reason,omitempty"`
	Remaining []string `json:"remaining,omitempty"`
	// Verified says a met verdict was confirmed by the verifier, which read
	// the workspace itself.
	Verified bool   `json:"verified,omitempty"`
	At       string `json:"at,omitempty"`
	Model    string `json:"model,omitempty"`
}

// GoalItem is one requirement of the objective the supervisor tracks.
type GoalItem struct {
	Text string `json:"text"`
	// Status is met, not_met or unverified.
	Status   string `json:"status"`
	Evidence string `json:"evidence,omitempty"`
}

// SessionGoalUpdate publishes a session's goal after every change: set,
// cleared (Goal nil), paused, checked, continued.
type SessionGoalUpdate struct {
	SessionUpdate string       `json:"sessionUpdate"` // "session_goal"
	SessionID     string       `json:"sessionId,omitempty"`
	Goal          *SessionGoal `json:"goal"`
	// Version orders the snapshots of one session that reach a client down
	// more than one connection; a client keeps the highest it has seen.
	Version uint64 `json:"version"`
	// Notice is a one-line note for a surface that shows it ("Goal paused:
	// usage limit reached"); empty for a plain resend.
	Notice string `json:"notice,omitempty"`
}

// Goal turn kinds: why the supervisor started a turn nobody typed.
const (
	GoalTurnKickoff  = "kickoff"
	GoalTurnContinue = "continue"
	GoalTurnRecover  = "recover"
	GoalTurnResume   = "resume"
	GoalTurnWrapUp   = "wrapup"
)

// GoalTurnUpdate stands for the user-role message the supervisor opens a goal
// turn with: surfaces show a one-line row ("Goal check 2 of 10: tests still
// fail") instead of the instruction text the model reads.
type GoalTurnUpdate struct {
	SessionUpdate string   `json:"sessionUpdate"` // "goal_turn"
	Kind          string   `json:"kind"`
	Index         int      `json:"index,omitempty"`
	Limit         int      `json:"limit,omitempty"`
	Objective     string   `json:"objective"`
	Reason        string   `json:"reason,omitempty"`
	Remaining     []string `json:"remaining,omitempty"`
}

// QueuedMessage is one follow-up waiting for the running turn to read it.
type QueuedMessage struct {
	ID         string        `json:"id"`
	Text       string        `json:"text"`
	Mode       string        `json:"mode"`
	ImageParts []QueuedImage `json:"imageParts,omitempty"`
	CreatedAt  string        `json:"createdAt,omitempty"`
}

// QueuedImage describes an image that waits with a queued message: its name,
// type and size, never its bytes. Every change of a queue is published to
// every client of the session, so the bytes stay on the server until the agent
// reads the message or the operator takes it back.
type QueuedImage struct {
	Name      string `json:"name,omitempty"`
	MimeType  string `json:"mimeType,omitempty"`
	SizeBytes int    `json:"sizeBytes,omitempty"`
}

// MessageQueueUpdate publishes what the session's message queue holds now.
//
// It is sent on every change - a follow-up queued, one taken back, a batch read
// by the agent - so a client renders the queue from the update rather than
// polling, and a second client watching the same turn stays in step with the
// one that is typing.
type MessageQueueUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"` // "message_queue"
	SessionID     string          `json:"sessionId,omitempty"`
	Messages      []QueuedMessage `json:"messages"`
	// Version counts the changes of that session's queue. The same change
	// reaches a client down more than one connection - the turn's own stream
	// and the server-wide event stream - so frames can arrive out of order;
	// a client renders the highest version it has seen and drops the rest.
	Version uint64 `json:"version"`
}

// AvailableCommand is one slash command advertised to ACP clients.
type AvailableCommand struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Input       *AvailableCommandInput `json:"input,omitempty"`
}

// AvailableCommandInput is optional metadata for slash command text input.
type AvailableCommandInput struct {
	Hint string `json:"hint,omitempty"`
}

// AvailableCommandsUpdate publishes the current slash command catalog for a session.
type AvailableCommandsUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"` // "available_commands_update"
	AvailableCommands []AvailableCommand `json:"availableCommands"`
}

// PlanUpdate sends the agent's execution plan to the client.
type PlanUpdate struct {
	SessionUpdate string                 `json:"sessionUpdate"`
	Entries       []PlanEntry            `json:"entries"`
	Meta          map[string]interface{} `json:"_meta,omitempty"`
}

// PlanEntry is a single item in the agent's plan.
type PlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority,omitempty"` // "high", "medium", "low"
	Status   string `json:"status"`             // "pending", "in_progress", "completed", "failed"
	// ProviderID and ProviderIDGenerated are live todo metadata, not ACP fields.
	ProviderID          string `json:"-"`
	ProviderIDGenerated bool   `json:"-"`
}

// MessageChunkUpdate sends a text chunk from agent or user.
type MessageChunkUpdate struct {
	SessionUpdate string       `json:"sessionUpdate"` // "agent_message_chunk" or "user_message_chunk"
	Content       ContentBlock `json:"content"`
	// MessageID names the message the chunk belongs to: every chunk of one
	// message carries the same id, and a client reads a change of id as the
	// start of the next message. Omitted by senders that have no boundary to
	// report, which a client treats as one continuous message.
	MessageID string `json:"messageId,omitempty"`
}

// AssistantImage names a generated image stored with this session.
type AssistantImage struct {
	Name       string `json:"name"`
	MIMEType   string `json:"mime_type,omitempty"`
	Asset      string `json:"asset,omitempty"`
	URL        string `json:"url,omitempty"`
	PreviewURL string `json:"preview_url,omitempty"`
}

// AssistantImagesUpdate attaches generated images to the owning assistant row.
type AssistantImagesUpdate struct {
	SessionUpdate string           `json:"sessionUpdate"`
	MessageID     string           `json:"messageId"`
	Images        []AssistantImage `json:"images"`
}

// MessageID names one message of a session's history for the client receiving
// it: index is the position that message holds in that history, so the id a
// live chunk carries and the id the same message is replayed under are equal.
// Chunks of one message share their id, and a client reads a change of id as
// the start of the next message.
func MessageID(index int) string {
	return "msg_" + strconv.Itoa(index)
}

// ToolCallUpdate announces a new tool call.
type ToolCallUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // "tool_call"
	ToolCallID    string `json:"toolCallId"`
	Title         string `json:"title,omitempty"`
	// Name is the programmatic name of the tool that was invoked, beside the
	// human-readable Title a client shows. It carries no authorization
	// meaning: the permission gate decides, not this field.
	Name   string `json:"name,omitempty"`
	Kind   string `json:"kind,omitempty"` // the agent's kind ("read", "write", "run_command", "other"); the ACP server sends WireToolKind of it
	Status string `json:"status"`         // "pending"
	// Meta carries Coddy's extensions (_meta.coddy): agentTool marks the call
	// of an agent behind an acp model, titled by what it works on already.
	Meta map[string]interface{} `json:"_meta,omitempty"`
}

// ToolCallStatusUpdate reports progress on an existing tool call.
// Pending updates may carry a display-only input_preview in _meta.coddy.toolInputProgress.
type ToolCallStatusUpdate struct {
	SessionUpdate string                 `json:"sessionUpdate"` // "tool_call_update"
	ToolCallID    string                 `json:"toolCallId"`
	Status        string                 `json:"status"` // "pending", "in_progress", "completed", "failed", "cancelled"
	Content       []ToolCallResultItem   `json:"content,omitempty"`
	Meta          map[string]interface{} `json:"_meta,omitempty"` // ACP extensibility; Coddy uses coddy.toolResultPreview for truncated previews
}

// ToolCallResultItem wraps content in a tool call result.
type ToolCallResultItem struct {
	Type    string       `json:"type"` // "content"
	Content ContentBlock `json:"content"`
}

// ModeUpdate notifies the client that the current mode changed.
type ModeUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // "current_mode_update"
	CurrentModeID string `json:"currentModeId"`
}

// ConfigOptionUpdate sends the full session configuration options state to the client.
type ConfigOptionUpdate struct {
	SessionUpdate string         `json:"sessionUpdate"` // "config_option_update"
	ConfigOptions []ConfigOption `json:"configOptions"`
}

// TokenUsageUpdate reports token consumption for the current turn.
type TokenUsageUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"` // "token_usage"
	UsageKnown        *bool              `json:"usageKnown,omitempty"`
	SessionUsageKnown *bool              `json:"sessionUsageKnown,omitempty"`
	InputTokens       int                `json:"inputTokens"`
	OutputTokens      int                `json:"outputTokens"`
	TotalTokens       int                `json:"totalTokens"`
	CachedInputTokens int                `json:"cachedInputTokens,omitempty"`
	SessionTotals     *SessionTokenUsage `json:"sessionTotals,omitempty"`
	// ReasoningTokens is the part of OutputTokens the call spent reasoning, when
	// the provider breaks it out; a client shows it on the reasoning row of the
	// call that just finished.
	ReasoningTokens int `json:"reasoningTokens,omitempty"`
}

// SessionTokenUsage is the cumulative usage known at a completed model call.
type SessionTokenUsage struct {
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	TotalTokens       int `json:"totalTokens"`
	CachedInputTokens int `json:"cachedInputTokens,omitempty"`
}

// TurnProgressUpdate reports how far the running turn has come: when it was
// admitted and how many tokens the model has generated in it so far. A surface
// renders it as the turn's clock and token count next to what the agent is
// doing; before the first token it carries the clock alone.
//
// It is sent when the turn's loop starts, at most once a second while a model
// call streams, and after every call. OutputTokens sums what the provider
// reported for the turn's completed calls and an estimate of what the call in
// flight has streamed; Estimated says an estimate is part of the number, which
// stays true for a provider that reports no usage.
type TurnProgressUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // "turn_progress"
	// StartedAt is when the turn was admitted, RFC3339 with sub-second digits.
	StartedAt string `json:"startedAt"`
	// ElapsedMs is the turn's age when the update was written. A client whose
	// clock disagrees with the server's counts from its own now minus this.
	ElapsedMs    int64 `json:"elapsedMs"`
	OutputTokens int   `json:"outputTokens"`
	Estimated    bool  `json:"estimated"`
	// TokensPerSecond is absent until a streaming window has filled. Completed
	// reports the average across model calls, excluding time outside generation.
	TokensPerSecond *float64 `json:"tokensPerSecond,omitempty"`
	Completed       bool     `json:"completed,omitempty"`
	// Phase is TurnPhasePreparing on the update a turn sends as soon as it is
	// taken, while it still brings in its MCP servers and waits for its model's
	// context window; empty once the loop runs (issue #357).
	Phase string `json:"phase,omitempty"`
}

// TurnPhasePreparing is the TurnProgressUpdate phase of a turn that was taken
// and is not yet talking to its model.
const TurnPhasePreparing = "preparing"

// UsageUpdate reports how much of the model context window is currently occupied.
type UsageUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // "usage_update"
	Used          int    `json:"used"`
	Size          int    `json:"size"`
}

// SessionInfoUpdate announces a change of what the client lists the session
// by - its title. The title is always present, so a client cannot mistake a
// rename for a field that said nothing: a nil Title clears the title rather
// than leaving the old one in place.
type SessionInfoUpdate struct {
	SessionUpdate string  `json:"sessionUpdate"` // "session_info_update"
	Title         *string `json:"title"`
	// UpdatedAt is the moment of the change, ISO 8601. Nil when the caller
	// has no timestamp to offer.
	UpdatedAt *string `json:"updatedAt,omitempty"`
}

// ProviderUsageUpdate reports the provider-side account quota behind the
// session's model: how much of each metered window is spent, when it resets,
// the wallet balance for wallet keys, and whether a request would be refused
// right now. The provider types that fill it today are neuraldeep (GET
// /v1/limits on the hub), codex (the Codex backend's usage endpoint),
// devin (the seat-management status RPC) and a pi-acp row (the Google AI
// Ultra monthly allowance); consumers branch on ProviderType.
// The update never carries a credential, a hub URL, or a dollar amount.
//
// Relative durations (ResetInSec, RetryInSec, Rate.ResetInSec) are corrected
// for the snapshot's age when a cached snapshot is delivered, so a client can
// schedule its refresh from the value as received. Unsupported marks a
// provider type that has no usage source at all; Error marks a transport or
// credential failure (the windows, when present, are then Stale).
type ProviderUsageUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // "provider_usage"
	// Provider is the provider row name; ProviderType its wire type.
	Provider     string `json:"provider"`
	ProviderType string `json:"providerType"`
	// ObservedAt is the hub's own timestamp of the counters; FetchedAt is
	// the local time of the request that fetched them.
	ObservedAt string `json:"observedAt,omitempty"`
	FetchedAt  string `json:"fetchedAt,omitempty"`
	// Plan is the subscription tier (free, starter, pro); KeyName names the
	// key on the hub (never its value).
	Plan    string `json:"plan,omitempty"`
	KeyName string `json:"keyName,omitempty"`
	// Windows are the metered volumes: session, week, day.
	Windows []UsageWindow `json:"windows,omitempty"`
	// Rate is the live requests-per-minute window of the current minute.
	Rate *UsageRate `json:"rate,omitempty"`
	// CooldownSec is the pause the hub imposes after an exhausted session.
	CooldownSec int `json:"cooldownSec,omitempty"`
	// Wallet is the account's own balance in rubles, wallet keys only.
	Wallet *UsageWallet `json:"wallet,omitempty"`
	// Blocked reports that a chat request would be refused now; Blockers
	// lists why (session_exhausted, week_exhausted, rpm_exhausted,
	// session_cooldown, abuse_cooldown, daily_capacity_exhausted,
	// key_blocked, key_cap_blocked, wallet_empty, user_blocked).
	Blocked  bool     `json:"blocked"`
	Blockers []string `json:"blockers,omitempty"`
	// RetryAt is when the timed blockers lift (hub clock); RetryInSec the
	// same as a relative, age-corrected duration.
	RetryAt    string `json:"retryAt,omitempty"`
	RetryInSec int    `json:"retryInSec,omitempty"`
	// Unlimited marks a key without volume windows (wallet or bypass keys);
	// UnlimitedModels lists upstream model ids that bypass the windows on a
	// metered key. The snapshot is account-wide: a client compares the part
	// of its model selector after the first slash with this list.
	Unlimited       bool     `json:"unlimited,omitempty"`
	UnlimitedModels []string `json:"unlimitedModels,omitempty"`
	// BlockedModels lists upstream model ids the key may not call now, with
	// the reason and when the gate lifts. Unlike Blocked, which speaks for
	// the whole chat class, these gates cover part of the catalogue: the
	// account keeps answering for every other model, so a client must check
	// the list against its own selector rather than read Blocked alone.
	BlockedModels []UsageBlockedModel `json:"blockedModels,omitempty"`
	// Stale marks windows carried over from an earlier successful fetch
	// because the latest one failed (see Error).
	Stale bool `json:"stale,omitempty"`
	// Error is the failure kind of the latest fetch: "unauthorized",
	// "unavailable", or "invalid".
	Error string `json:"error,omitempty"`
	// Unsupported marks a provider type that has no usage source, or a row
	// whose usage limits panel is switched off (then Disabled says so).
	Unsupported bool `json:"unsupported,omitempty"`
	// Disabled marks a row whose type has a usage source but whose panel is
	// switched off in config (providers[].usage_limits_panel: false): the
	// row is never read and every surface stays quiet about it. Always
	// paired with Unsupported, so a client that knows only the older flag
	// hides the panel the same way.
	Disabled bool `json:"disabled,omitempty"`
	// RefreshPending says the snapshot is older than the turn that asked for
	// it and a refresh is deferred by the hub's pacing floor; RefreshInSec is
	// when it fires, so a client can schedule one follow-up read.
	RefreshPending bool `json:"refreshPending,omitempty"`
	RefreshInSec   int  `json:"refreshInSec,omitempty"`
	// Resuming marks the update the agent sends while a turn waits for a hit
	// limit to lift (agent.wait_for_limit_reset): Blocked with RetryAt from
	// the provider's own pause, re-sent every 20 s so the countdown stays
	// visible. It comes from the turn, not from the usage source, and the
	// next turn-end read replaces it.
	Resuming bool `json:"resuming,omitempty"`
}

// UsageWindow is one metered volume window of a ProviderUsageUpdate. The
// counters are optional: a percent-only window (day) omits them.
type UsageWindow struct {
	// ID is "session", "week", or "day"; Label is the display label the
	// provider uses for it ("3h", "week", "day").
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Used        *int    `json:"used,omitempty"`
	Limit       *int    `json:"limit,omitempty"`
	Remaining   *int    `json:"remaining,omitempty"`
	UsedPercent float64 `json:"usedPercent"`
	Exhausted   bool    `json:"exhausted,omitempty"`
	// ResetsAt is the hub's absolute reset time (display); ResetInSec the
	// age-corrected relative one (local deadlines).
	ResetsAt   string `json:"resetsAt,omitempty"`
	ResetInSec int    `json:"resetInSec,omitempty"`
}

// UsageRate is the live per-minute request window of a ProviderUsageUpdate.
type UsageRate struct {
	Used       int `json:"used"`
	Limit      int `json:"limit"`
	Remaining  int `json:"remaining"`
	ResetInSec int `json:"resetInSec"`
}

// UsageBlockedModel is one model refused right now while the account itself
// is fine: the provider's own reason and the moment it lifts.
type UsageBlockedModel struct {
	Model   string `json:"model"`
	Blocker string `json:"blocker,omitempty"`
	// RetryAt is when the gate lifts (provider clock); RetryInSec the same
	// as a relative duration.
	RetryAt    string `json:"retryAt,omitempty"`
	RetryInSec int    `json:"retryInSec,omitempty"`
}

// UsageWallet is the account's own money on the provider, in rubles. The
// balance may be negative on post-paid accounts.
type UsageWallet struct {
	BalanceRub  float64 `json:"balanceRub"`
	SpentRub30d float64 `json:"spentRub30d"`
}

// BackgroundWakeUpdate opens a turn nobody typed: background tasks the model
// started with a wake (notify_on_finish, on by default) finished, and the process
// started a turn to report them. It is sent once, before the turn's first
// message, in place of a message from the user: a client knows the turn was
// not typed, and shows nothing for it or a one-line note naming the tasks;
// session/load replays it in the same place.
type BackgroundWakeUpdate struct {
	SessionUpdate string               `json:"sessionUpdate"` // "background_wake"
	Tasks         []BackgroundWakeTask `json:"tasks"`
}

// BackgroundWakeTask is one finished task a woken turn reports.
type BackgroundWakeTask struct {
	ID string `json:"id"`
	// Kind is "command" or "agent".
	Kind  string `json:"kind,omitempty"`
	Label string `json:"label,omitempty"`
	// Agent names the subagent definition of an agent run.
	Agent string `json:"agent,omitempty"`
	// Status is succeeded, failed, timed_out or stopped.
	Status     string `json:"status"`
	ExitCode   *int   `json:"exitCode,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Error      string `json:"error,omitempty"`
}

// ---- ACP session/request_permission ----

// PermissionRequestParams are the parameters for session/request_permission.
type PermissionRequestParams struct {
	SessionID string             `json:"sessionId"`
	ToolCall  PermissionToolCall `json:"toolCall"`
	Options   []PermissionOption `json:"options"`

	// EffectivePermissionMode is the permission mode of the agent that asks,
	// for in-process senders only (never serialised). A subagent's request is
	// forwarded under its parent's session id, so a sender that decides
	// "bypass, auto-allow" from the session would apply the parent's mode to a
	// child whose definition narrowed it; when this is set, the sender uses it
	// instead of looking the session up.
	EffectivePermissionMode string `json:"-"`

	// SessionPermissionMode is the permission mode the asking session's gate
	// decided under - the running turn's, the session's override, or the
	// configuration's - stamped on every request for in-process senders only
	// (never serialised). A sender that answers bypass itself reads it
	// instead of the configuration, so a session switched to ask on a server
	// configured for bypass is still asked (permission.AutoApproves).
	SessionPermissionMode string `json:"-"`

	// Forced marks a prompt a person must answer, for in-process senders only
	// (never serialised): a PreToolUse hook's ask, or a shell command the
	// decisions safety check did not clear. No sender answers it by itself,
	// whatever the mode; one with nobody to ask refuses it.
	Forced bool `json:"-"`
}

// PermissionToolCall describes the tool call needing permission.
type PermissionToolCall struct {
	ToolCallID string               `json:"toolCallId"`
	Title      string               `json:"title,omitempty"`
	Name       string               `json:"name,omitempty"`
	Kind       string               `json:"kind,omitempty"`
	Status     string               `json:"status"`
	Content    []ToolCallResultItem `json:"content,omitempty"`
}

// PermissionOption is a choice presented to the user.
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // "allow_once", "allow_always", "reject_once"
}

// PermissionResult is the client's response to a permission request.
type PermissionResult struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId"`
	// Reason explains a refusal the user never saw - a subagent's prompt that
	// reached nobody, say. It is local to this process (the wire shape is
	// fixed by the protocol) and only ever widens what the model is told.
	Reason string `json:"-"`
}

// UnmarshalJSON accepts both response shapes seen from ACP clients.
//
// The protocol nests the outcome in its own object, which is what Zed sends:
//
//	{"outcome": {"outcome": "selected", "optionId": "allow"}}
//	{"outcome": {"outcome": "cancelled"}}
//
// Coddy's own surfaces (console, web UI, remote client) and some editor
// extensions send the flat form instead:
//
//	{"outcome": "selected", "optionId": "allow"}
//
// Decoding the nested form into a plain string used to fail, and the caller
// read that failure as a cancellation - every approval from a spec-compliant
// client turned into "permission denied by user".
func (p *PermissionResult) UnmarshalJSON(data []byte) error {
	var wire struct {
		Outcome  json.RawMessage `json:"outcome"`
		OptionID string          `json:"optionId"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	p.Outcome = ""
	p.OptionID = wire.OptionID
	if len(wire.Outcome) == 0 {
		return nil
	}
	var flat string
	if err := json.Unmarshal(wire.Outcome, &flat); err == nil {
		p.Outcome = flat
		return nil
	}
	var nested struct {
		Outcome  string `json:"outcome"`
		OptionID string `json:"optionId"`
	}
	if err := json.Unmarshal(wire.Outcome, &nested); err != nil {
		return err
	}
	p.Outcome = nested.Outcome
	if nested.OptionID != "" {
		p.OptionID = nested.OptionID
	}
	return nil
}

// ---- ACP session/request_question ----

// QuestionOption is one selectable choice for QuestionPrompt.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// QuestionPrompt is one interactive question with optional header and multiple choice flags.
type QuestionPrompt struct {
	Header   string           `json:"header,omitempty"`
	Question string           `json:"question"`
	Options  []QuestionOption `json:"options"`
	Multiple bool             `json:"multiple,omitempty"`
	// Custom asks the client to offer a free-text answer beside the options.
	// It is on unless the question turns it off (issue #257): a document that
	// leaves the key out decodes as true, and the key is always written, so a
	// client can tell a question that turned it off from one that said nothing.
	// Only decoding applies that default: a Go literal that leaves the field
	// out builds a question with the answer turned off.
	Custom bool `json:"custom"`
}

// UnmarshalJSON reads a question whose custom key is missing as one that
// offers the user's own answer: the model, an older server and a hand-written
// client all leave it out when they mean the default.
func (q *QuestionPrompt) UnmarshalJSON(data []byte) error {
	type plain QuestionPrompt
	p := plain{Custom: true}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*q = QuestionPrompt(p)
	return nil
}

// QuestionRequestParams are the parameters for session/request_question.
type QuestionRequestParams struct {
	SessionID  string           `json:"sessionId"`
	RequestID  string           `json:"requestId"`
	ToolCallID string           `json:"toolCallId,omitempty"`
	Questions  []QuestionPrompt `json:"questions"`
}

// QuestionResult is the client's response to session/request_question.
type QuestionResult struct {
	Answers [][]string `json:"answers"`
}

// ---- ACP elicitation/create ----

// ElicitationModeForm is the elicitation mode Coddy sends: the client renders
// the requested schema as a form and answers with its values.
const ElicitationModeForm = "form"

// CreateElicitationRequest is the agent's request for structured user input.
// It is the standard replacement for session/request_question: the same
// questions, rendered by any client that implements elicitation.
type CreateElicitationRequest struct {
	// SessionID and ToolCallID scope the request the way the question tool's
	// own request was scoped.
	SessionID  string `json:"sessionId"`
	ToolCallID string `json:"toolCallId,omitempty"`
	// Message is the prompt over the form.
	Message string `json:"message"`
	// Mode selects the elicitation kind; Coddy sends "form".
	Mode string `json:"mode"`
	// RequestedSchema describes the form fields when Mode is "form".
	RequestedSchema *ElicitationSchema `json:"requestedSchema,omitempty"`
}

// ElicitationSchema is a JSON Schema object of primitive-typed properties:
// the form the client renders.
type ElicitationSchema struct {
	Type        string `json:"type"` // "object"
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// Properties maps a field name to its control.
	Properties map[string]ElicitationPropertySchema `json:"properties"`
	// Required names the fields the user must fill.
	Required []string `json:"required,omitempty"`
}

// ElicitationPropertySchema is one form field. The ACP variants (string,
// number, integer, boolean, array) are flattened into one struct: Type picks
// the control and only the fields of that control are written, since every
// one of them is omitted when empty.
type ElicitationPropertySchema struct {
	Type        string `json:"type"` // "string" | "number" | "integer" | "boolean" | "array"
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// Enum offers untitled single-select choices on a string field.
	Enum []string `json:"enum,omitempty"`
	// OneOf offers titled single-select choices on a string field.
	OneOf []EnumOption `json:"oneOf,omitempty"`
	// Items describes the choices of a multi-select array field.
	Items *MultiSelectItems `json:"items,omitempty"`
}

// EnumOption is one titled choice of a single-select field.
type EnumOption struct {
	Const       string `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// MultiSelectItems describes the choices of a multi-select array field. Enum
// offers untitled labels under Type "string"; AnyOf offers titled ones and
// leaves Type empty, since the titled variant is MCP's {"anyOf": [...]} and a
// "type":"string" beside it would name the untitled one. Exactly one of Enum
// and AnyOf is written.
type MultiSelectItems struct {
	Type  string       `json:"type,omitempty"` // "string" with Enum, empty with AnyOf
	Enum  []string     `json:"enum,omitempty"`
	AnyOf []EnumOption `json:"anyOf,omitempty"`
}

// Elicitation outcomes: what the client reports the user did with the form.
const (
	ElicitationAccept  = "accept"
	ElicitationDecline = "decline"
	ElicitationCancel  = "cancel"
)

// CreateElicitationResult is the client's answer to elicitation/create.
type CreateElicitationResult struct {
	// Action is "accept", "decline" or "cancel".
	Action string `json:"action"`
	// Content maps a field name to the value the user entered. Written on
	// "accept"; the other outcomes carry none.
	Content map[string]ElicitationContentValue `json:"content,omitempty"`
}

// ElicitationContentValue is one form field's answer: a single value, or the
// selections of a multi-select. It decodes whatever primitive the client sent
// and hands the caller the strings behind it, which is all the question tool's
// answer format carries.
type ElicitationContentValue struct {
	// Values holds the answer as text: one entry for a single-valued field,
	// one per selection for a multi-select. Empty for a null.
	Values []string
}

// UnmarshalJSON reads a field answer as strings. A string becomes one entry,
// an array becomes one entry per value it holds, a number keeps the digits the
// client wrote and a boolean becomes "true" or "false". Every value is decoded
// into a concrete type, never into interface{}: anything else a client sends -
// an object, a nested array - is kept as its compact JSON text, so a client
// that renders a control Coddy never asked for still gets its answer through
// to the model without the decoder building whatever structure it was sent.
func (v *ElicitationContentValue) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return err
		}
		out := make([]string, 0, len(items))
		for _, item := range items {
			text, ok, err := elicitationValueText(item)
			if err != nil {
				return err
			}
			if ok {
				out = append(out, text)
			}
		}
		v.Values = out
		return nil
	}
	text, ok, err := elicitationValueText(trimmed)
	if err != nil {
		return err
	}
	v.Values = nil
	if ok {
		v.Values = []string{text}
	}
	return nil
}

// elicitationValueText is the text of one answered value. ok is false for a
// null, which answers nothing.
func elicitationValueText(raw []byte) (text string, ok bool, err error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", false, nil
	}
	switch raw[0] {
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", false, err
		}
		return s, true, nil
	case 't', 'f':
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return "", false, err
		}
		return strconv.FormatBool(b), true, nil
	case '{', '[':
		var buf bytes.Buffer
		if err := json.Compact(&buf, raw); err != nil {
			return "", false, err
		}
		return buf.String(), true, nil
	default:
		var n json.Number
		if err := json.Unmarshal(raw, &n); err != nil {
			return "", false, fmt.Errorf("elicitation answer %s: %w", raw, err)
		}
		return n.String(), true, nil
	}
}

// MarshalJSON writes the answer the way the control that collected it would:
// one value when the field holds one, an array when it collected several.
func (v ElicitationContentValue) MarshalJSON() ([]byte, error) {
	switch len(v.Values) {
	case 0:
		return []byte("null"), nil
	case 1:
		return json.Marshal(v.Values[0])
	default:
		return json.Marshal(v.Values)
	}
}

// ---- Content blocks ----

// ContentBlock is a polymorphic content item used in prompts and messages.
//
// A "resource_link" block (ACP's baseline reference to something the agent
// can fetch itself) carries its fields at the top level: URI, Name and the
// optional MimeType, Title, Description and Size.
type ContentBlock struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	Resource *Resource `json:"resource,omitempty"`

	URI         string `json:"uri,omitempty"`
	Name        string `json:"name,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Size        *int64 `json:"size,omitempty"`
}

// Content block type values for agent_message_chunk (MessageChunkUpdate).
const (
	ContentTypeText      = "text"
	ContentTypeReasoning = "reasoning"
	// ContentTypeResource embeds a resource's contents; ContentTypeResourceLink
	// only names one (URI, Name) for the agent to read.
	ContentTypeResource     = "resource"
	ContentTypeResourceLink = "resource_link"
)

// Resource is a file or other resource referenced in a content block.
type Resource struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`

	// Mention describes a resource the agent resolved from an "@" reference.
	// It stays in the process: the model reads it as attributes of the
	// attachment element, and no client is ever sent it.
	Mention *ResourceMention `json:"-"`
}

// ResourceMention is what the attachment element of a resolved mention says
// besides the path and the body.
type ResourceMention struct {
	// Kind is the mention kind (internal/mention Kind*); empty for a file.
	Kind string
	// Name is the label; empty means the base name of the path.
	Name string
	// Typed is the reference as the user wrote it, without the "@".
	Typed string
	// Path is the local file or folder the mention read, empty for a meta
	// mention. Rules scoped to paths see it the way they see a file:// URI.
	Path string
}

// ---- fs methods (agent calls these on client) ----

// FSReadParams are the parameters for fs/read_text_file.
type FSReadParams struct {
	Path string `json:"path"`
}

// FSReadResult is the result of fs/read_text_file.
type FSReadResult struct {
	Content string `json:"content"`
}

// FSWriteParams are the parameters for fs/write_text_file.
type FSWriteParams struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// MessagePatch is one append, range replacement or clear of an assistant message.
// Start and End are Unicode code-point offsets, with End excluded.
type MessagePatch struct {
	Op    string `json:"op"`
	Start *int   `json:"start,omitempty"`
	End   *int   `json:"end,omitempty"`
	Text  string `json:"text,omitempty"`
}

// MessagePatchUpdate carries an atomic patch sequence of one assistant message.
// Revision increases once per update; clients ignore older revisions.
type MessagePatchUpdate struct {
	SessionUpdate string         `json:"sessionUpdate"`
	MessageID     string         `json:"messageId"`
	Revision      uint64         `json:"revision"`
	Patches       []MessagePatch `json:"patches"`
}
