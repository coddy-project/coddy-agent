package acpcursor

import "context"

// Session holds the callbacks supplied by the session running Cursor.
// A missing callback cancels its request.
type Session struct {
	AskQuestion func(context.Context, QuestionRequest) (QuestionAnswer, error)
	ApplyPlan   func(context.Context, PlanApplyRequest) (PlanApplyResult, error)
	UpdateTodos func(context.Context, TodoUpdateRequest) (TodoUpdateResult, error)
}

// QuestionRequest is a multiple-choice prompt the Cursor agent forwards to the person.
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

// PlanApplyRequest is a design plan the Cursor agent asks the person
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

// TodoUpdateRequest is a todo list update from the Cursor agent.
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
