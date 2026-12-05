package llm

import "context"

// Conversation describes the session a provider call belongs to. The agent
// loop puts it on the context of its own Stream call only (WithConversation);
// helpers that call a provider under the turn's context - compaction, titles,
// the goal judge - do not inherit it. Providers that keep state per
// conversation (the acp provider binds a Coddy session to one ACP session)
// read it; the others ignore it.
type Conversation struct {
	// SessionID is the Coddy session id.
	SessionID string
	// CWD is the session's workspace.
	CWD string
	// Mode is the session mode: agent, plan or ask.
	Mode string
	// PermissionMode is the session's permission mode (config.PermMode*).
	PermissionMode string
	// Restricted marks a turn the surface restricted to some of Coddy's
	// tools (a messenger sender who is not an admin): a provider whose
	// agent runs tools of its own refuses it, since the restriction does
	// not reach those.
	Restricted bool
	// AskEveryTime requires permission prompts even under automatic allow policies.
	AskEveryTime bool
	// AskPermission asks the person who holds the session, through whatever
	// surface answers the session's own permission prompts. Nil when nobody
	// can be asked.
	AskPermission func(ctx context.Context, req PermissionRequest) (PermissionAnswer, error)
	// AskQuestion asks the person structured multiple-choice questions.
	// ACP client extensions use it; nil skips with a cancelled outcome.
	AskQuestion func(ctx context.Context, req QuestionRequest) (QuestionAnswer, error)
	// ApplyPlan presents a design plan for acceptance. Nil skips with a
	// cancelled outcome.
	ApplyPlan func(ctx context.Context, req PlanApplyRequest) (PlanApplyResult, error)
	// UpdateTodos replaces or merges the session todo plan. Nil skips with a
	// cancelled outcome.
	UpdateTodos func(ctx context.Context, req TodoUpdateRequest) (TodoUpdateResult, error)
}

// PermissionRequest is a permission prompt a provider forwards to the person:
// the acp provider's agent asking before it runs one of its own tools.
type PermissionRequest struct {
	// ToolCallID identifies the agent's tool call.
	ToolCallID string
	Title      string
	// Kind is the ACP tool kind (read, edit, execute, ...).
	Kind string
	// Body is what the prompt shows: the tool call's content as text.
	Body string
	// Command is the shell command the agent asks to run, when the request
	// is for one and names it; empty for any other request.
	Command string
	// GrantScope and GrantDescription are derived locally, never from ACP fields.
	GrantScope       string
	GrantDescription string
	Options          []PermissionOption
}

// PermissionOption is one answer the prompt offers, as the agent named it.
type PermissionOption struct {
	ID   string
	Name string
	// Kind is allow_once, allow_always, reject_once or reject_always.
	Kind string
}

// PermissionAnswer is the person's answer: the option chosen, or none when
// the prompt was dismissed or nobody answered.
type PermissionAnswer struct {
	OptionID  string
	Cancelled bool
}

// QuestionRequest is a multiple-choice prompt a provider (or ACP client
// extension) forwards to the person.
type QuestionRequest struct {
	ToolCallID string
	Title      string
	Questions  []QuestionItem
}

// QuestionItem is one question of a QuestionRequest.
type QuestionItem struct {
	ID            string
	Prompt        string
	Options       []QuestionChoice
	AllowMultiple bool
}

// QuestionChoice is one selectable option of a QuestionItem.
type QuestionChoice struct {
	ID    string
	Label string
}

// QuestionAnswer is the person's reply to a QuestionRequest.
type QuestionAnswer struct {
	// Outcome is answered, skipped or cancelled.
	Outcome string
	Reason  string
	Answers []QuestionAnswerItem
}

// QuestionAnswerItem is the selected option ids for one question.
type QuestionAnswerItem struct {
	QuestionID        string
	SelectedOptionIDs []string
}

// PlanApplyRequest is a design plan an ACP client extension asks the person
// to accept.
type PlanApplyRequest struct {
	ToolCallID string
	Name       string
	Overview   string
	Plan       string
	Todos      []AgentTodo
	IsProject  bool
	Phases     []PlanPhase
}

// AgentTodo is one todo step in a plan or todo update from an ACP agent.
type AgentTodo struct {
	ID      string
	Content string
	Status  string
}

// PlanPhase groups todos under a named phase.
type PlanPhase struct {
	Name  string
	Todos []AgentTodo
}

// PlanApplyResult is the person's decision on a PlanApplyRequest.
type PlanApplyResult struct {
	// Outcome is accepted, rejected or cancelled.
	Outcome string
	Reason  string
	PlanURI string
}

// TodoUpdateRequest is a todo list update from an ACP agent extension.
type TodoUpdateRequest struct {
	ToolCallID string
	Todos      []AgentTodo
	Merge      bool
}

// TodoUpdateResult acknowledges a TodoUpdateRequest.
type TodoUpdateResult struct {
	// Outcome is accepted, rejected or cancelled.
	Outcome string
	Reason  string
	Todos   []AgentTodo
}

type conversationKey struct{}

// WithConversation returns ctx carrying conv.
func WithConversation(ctx context.Context, conv Conversation) context.Context {
	return context.WithValue(ctx, conversationKey{}, &conv)
}

// ConversationFrom returns the conversation ctx carries, or nil.
func ConversationFrom(ctx context.Context) *Conversation {
	conv, _ := ctx.Value(conversationKey{}).(*Conversation)
	return conv
}
