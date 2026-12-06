// Package acpcursor handles the Cursor agent's client requests over ACP.
package acpcursor

import (
	"context"
	"encoding/json"
	"strings"
)

// Handler translates Cursor requests into session actions. Its display callbacks
// only report work by Cursor: they never run a task or open an agent-provided path.
type Handler struct {
	Session
	ShowTool  func(Tool)
	ShowImage func(id, base64 string) bool
}

// Tool is a completed Cursor tool row to display in the prompt stream.
type Tool struct {
	ID, Title, Name, Input, Output string
}

func IsMethod(method string) bool { return strings.HasPrefix(method, "cursor/") }

// Interactive reports which requests can wait for a person.
func Interactive(method string) bool { return method == "cursor/ask_question" }

// Handle answers a Cursor request. A nil handler never invokes session callbacks.
func (h *Handler) Handle(ctx context.Context, method string, params json.RawMessage) any {
	switch method {
	case "cursor/ask_question":
		return h.askQuestion(ctx, params)
	case "cursor/create_plan":
		return h.createPlan(ctx, params)
	case "cursor/update_todos":
		return h.updateTodos(ctx, params)
	case "cursor/task":
		return h.task(params)
	case "cursor/generate_image":
		return h.generateImage(params)
	default:
		return outcome("cancelled")
	}
}

func outcome(name string) map[string]any {
	return map[string]any{"outcome": map[string]any{"outcome": name}}
}

