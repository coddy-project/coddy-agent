// Package llm provides an abstraction over LLM providers.
package llm

import (
	"context"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/statistics"
)

// Role is the role of a conversation message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ImagePart is an image or file included in a multimodal user message.
type ImagePart struct {
	// DataURL is a data URI ("data:<mime>;base64,<bytes>") or an HTTPS image URL.
	DataURL string `json:"data_url"`
	// Name is the original file name (informational; not sent to the provider).
	Name string `json:"name,omitempty"`
	// FilePath is the absolute path where this file was saved on disk (session assets/).
	// When set the agent informs the model of this location so it can reference the file
	// directly without re-reading the base64 payload.
	FilePath string `json:"file_path,omitempty"`
	// ThumbnailPath is the absolute path of the persisted, bounded PNG preview
	// used by transcript clients. Providers never receive this file directly.
	ThumbnailPath string `json:"thumbnail_path,omitempty"`
	// MIMEType and Size describe the picture a part carries. A picture a tool
	// call showed the model is kept as its file (FilePath) with no DataURL,
	// and the agent builds the data URL from that file when a request goes
	// out, so the history holds no second, base64 copy of it.
	MIMEType string `json:"mime_type,omitempty"`
	Size     int    `json:"size,omitempty"`
}

// Message is a single turn in a conversation.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
	// ImageParts holds prompt attachments, tool-returned pictures and native
	// assistant image output. Provider projections decide which input pictures
	// a model reads; generated output keeps assistant ownership in storage.
	ImageParts []ImagePart `json:"image_parts,omitempty"`
	// Artifacts are downloadable session-owned files published by a completed
	// share_file call. They are metadata only and never provider prompt content.
	Artifacts []Artifact `json:"artifacts,omitempty"`
	Reasoning string     `json:"reasoning,omitempty"`
	// ReasoningSignature is the provider signature for the reasoning block (Anthropic extended
	// thinking). It is replayed unmodified with the exact Reasoning text on later requests when
	// thinking is enabled and the turn has tool calls; otherwise the Anthropic API rejects it.
	ReasoningSignature string `json:"reasoning_signature,omitempty"`
	// ResponsesReplay is private persistence for the original Responses output
	// of this assistant row. It is not a second transcript or an execution queue.
	ResponsesReplay *ResponsesReplay `json:"-"`
	// ReasoningDurationMs wall clock between first streamed reasoning delta and UI-equivalent finish
	// (first non-whitespace text delta or first tool-call chunk); omitted when unset or zero.
	ReasoningDurationMs int64 `json:"reasoning_duration_ms,omitempty"`
	// ReasoningTokens is what the reasoning of this step cost, as the provider
	// reported it (OpenAI-compatible usage.completion_tokens_details.reasoning_tokens,
	// the Codex backend's output_tokens_details.reasoning_tokens). It is there when
	// the provider kept the reasoning text to itself too; zero when it reported
	// nothing, which Anthropic and Devin never break out of the output.
	ReasoningTokens int `json:"reasoning_tokens,omitempty"`
	// Truncated marks an assistant message that stops partway through its text:
	// the model's output limit cut it off, and the assistant message after it,
	// when there is one, goes on from its last character, the model having been
	// asked to. The two are stored exactly as they were streamed at the join,
	// with the whitespace there left alone, and a history built from them, like
	// a reloaded transcript, joins them with nothing between. An answer of its
	// own a provider failure cut off is not marked, since the step run again
	// may start it over; a part of a continued answer a provider failure cut
	// off is, the step run again being asked to go on from it.
	Truncated bool `json:"truncated,omitempty"`
	// ToolCancelled marks a cancelled clock.sleep result for transcript replay.
	ToolCancelled bool       `json:"tool_cancelled,omitempty"`
	ToolCalls     []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID    string     `json:"tool_call_id,omitempty"` // for RoleTool messages
	// AgentUpdate is the text an asynchronous tool delivered to the user.
	// Replaying it for display must not add another row to the model input.
	AgentUpdate string `json:"agent_update,omitempty"`
	// Rules, on a RoleTool message, are the project rules the call brought
	// into play for the first time, rendered as the model reads them after
	// Content. They are kept apart from the output, which every surface shows
	// and the result eviction replaces, and are joined to it only in what the
	// provider is sent; written once with the result, they replay byte for
	// byte on every later request.
	Rules string `json:"rules,omitempty"`
	// CommandPreviewID records the decision to preview this result from its
	// first send. Content retains the original output for direct recovery.
	CommandPreviewID string `json:"command_preview_id,omitempty"`
	// RestoredCommandID links a successful direct recovery to the original
	// result, even if a hook changed the arguments or appended feedback.
	RestoredCommandID string `json:"restored_command_id,omitempty"`
	// FileMutationPaths is local replay evidence, not provider prompt content.
	// Nil means no execution evidence (including older transcripts); a non-nil
	// empty slice records no observed built-in filesystem mutation.
	FileMutationPaths *[]string `json:"file_mutation_paths,omitempty"`
	// FileObservationPaths records the lexical and resolved paths a built-in
	// read or grep saw at execution. An empty slice means nothing was observed;
	// nil denotes a legacy row. This is local replay evidence, not prompt data.
	FileObservationPaths *[]string `json:"file_observation_paths,omitempty"`
	// Model is the YAML models[].model selector used to generate this assistant message (HTTP/Coddy), if set.
	Model string `json:"model,omitempty"`
	// CreatedAt is RFC3339 timestamp in UTC when the message was appended to history (UI and Coddy REST).
	CreatedAt string `json:"created_at,omitempty"`
	// PlanDocument holds a persisted design plan snapshot for the bundled UI (excluded from LLM prompts).
	PlanDocument *PlanDocumentSnapshot `json:"plan_document,omitempty"`
	// CompactionSummary marks a generated summary of earlier conversation history.
	// The messages the summary rows cover stay in the persisted transcript for
	// UI replay but are excluded from LLM prompts (see session.MessagesForLLM).
	CompactionSummary bool `json:"compaction_summary,omitempty"`
	// CompactionBlock marks a summary row that continues the summaries before
	// it instead of replacing them: it covers only the messages between the
	// previous summary row and itself, and the model reads it after them (see
	// session.LLMWindow). A summary row without it starts the chain, which is
	// what every row written before the chain existed does.
	CompactionBlock bool `json:"compaction_block,omitempty"`
	// CompactionKeepFirst marks a summary row that retold every summary row
	// between the first of the chain in front of it and itself: that first row
	// stays in the window ahead of it (session.LLMWindow), so the chain a
	// merge leaves is its oldest row, the merge, and the blocks written after
	// it. It matters only on a row that can start a chain (no CompactionBlock);
	// the mark on a block row is inert. A summary row without it starts the
	// chain by replacing everything before it, as every row written before the
	// merge existed does.
	CompactionKeepFirst bool `json:"compaction_keep_first,omitempty"`
	// CompactionParents counts the immediately preceding active summaries
	// replaced by this block. A merge has at least two parents.
	CompactionParents int `json:"compaction_parents,omitempty"`
	// CompactionDepth is one above the deepest parent of a merge. A new
	// summary of conversation rows has depth zero.
	CompactionDepth int `json:"compaction_depth,omitempty"`
	// BackgroundWake marks a user-role message no person typed: the one a
	// finished notify_on_finish task started a turn with (excluded from what
	// the provider is sent; the Content still is).
	BackgroundWake *BackgroundWake `json:"background_wake,omitempty"`
	// GoalTurn marks a user-role message no person typed: the one the session
	// supervisor opened a goal turn with - the kickoff of a new goal, a
	// continuation after a check found work left, a recovery after a stalled
	// or failed turn. Surfaces show a one-line row instead of the text, which
	// the model reads like any other user message.
	GoalTurn *GoalTurn `json:"goal_turn,omitempty"`
	// InterruptedTurn marks the host's record that the person cancelled the
	// preceding request. It is an instruction not to resume that request, shown
	// as a system notice rather than as something the person typed.
	InterruptedTurn bool `json:"interrupted_turn,omitempty"`
	// FollowUp marks a user-role message the user queued while a turn ran: it
	// belongs to that turn and does not open one of its own, so a compaction
	// never takes it for the prompt being answered (session.OpeningPromptIndex).
	// Persisted with the transcript, so the distinction survives a restart.
	FollowUp bool `json:"follow_up,omitempty"`
	// Goal is the id of the session goal that was active when the row was
	// stored: the supervisor reads a goal's rows as its evidence. Neither it
	// nor RiskAcknowledged is ever sent to a provider.
	Goal string `json:"goal,omitempty"`
	// RiskAcknowledged marks an assistant row of a goal whose run_command
	// calls the supervisor's risk gate blocked the goal on and /goal resume
	// accepted, so they do not block it again.
	RiskAcknowledged bool `json:"risk_acknowledged,omitempty"`
	// Ephemeral marks a message built for one request and never stored: the
	// turn-context block the agent appends after the history. A provider
	// that keeps the conversation on its side (acp) sends it with the prompt
	// and leaves it out of what it remembers having sent.
	//
	// Such a message is always a RoleUser one at the end of the slice, and the
	// prompt-cache marks depend on it: trailingEphemeral counts them here and
	// the Anthropic provider applies that count to the messages it built, one
	// per message. An Ephemeral message of another role, or one that a
	// provider folds into its neighbour, would move the tail mark onto a turn
	// no later request repeats.
	Ephemeral bool `json:"-"`
	// DynamicSystem is the alternate content of a system message for adapters
	// that send volatile host instructions separately from the input prefix.
	DynamicSystem string `json:"-"`
	// Runtime classifies an agent-generated ephemeral user tail. Content keeps
	// the legacy rendition for adapters that do not support dynamic instructions.
	Runtime *RuntimeContext `json:"-"`
	// CodexTime stays on the turn's working copy so subsequent steps replay
	// the same developer items without storing them as conversation text.
	CodexTime *CodexTime `json:"-"`
	// AgentTools, on an assistant message, are the tool calls the agent
	// behind an acp model ran on its own side while it wrote this answer,
	// in the order it announced them: shown as tool rows on every surface,
	// never a call Coddy runs. Bounded untrusted previews reach the supervisor,
	// compaction summarizer and ACP text replay, never as executable calls.
	// Output holds the first lines of each call's output; the session's
	// tool_calls folder keeps the whole.
	AgentTools []AgentToolCall `json:"agent_tools,omitempty"`
	// CutOffTool locates a display-only row that was never run. The tool-call
	// sidecar stores its result and data; this is never a call in LLM history.
	CutOffTool *CutOffToolRef `json:"cut_off_tool,omitempty"`
}

