// Package acpcursor is the ACP client extension for Cursor's agent (`agent acp`).
//
// It is loaded only when a provider row opts in with `acp.extensions: [cursor]`;
// nothing else of the row (its command, its auth_method) loads it. Processes
// for Claude/Codex/OpenCode carry no Cursor code path.
package acpcursor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// ExtensionName is the providers[].acp.extensions value that loads this package.
const ExtensionName = "cursor"

// Register installs this extension into the ACP client extension registry.
func Register() {
	llm.RegisterACPClientExtension(ExtensionName, New)
}

// New returns a Cursor ACP client extension instance.
func New() llm.ACPClientExtension { return extension{} }

type extension struct{}

func (extension) Handles(method string) bool {
	return strings.HasPrefix(method, "cursor/")
}

func (extension) Handle(ctx context.Context, method string, params json.RawMessage, host *llm.ACPExtHost) (any, error) {
	switch method {
	case "cursor/ask_question":
		return handleAskQuestion(ctx, host, params), nil
	case "cursor/create_plan":
		return handleCreatePlan(ctx, host, params), nil
	case "cursor/update_todos":
		return handleUpdateTodos(ctx, host, params), nil
	case "cursor/task":
		return handleTask(host, params), nil
	case "cursor/generate_image":
		return handleGenerateImage(host, params), nil
	default:
		return outcome("cancelled"), nil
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

func handleAskQuestion(ctx context.Context, host *llm.ACPExtHost, params json.RawMessage) any {
	var req askQuestionParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	if host == nil || host.Conv == nil || host.Conv.AskQuestion == nil {
		return outcome("cancelled")
	}
	qr := llm.QuestionRequest{ToolCallID: req.ToolCallID, Title: req.Title}
	for _, q := range req.Questions {
		item := llm.QuestionItem{ID: q.ID, Prompt: q.Prompt, AllowMultiple: q.AllowMultiple}
		for _, o := range q.Options {
			item.Options = append(item.Options, llm.QuestionChoice{ID: o.ID, Label: o.Label})
		}
		qr.Questions = append(qr.Questions, item)
	}
	ans, err := host.Conv.AskQuestion(ctx, qr)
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

func handleCreatePlan(ctx context.Context, host *llm.ACPExtHost, params json.RawMessage) any {
	var req createPlanParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	if host == nil || host.Conv == nil || host.Conv.ApplyPlan == nil {
		return outcome("cancelled")
	}
	pr := llm.PlanApplyRequest{
		ToolCallID: req.ToolCallID,
		Name:       req.Name,
		Overview:   req.Overview,
		Plan:       req.Plan,
		IsProject:  req.IsProject,
		Todos:      todosFromWire(req.Todos),
	}
	for _, ph := range req.Phases {
		pr.Phases = append(pr.Phases, llm.PlanPhase{Name: ph.Name, Todos: todosFromWire(ph.Todos)})
	}
	res, err := host.Conv.ApplyPlan(ctx, pr)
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

func handleUpdateTodos(ctx context.Context, host *llm.ACPExtHost, params json.RawMessage) any {
	var req updateTodosParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	todos := todosFromWire(req.Todos)
	if host == nil || host.Conv == nil || host.Conv.UpdateTodos == nil {
		return outcome("cancelled")
	}
	res, err := host.Conv.UpdateTodos(ctx, llm.TodoUpdateRequest{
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

func handleTask(host *llm.ACPExtHost, params json.RawMessage) any {
	var req taskParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	if host != nil && host.Emit != nil {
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
		call := llm.AgentToolCall{
			ID: id, Title: title, ToolName: "cursor_task", Kind: "other",
			Status: "completed", Input: string(input),
		}
		host.Emit(llm.StreamChunk{AgentTool: &call})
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

func handleGenerateImage(host *llm.ACPExtHost, params json.RawMessage) any {
	var req generateImageParams
	if err := json.Unmarshal(params, &req); err != nil {
		return outcome("cancelled")
	}
	path := strings.TrimSpace(req.FilePath)
	if host != nil && host.Emit != nil {
		if img, ok := loadGeneratedImage(req.ToolCallID, path, req.ImageData); ok {
			host.Emit(llm.StreamChunk{GeneratedImage: &img})
		} else {
			title := strings.TrimSpace(req.Description)
			if title == "" {
				title = "Generated image"
			}
			input, _ := json.Marshal(map[string]any{
				"description":         req.Description,
				"filePath":            path,
				"referenceImagePaths": req.ReferenceImagePaths,
			})
			id := strings.TrimSpace(req.ToolCallID)
			if id == "" {
				id = "cursor_generate_image"
			}
			call := llm.AgentToolCall{
				ID: id, Title: title, ToolName: "cursor_generate_image", Kind: "other",
				Status: "completed", Input: string(input), Output: path,
			}
			host.Emit(llm.StreamChunk{AgentTool: &call})
		}
	}
	out := map[string]any{"outcome": "generated", "filePath": path}
	if d := strings.TrimSpace(req.ImageData); d != "" {
		out["imageData"] = d
	}
	return map[string]any{"outcome": out}
}

func loadGeneratedImage(id, path, imageData string) (llm.GeneratedImage, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "cursor_image"
	}
	if data := strings.TrimSpace(imageData); data != "" {
		img, err := llm.GeneratedImageFromBase64(id, data)
		if err == nil {
			return img, true
		}
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return llm.GeneratedImage{}, false
	}
	raw, ok := readImageFile(path)
	if !ok {
		return llm.GeneratedImage{}, false
	}
	img, err := llm.GeneratedImageFromBase64(id, base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		return llm.GeneratedImage{}, false
	}
	return img, true
}

// readImageFile reads the file the agent names as its generated image: a
// regular file no larger than an image may be. The path is the agent's word,
// so a directory, a device or a pipe (a read that never ends) and a file
// past the limit are not read at all.
func readImageFile(path string) ([]byte, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > llm.MaxGeneratedImageBytes {
		return nil, false
	}
	f, err := os.Open(path) //nolint:gosec // path comes from the local Cursor agent
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	// The file may grow between the stat and the read: the limit holds anyway.
	raw, err := io.ReadAll(io.LimitReader(f, llm.MaxGeneratedImageBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > llm.MaxGeneratedImageBytes {
		return nil, false
	}
	return raw, true
}

func todosFromWire(in []todoWire) []llm.AgentTodo {
	out := make([]llm.AgentTodo, 0, len(in))
	for _, t := range in {
		out = append(out, llm.AgentTodo{ID: t.ID, Content: t.Content, Status: todoStatus(t.Status)})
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