type askQuestionParams struct {
	ToolCallID string `json:"toolCallId"`
	Title      string `json:"title"`
	Questions  []struct {
		ID            string `json:"id"`
		Prompt        string `json:"prompt"`
		AllowMultiple bool   `json:"allowMultiple"`
		Options       []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"options"`
	} `json:"questions"`
}

func (h *Handler) askQuestion(ctx context.Context, params json.RawMessage) any {
	var req askQuestionParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	if h == nil || h.AskQuestion == nil {
		return outcome("cancelled")
	}
	qr := QuestionRequest{ToolCallID: req.ToolCallID, Title: req.Title}
	for _, q := range req.Questions {
		item := QuestionItem{ID: q.ID, Prompt: q.Prompt, AllowMultiple: q.AllowMultiple}
		for _, o := range q.Options {
			item.Options = append(item.Options, QuestionChoice{ID: o.ID, Label: o.Label})
		}
		qr.Questions = append(qr.Questions, item)
	}
	ans, err := h.AskQuestion(ctx, qr)
	if err != nil || ctx.Err() != nil {
		return outcome("cancelled")
	}
	switch strings.ToLower(strings.TrimSpace(ans.Outcome)) {
	case "answered":
		answers := make([]map[string]any, 0, len(ans.Answers))
		for _, a := range ans.Answers {
			answers = append(answers, map[string]any{
				"questionId":        a.QuestionID,
				"selectedOptionIds": a.SelectedOptionIDs,
			})
		}
		return map[string]any{"outcome": map[string]any{"outcome": "answered", "answers": answers}}
	case "skipped":
		out := map[string]any{"outcome": "skipped"}
		if r := strings.TrimSpace(ans.Reason); r != "" {
			out["reason"] = r
		}
		return map[string]any{"outcome": out}
	default:
		return outcome("cancelled")
	}
}

type createPlanParams struct {
	ToolCallID string      `json:"toolCallId"`
	Name       string      `json:"name"`
	Overview   string      `json:"overview"`
	Plan       string      `json:"plan"`
	Todos      []todoWire  `json:"todos"`
	IsProject  bool        `json:"isProject"`
	Phases     []phaseWire `json:"phases"`
}

type todoWire struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

type phaseWire struct {
	Name  string     `json:"name"`
	Todos []todoWire `json:"todos"`
}

func (h *Handler) createPlan(ctx context.Context, params json.RawMessage) any {
	var req createPlanParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	if h == nil || h.ApplyPlan == nil {
		return outcome("cancelled")
	}
	pr := PlanApplyRequest{
		ToolCallID: req.ToolCallID,
		Name:       req.Name,
		Overview:   req.Overview,
		Plan:       req.Plan,
		IsProject:  req.IsProject,
		Todos:      todosFromWire(req.Todos),
	}
	for _, ph := range req.Phases {
		pr.Phases = append(pr.Phases, PlanPhase{Name: ph.Name, Todos: todosFromWire(ph.Todos)})
	}
	res, err := h.ApplyPlan(ctx, pr)
	if err != nil || ctx.Err() != nil {
		return outcome("cancelled")
	}
	switch strings.ToLower(strings.TrimSpace(res.Outcome)) {
	case "accepted":
		out := map[string]any{"outcome": "accepted"}
		if u := strings.TrimSpace(res.PlanURI); u != "" {
			out["planUri"] = u
		}
		return map[string]any{"outcome": out}
	case "rejected":
		out := map[string]any{"outcome": "rejected"}
		if r := strings.TrimSpace(res.Reason); r != "" {
			out["reason"] = r
		}
		return map[string]any{"outcome": out}
	default:
		return outcome("cancelled")
	}
}

type updateTodosParams struct {
	ToolCallID string     `json:"toolCallId"`
	Todos      []todoWire `json:"todos"`
	Merge      bool       `json:"merge"`
}

func (h *Handler) updateTodos(ctx context.Context, params json.RawMessage) any {
	var req updateTodosParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	todos := todosFromWire(req.Todos)
	if h == nil || h.UpdateTodos == nil {
		return outcome("cancelled")
	}
	res, err := h.UpdateTodos(ctx, TodoUpdateRequest{
		ToolCallID: req.ToolCallID,
		Todos:      todos,
		Merge:      req.Merge,
	})
	if err != nil || ctx.Err() != nil {
		return outcome("cancelled")
	}
	switch strings.ToLower(strings.TrimSpace(res.Outcome)) {
	case "accepted":
		outTodos := res.Todos
		if len(outTodos) == 0 {
			outTodos = todos
		}
		wire := make([]map[string]any, 0, len(outTodos))
		for _, t := range outTodos {
			wire = append(wire, map[string]any{
				"id":      t.ID,
				"content": t.Content,
				"status":  todoStatus(t.Status),
			})
		}
		return map[string]any{"outcome": map[string]any{"outcome": "accepted", "todos": wire}}
	case "rejected":
		out := map[string]any{"outcome": "rejected"}
		if r := strings.TrimSpace(res.Reason); r != "" {
			out["reason"] = r
		}
		return map[string]any{"outcome": out}
	default:
		return outcome("cancelled")
	}
}

type taskParams struct {
	ToolCallID   string          `json:"toolCallId"`
	Description  string          `json:"description"`
	Prompt       string          `json:"prompt"`
	SubagentType json.RawMessage `json:"subagentType"`
	Model        string          `json:"model"`
	AgentID      string          `json:"agentId"`
	DurationMs   *int64          `json:"durationMs"`
}

func (h *Handler) task(params json.RawMessage) any {
	var req taskParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	if h != nil && h.ShowTool != nil {
		title := strings.TrimSpace(req.Description)
		if title == "" {
			title = "Subagent task"
		}
		input, _ := json.Marshal(map[string]any{
			"prompt":       req.Prompt,
			"subagentType": json.RawMessage(req.SubagentType),
			"model":        req.Model,
			"agentId":      req.AgentID,
		})
		id := strings.TrimSpace(req.ToolCallID)
		if id == "" {
			id = "cursor_task"
		}
		h.ShowTool(Tool{ID: id, Title: title, Name: "cursor_task", Input: string(input)})
	}
	out := map[string]any{"outcome": "completed"}
	if id := strings.TrimSpace(req.AgentID); id != "" {
		out["agentId"] = id
	}
	if req.DurationMs != nil {
		out["durationMs"] = *req.DurationMs
	}
	return map[string]any{"outcome": out}
}

type generateImageParams struct {
	ToolCallID          string   `json:"toolCallId"`
	Description         string   `json:"description"`
	FilePath            string   `json:"filePath"`
	ReferenceImagePaths []string `json:"referenceImagePaths"`
	ImageData           string   `json:"imageData"`
}

func (h *Handler) generateImage(params json.RawMessage) any {
	var req generateImageParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	path := strings.TrimSpace(req.FilePath)
	id := strings.TrimSpace(req.ToolCallID)
	imageID := id
	if imageID == "" {
		imageID = "cursor_image"
	}
	if h != nil && (h.ShowImage == nil || !h.ShowImage(imageID, strings.TrimSpace(req.ImageData))) && h.ShowTool != nil {
		title := strings.TrimSpace(req.Description)
		if title == "" {
			title = "Generated image"
		}
		input, _ := json.Marshal(map[string]any{
			"description":         req.Description,
			"filePath":            path,
			"referenceImagePaths": req.ReferenceImagePaths,
		})
		if id == "" {
			id = "cursor_generate_image"
		}
		h.ShowTool(Tool{ID: id, Title: title, Name: "cursor_generate_image", Input: string(input), Output: path})
	}
	out := map[string]any{"outcome": "generated", "filePath": path}
	if d := strings.TrimSpace(req.ImageData); d != "" {
		out["imageData"] = d
	}
	return map[string]any{"outcome": out}
}

func todosFromWire(in []todoWire) []AgentTodo {
	out := make([]AgentTodo, 0, len(in))
	for _, t := range in {
		out = append(out, AgentTodo{ID: t.ID, Content: t.Content, Status: todoStatus(t.Status)})
	}
	return out
}

func todoStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "in_progress", "completed", "cancelled", "pending":
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return "pending"
	}
}