// CutOffToolRef links an assistant step to its discarded tool in the UI.
type CutOffToolRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RuntimeContext separates host instructions from runtime data that must keep
// user authority. Only the Responses adapter may move Instructions out of input.
type RuntimeContext struct {
	Instructions string
	UserData     string
	// FallbackReason is a local diagnostic code, never part of model input.
	FallbackReason string
	// AppendOnly is an agent-owned snapshot, not parsed from message content.
	AppendOnly *ResponsesRuntimeState
	// AppendOnlyInstructions is trusted standing guidance kept out of the
	// state item. A change to it changes the guarded prefix.
	AppendOnlyInstructions string
	// AppendOnlyAuthority binds local policy that is not expressed in the wire
	// request. It is an opaque digest and is never added to model input.
	AppendOnlyAuthority string
	// AppendOnlyUserData omits facts carried in the typed workspace item.
	// Nil keeps the ordinary request-only UserData.
	AppendOnlyUserData *string
}

const RuntimeFallbackUnsupportedCapability = "unsupported_capability"

// AgentToolCall is a tool call an agent ran on its own side: the agent
// behind an acp provider reads, edits and runs commands with tools of its
// own and reports them, and Coddy shows them.
type AgentToolCall struct {
	// ID identifies the call: the agent's own id in a stream chunk, the id
	// of its tool row ("acp_" and the agent's id) in a stored message.
	ID string `json:"id"`
	// Title names the call by what it works on ("read notes.txt").
	Title string `json:"title"`
	// ToolName is the programmatic name of the tool the agent invoked, when it
	// reported one (ACP's `toolCall.name`). A call whose title is only the
	// tool's bare name is titled by this instead, so a row reads
	// "fs_read_file" rather than "other". Empty when the agent named none.
	ToolName string `json:"tool_name,omitempty"`
	// Kind is the agent's tool kind (ACP: read, edit, delete, move, search,
	// execute, think, fetch, other).
	Kind string `json:"kind,omitempty"`
	// Status is pending, in_progress, completed, failed or cancelled.
	Status string `json:"status"`
	// Input is what the call was given, as the agent reported it.
	Input string `json:"input,omitempty"`
	// Output is what it produced: all of it in a stream chunk (bounded),
	// its first lines in a stored message.
	Output string `json:"output,omitempty"`
	// OutputLines is how many lines the output had when a stored message
	// keeps only its first ones; 0 when it keeps all of it.
	OutputLines int `json:"output_lines,omitempty"`
	// TextOffset is how much of the answer the agent had written when it
	// announced this call, in characters of Message.Content (runes, not
	// bytes: a surface counts the answer in characters). An agent writes a
	// line, runs a tool, writes the next line; the whole of it is one
	// assistant message, so without this a surface rebuilding the turn from
	// the transcript can only draw every call before the whole answer. A
	// surface splits the answer at these offsets and puts each call where it
	// happened. Zero on a call announced before any text, and on a message
	// stored before the offsets were kept.
	TextOffset int `json:"text_offset,omitempty"`
}

type Artifact struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	SHA256             string `json:"sha256"`
	Size               int64  `json:"size"`
	SourcePath         string `json:"source_path,omitempty"`
	SourceRelativePath string `json:"source_relative_path,omitempty"`
}

// PlanDocumentSnapshot is a persisted design plan row in the session transcript.
type PlanDocumentSnapshot struct {
	Slug      string `json:"slug"`
	Name      string `json:"name,omitempty"`
	Overview  string `json:"overview,omitempty"`
	Content   string `json:"content"`
	Body      string `json:"body,omitempty"`
	Path      string `json:"path,omitempty"`
	Discarded bool   `json:"discarded,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// ToolCall represents a tool invocation requested by the LLM.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	InputJSON string `json:"input"` // raw JSON arguments
}

// ToolDefinition describes a tool available to the LLM.
type ToolDefinition struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	InputSchema interface{} `json:"input_schema"` // JSON Schema object
}

// Response is the LLM's reply to a completion request.
type Response struct {
	GeneratedImages []GeneratedImage

	// ServiceTier is the mode reported by the provider, never inferred from the request.
	ServiceTier string
	Content     string
	ToolCalls   []ToolCall
	// CutToolCall identifies an announced but withheld call for output-limit recovery.
	// It is never part of the executable ToolCalls batch or the transcript.
	CutToolCall *ToolCall `json:"-"`
	// Reasoning is the exact (unmodified) reasoning text, when the provider returns one.
	Reasoning string
	// ReasoningSignature pairs with Reasoning for providers that sign reasoning blocks (Anthropic).
	ReasoningSignature string
	ResponsesReplay    *ResponsesReplay `json:"-"`
	// ResponsesProjection proves the input of this accepted main request, not
	// a failed attempt that might have preceded it on another route.
	ResponsesProjection ResponsesProjection `json:"-"`
	// StopReason explains why generation stopped.
	// "end_turn" | "tool_use" | "max_tokens"
	StopReason string
	// InputTokens and OutputTokens are for usage tracking. InputTokens is the
	// whole prompt, like OpenAI prompt_tokens: a provider that reports cache
	// reads and cache writes apart from the rest (Anthropic, Devin) adds them in.
	InputTokens  int
	OutputTokens int
	// UsageKnown marks an explicitly reported complete usage, including zero.
	UsageKnown bool
	// UsageIncomplete means the provider did not report both token counters.
	UsageIncomplete bool
	// CachedInputTokens is the part of InputTokens the provider served from its
	// prompt cache instead of processing again (OpenAI
	// usage.prompt_tokens_details.cached_tokens, Anthropic
	// cache_read_input_tokens). Zero when the provider reports nothing, which
	// is not the same as a miss - most OpenAI-compatible servers omit it.
	CachedInputTokens int
	// CacheWrites breaks out Anthropic writes already counted in InputTokens.
	CacheWrites statistics.CacheWrites `json:"-"`
	// ReasoningTokens is the part of OutputTokens the model spent reasoning, when
	// the provider breaks it out (see Message.ReasoningTokens); zero otherwise.
	ReasoningTokens int
}

// StreamChunk is a single chunk streamed from the LLM.
type StreamChunk struct {
	GeneratedImage         *GeneratedImage
	ImageGenerationStarted bool

	TextDelta      string
	ReasoningDelta string
	// PrivateReasoningStarted signals model output without carrying its text.
	PrivateReasoningStarted bool
	// AgentTool is the state of a tool call the agent behind the provider
	// runs on its own side, sent whenever it changes (acp provider).
	AgentTool *AgentToolCall
	ToolCall  *ToolCall
	// ToolCallNamed carries a call the model has only begun to write: the name
	// is known, the arguments are still streaming. It exists so a surface can
	// say what is happening while that takes seconds, and it is never the call
	// itself - anything that executes a call, forwards it to a client or
	// persists it waits for ToolCall.
	// ToolCallDelta carries only an argument fragment, never an executable call.
	ToolCallDelta *ToolCall
	ToolCallNamed *ToolCall
	StopReason    string
	InputTokens   int
	OutputTokens  int
}

// Provider is the interface all LLM backends must implement.
type Provider interface {
	// Complete sends a non-streaming completion request.
	Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error)

	// Stream sends a streaming completion request, calling onChunk for each chunk.
	Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (*Response, error)
}

// ProviderInput selects an LLM backend and connection parameters.
type ProviderInput struct {
	// Name is the providers[].name entry this input came from. It labels
	// errors with the row and its address (empty leaves errors bare) and
	// scopes the Codex conversation identity to that row.
	Name         string
	Type         string
	Mode         string
	Region       string
	KimiIdentity string
	Model        string
	KimiMetadata *config.KimiModelMetadata
	Responses    config.ResponsesModelOptions
	APIKey       string
	BaseURL      string
	UserAgent    string
	CacheTTL     string
	// ProxyURL is the row's providers[].proxy setting as written: empty or
	// "inherit" follows the environment's proxy, "none" connects directly,
	// and a proxy URL goes through that proxy (config.ParseProxySetting).
	ProxyURL string
	// AuthPath is the Coddy-managed OAuth credential file for providers that use
	// browser sign-in instead of an API key.
	AuthPath string
	// NoCLILogin keeps a codex or devin row with no credential at AuthPath off
	// the machine-wide CLI login of its type (the Codex CLI's auth.json, the
	// Devin CLI's credentials): that login is one account and serves one row,
	// config.Config.CLILoginRow. The zero value lets the row use it.
	NoCLILogin  bool
	MaxTokens   int
	Temperature float64
	// TemperatureSet marks Temperature as asked for on the request rather than
	// read from the model's configuration, where zero means "not configured":
	// a set temperature is sent as is, zero included, and next to a reasoning
	// level too, where a configured one is left out.
	TemperatureSet bool
	TopP           *float64
	// ReasoningEffort is the reasoning level name, "off" to disable thinking where
	// the model supports it, or empty to keep the backend default.
	// OpenAI maps it to reasoning_effort; Anthropic maps it to an extended-thinking
	// token budget, or to output_config.effort for adaptive-thinking models.
	ReasoningEffort  string
	CodexUltraEffort string
	// ServiceTier preserves explicit empty strings; nil omits the parameter.
	ServiceTier *string
	// SupportedParameters is what the provider's model listing says the model
	// takes (supported_parameters, which OpenRouter-style aggregators publish),
	// nil when nothing is known. An OpenAI-compatible request reads it to send
	// the reasoning level the way the model takes it: the unified reasoning
	// object where reasoning_effort is not listed, and the Qwen3 chat-template
	// switch only where it is listed or nothing is known.
	SupportedParameters []string
	// RetryMax is the number of retries after the first failed attempt (default 3).
	RetryMax int
	// RetryDisabled turns retries off entirely (config llm_retry_max: 0). A zero
	// RetryMax alone still falls back to the default.
	RetryDisabled bool
	// RetryBase is the initial backoff between retries (default 1s).
	RetryBase time.Duration
	// RetryMaxDelay caps retry backoff (default 60s).
	RetryMaxDelay time.Duration
	// CallBudget bounds one call's time, sleeps on a limit included, to
	// what the caller's own timer allows (the agent's first-token timer);
	// zero means no such bound (see ResilientOptions.CallBudget).
	CallBudget time.Duration
	// RetryBudget caps the total the caller's unit of work spends on limits,
	// the LimitLedger's total plus this call; a longer pause fails fast as
	// a QuotaResetError. It counts only with RetryBudgetSet: unset means
	// the RetryMaxDelay ladder alone, set to zero means no sleep on a limit
	// at all (see ResilientOptions.RetryBudget).
	RetryBudget    time.Duration
	RetryBudgetSet bool
	// LimitLedger, when set, is charged with every sleep the wrapper takes
	// after a 429 and its total counts against RetryBudget, so the budget
	// spans the caller's unit of work (see ResilientOptions.Ledger).
	LimitLedger LimitLedger
	// MinInterval enforces a minimum gap between consecutive LLM calls (default 0).
	MinInterval time.Duration
	// DisableStream turns off the streaming transport (models[].stream: false):
	// Stream then issues one blocking request and replays the finished response.
	DisableStream bool
	// Timeout, when positive, bounds the entire HTTP request including the
	// streamed body read (providers[].timeout_ms). Zero means no client
	// timeout; the turn context stays the only bound.
	Timeout time.Duration
	// ACP is the agent of an acp row (providers[].acp): the program the
	// provider runs and talks to over the Agent Client Protocol. Nil on
	// every other type.
	ACP                  *config.ACPProviderConfig
	cursorDefaultCommand bool
	// StreamIdleTimeout, when positive, is how long a streamed response may
	// send nothing after its first bytes before the stream is cut as stalled
	// (agent.llm_stream_idle_timeout_ms): the call then fails with an error
	// IsStreamStalled recognises, next to whatever was delivered. Zero means
	// no such guard. A blocking answer (stream: false) arrives in one piece
	// and is never guarded.
	StreamIdleTimeout time.Duration
	// SessionID identifies the conversation whose prefix this call continues.
	// OpenCode uses it in x-opencode-session; Codex derives an opaque
	// session_id scoped to its route and credential identity; OpenAI Responses
	// derives prompt_cache_key from it. Standalone calls leave it empty.
	SessionID string
}

// neuralDeepBaseURL is the default NeuralDeep deployment; neuralDeepEndpoints
// holds the full allowlist a provider may select from.
const neuralDeepBaseURL = "https://api.neuraldeep.ru/v1"

func providerBaseURL(providerType, configured string) string {
	if providerType == "neuraldeep" {
		// Pinned to the official deployments: api_base picks between them and
		// anything else falls back to the default, so a hub-issued key cannot
		// be aimed at an arbitrary host. CODDY_NEURALDEEP_BASE_URL still
		// redirects the process as a whole for tests and stands.
		return neuralDeepAPIBase(configured)
	}
	if providerType == "opencode" {
		// Pinned to the official gateways for the same reason: an OpenCode key
		// only ever goes to opencode.ai. CODDY_OPENCODE_BASE_URL redirects the
		// process as a whole for tests and stands.
		return opencodeAPIBase(configured)
	}
	if providerType == "grok" {
		return grokBaseURL(configured)
	}
	return strings.TrimSpace(configured)
}

// neuralDeepEffectiveKey resolves the request credential for a neuraldeep
// provider: an explicit api_key (or command/env, already merged into APIKey)
// wins; otherwise the key stored by `coddy providers login` is used.
func neuralDeepEffectiveKey(explicit, authPath string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	key, err := LoadNeuralDeepKey(authPath)
	if err != nil {
		return ""
	}
	return key
}

type modelRequestDispatchKey struct{}

// WithModelRequestDispatch observes dispatch of the main conversation request,
// not provider preparation such as credential refresh or model discovery.
// HTTP uses the response headers as proof of delivery; ACP uses a successful
// prompt write or a matching reply. A retry may call dispatch again.
func WithModelRequestDispatch(ctx context.Context, dispatch func()) context.Context {
	if dispatch == nil {
		return ctx
	}
	return context.WithValue(ctx, modelRequestDispatchKey{}, dispatch)
}

func withoutModelRequestDispatch(ctx context.Context) context.Context {
	if modelRequestDispatch(ctx) != nil {
		return context.WithValue(ctx, modelRequestDispatchKey{}, (func())(nil))
	}
	return ctx
}

func modelRequestDispatch(ctx context.Context) func() {
	dispatch, _ := ctx.Value(modelRequestDispatchKey{}).(func())
	return dispatch
}

// NewProvider creates the appropriate Provider from a model definition.
func NewProvider(p ProviderInput) (Provider, error) {
	if err := p.checkRoute(); err != nil {
		return nil, err
	}
	// Never the SDK default client: the shared transport carries the HTTP/2
	// liveness pings and the stall guard (transport.go), and it is the route
	// the row's proxy setting chose (the environment's proxy unless it says
	// otherwise).
	hc, err := providerHTTPClient(p.ProxyURL, p.Timeout, p.StreamIdleTimeout)
	if err != nil {
		return nil, err
	}
	var inner Provider
	switch p.Type {
	case "openai":
		if p.Responses.UseAPI {
			inner, err = newAPIResponsesProvider(p, hc)
			if err != nil {
				return nil, err
			}
			break
		}
		op := newOpenAIProvider(p.Model, p.APIKey, providerBaseURL(p.Type, p.BaseURL), hc, p.MaxTokens, p.Temperature, p.ReasoningEffort, p.UserAgent)
		op.tempSet = p.TemperatureSet
		op.topP = p.TopP
		if ServiceTierSupported(p.Type, p.BaseURL) {
			op.serviceTier = p.ServiceTier
		}
		op.modelParams = p.SupportedParameters
		inner = op
	case "anthropic":
		ap := newAnthropicProvider(p.Model, p.APIKey, providerBaseURL(p.Type, p.BaseURL), hc, p.MaxTokens, p.Temperature, p.ReasoningEffort, p.UserAgent)
		ap.tempSet = p.TemperatureSet
		ap.blocking = p.DisableStream
		ap.hourCache = p.CacheTTL == "1h"
		inner = ap
	case "neuraldeep":
		op := newOpenAIProvider(p.Model, neuralDeepEffectiveKey(p.APIKey, p.AuthPath), providerBaseURL(p.Type, p.BaseURL), hc, p.MaxTokens, p.Temperature, p.ReasoningEffort, "")
		op.tempSet = p.TemperatureSet
		op.modelParams = p.SupportedParameters
		inner = op
	case "opencode":
		// One gateway, four wire protocols chosen per model id; the key is an
		// explicit api_key or the login `coddy providers login opencode`
		// stored, and every request carries Coddy's User-Agent and the
		// conversation's x-opencode-session over the row's proxy route.
		opencode, err := newOpenCodeProvider(p, hc)
		if err != nil {
			return nil, err
		}
		inner = opencode
	case "codex":
		// Codex uses ChatGPT OAuth credentials. APIKey and the configured BaseURL are
		// intentionally ignored: OAuth tokens go to the official Codex backend unless
		// the process itself opts out through CODDY_CODEX_BASE_URL.
		cp := newCodexProvider(p.Model, p.AuthPath, !p.NoCLILogin, codexBaseURL(), hc, p.MaxTokens, p.ReasoningEffort)
		cp.ultraEffort = p.CodexUltraEffort
		cp.capabilities = effectiveResponsesCapabilities(p, cp.baseURL)
		cp.scopeSession(p.SessionID, p.Name, p.ProxyURL)
		if ServiceTierSupported(p.Type, p.BaseURL) {
			cp.serviceTier = p.ServiceTier
		}
		inner = cp
	case "devin":
		// A Devin session token reaches the Devin API server only: api_base is
		// ignored, and CODDY_DEVIN_API_SERVER_URL moves the process as a whole.
		inner = newDevinProvider(p, hc)
	case "kimi":
		inner, err = newKimiLazyProvider(p)
		if err != nil {
			return nil, err
		}
	case "grok":
		// Empty SDK key: the tripper sets Authorization per request, after a
		// refresh when the CLI login is the credential. An explicit api_key
		// still wins and never opens the auth file.
		base := providerBaseURL(p.Type, p.BaseURL)
		hc, err = withGrokClient(hc, p, base)
		if err != nil {
			return nil, err
		}
		op := newOpenAIProvider(p.Model, "", base, hc, p.MaxTokens, p.Temperature, p.ReasoningEffort, "")
		op.tempSet = p.TemperatureSet
		op.topP = p.TopP
		op.modelParams = p.SupportedParameters
		inner = op
	case "acp":
		// A local agent over stdio: no HTTP client of Coddy's carries its
		// requests; the row's proxy reaches the agent as its environment.
		inner = newACPProvider(p)
	case config.CursorProviderType:
		inner = newCursorProvider(p)
	default:
		return nil, &UnsupportedProviderError{Provider: p.Type}
	}
	if p.DisableStream {
		// Inside the resilient wrap: a retry then re-issues a blocking call that has
		// emitted nothing yet, instead of replaying deltas a caller already consumed.
		inner = newBlockingProvider(inner)
	}
	// Outside the resilient wrap: retry classification reads the untouched
	// upstream error, and only what leaves for the caller carries the label.
	return labelProvider(applyResilientWrap(inner, p), p), nil
}

// UnsupportedProviderError is returned when the provider type is unknown.
type UnsupportedProviderError struct {
	Provider string
}

func (e *UnsupportedProviderError) Error() string {
	return "unsupported LLM provider: " + e.Provider
}
