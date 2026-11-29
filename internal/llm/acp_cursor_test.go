package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
)

// cursorStubExtension is a minimal stand-in for the real acpcursor package.
// llm tests must not import acpcursor (import cycle); the real handlers are
// covered in internal/llm/acpcursor. This stub proves the process only loads
// extensions when the provider row opts in, and dispatches through ACPExtHost.
type cursorStubExtension struct{}

func (cursorStubExtension) Handles(method string) bool {
	return strings.HasPrefix(method, "cursor/")
}

func (cursorStubExtension) Handle(ctx context.Context, method string, params json.RawMessage, host *ACPExtHost) (any, error) {
	switch method {
	case "cursor/ask_question":
		if host == nil || host.Conv == nil || host.Conv.AskQuestion == nil {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		}
		var req struct {
			ToolCallID string `json:"toolCallId"`
			Questions  []struct {
				ID string `json:"id"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(params, &req)
		qr := QuestionRequest{ToolCallID: req.ToolCallID}
		for _, q := range req.Questions {
			qr.Questions = append(qr.Questions, QuestionItem{ID: q.ID})
		}
		ans, err := host.Conv.AskQuestion(ctx, qr)
		if err != nil {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		}
		return map[string]any{"outcome": map[string]any{"outcome": ans.Outcome}}, nil
	case "cursor/create_plan":
		if host == nil || host.Conv == nil || host.Conv.ApplyPlan == nil {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		}
		var req PlanApplyRequest
		var raw struct {
			Name  string `json:"name"`
			Todos []struct {
				ID      string `json:"id"`
				Content string `json:"content"`
			} `json:"todos"`
		}
		_ = json.Unmarshal(params, &raw)
		req.Name = raw.Name
		for _, t := range raw.Todos {
			req.Todos = append(req.Todos, AgentTodo{ID: t.ID, Content: t.Content})
		}
		res, err := host.Conv.ApplyPlan(ctx, req)
		if err != nil {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		}
		return map[string]any{"outcome": map[string]any{"outcome": res.Outcome}}, nil
	case "cursor/update_todos":
		if host == nil || host.Conv == nil || host.Conv.UpdateTodos == nil {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		}
		var raw struct {
			Merge bool `json:"merge"`
			Todos []struct {
				ID      string `json:"id"`
				Content string `json:"content"`
				Status  string `json:"status"`
			} `json:"todos"`
		}
		_ = json.Unmarshal(params, &raw)
		tr := TodoUpdateRequest{Merge: raw.Merge}
		for _, t := range raw.Todos {
			tr.Todos = append(tr.Todos, AgentTodo{ID: t.ID, Content: t.Content, Status: t.Status})
		}
		res, err := host.Conv.UpdateTodos(ctx, tr)
		if err != nil {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		}
		return map[string]any{"outcome": map[string]any{"outcome": res.Outcome}}, nil
	case "cursor/task":
		var raw struct {
			ToolCallID  string `json:"toolCallId"`
			Description string `json:"description"`
		}
		_ = json.Unmarshal(params, &raw)
		if host != nil && host.Emit != nil {
			id := raw.ToolCallID
			if id == "" {
				id = "cursor_task"
			}
			title := raw.Description
			if title == "" {
				title = "Subagent task"
			}
			call := AgentToolCall{ID: id, Title: title, ToolName: "cursor_task", Kind: "other", Status: "completed"}
			host.Emit(StreamChunk{AgentTool: &call})
		}
		return map[string]any{"outcome": map[string]any{"outcome": "completed"}}, nil
	case "cursor/generate_image":
		var raw struct {
			ToolCallID string `json:"toolCallId"`
			FilePath   string `json:"filePath"`
		}
		_ = json.Unmarshal(params, &raw)
		if host != nil && host.Emit != nil && raw.FilePath != "" {
			if b, err := os.ReadFile(raw.FilePath); err == nil {
				if img, err := GeneratedImageFromBase64(raw.ToolCallID, base64.StdEncoding.EncodeToString(b)); err == nil {
					host.Emit(StreamChunk{GeneratedImage: &img})
				}
			}
		}
		return map[string]any{"outcome": map[string]any{"outcome": "generated", "filePath": raw.FilePath}}, nil
	default:
		return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
	}
}

func init() {
	RegisterACPClientExtension("cursor", func() ACPClientExtension { return cursorStubExtension{} })
}

func TestACPExtensionNames(t *testing.T) {
	if got := acpExtensionNames(nil); len(got) != 0 {
		t.Fatalf("empty = %v", got)
	}
	if got := acpExtensionNames([]string{"", "Cursor", "cursor", " other "}); len(got) != 2 || got[0] != "cursor" || got[1] != "other" {
		t.Fatalf("normalize/dedupe = %v", got)
	}
}

func TestACPProviderWithoutCursorExtensionIgnoresCursorMethods(t *testing.T) {
	params, _ := json.Marshal(map[string]any{
		"toolCallId": "ask_1",
		"questions": []map[string]any{{
			"id": "q1", "prompt": "?", "options": []map[string]string{{"id": "a", "label": "A"}},
		}},
	})
	in, _ := acpRow(t, acptest.Script{Turns: []acptest.Turn{{
		ClientRequest:       "cursor/ask_question",
		ClientRequestParams: params,
		Text:                []string{"done"},
	}}})
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1"), sys(u("ask")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Content, "client: Method not found") {
		t.Fatalf("without cursor extension want method-not-found, got %q", resp.Content)
	}
}

func cursorACPRow(t *testing.T, script acptest.Script) (ProviderInput, string) {
	t.Helper()
	in, log := acpRow(t, script)
	in.ACP.Extensions = []string{"cursor"}
	return in, log
}

func TestACPProviderCursorAskQuestion(t *testing.T) {
	params, _ := json.Marshal(map[string]any{
		"toolCallId": "ask_1",
		"questions":  []map[string]any{{"id": "q1"}},
	})
	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{{
		ClientRequest:       "cursor/ask_question",
		ClientRequestParams: params,
		Text:                []string{"done"},
	}}})
	asked := 0
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1", func(c *Conversation) {
		c.AskQuestion = func(_ context.Context, req QuestionRequest) (QuestionAnswer, error) {
			asked++
			if req.ToolCallID != "ask_1" || len(req.Questions) != 1 || req.Questions[0].ID != "q1" {
				t.Fatalf("req = %+v", req)
			}
			return QuestionAnswer{Outcome: "answered"}, nil
		}
	}), sys(u("ask")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("asked = %d", asked)
	}
	if !strings.Contains(resp.Content, "client: answered") {
		t.Fatalf("answer = %q", resp.Content)
	}
}

func TestACPProviderCursorAskQuestionNilCallbackCancels(t *testing.T) {
	params, _ := json.Marshal(map[string]any{"toolCallId": "ask_1", "questions": []map[string]any{{"id": "q1"}}})
	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{{
		ClientRequest: "cursor/ask_question", ClientRequestParams: params, Text: []string{"done"},
	}}})
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1"), sys(u("ask")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Content, "client: cancelled") {
		t.Fatalf("answer = %q", resp.Content)
	}
}

func TestACPProviderCursorCreatePlan(t *testing.T) {
	params, _ := json.Marshal(map[string]any{
		"name": "Refactor",
		"todos": []map[string]string{
			{"id": "t1", "content": "Inspect"},
			{"id": "t2", "content": "Fix"},
		},
	})
	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{{
		ClientRequest: "cursor/create_plan", ClientRequestParams: params, Text: []string{"planned"},
	}}})
	applied := 0
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1", func(c *Conversation) {
		c.ApplyPlan = func(_ context.Context, req PlanApplyRequest) (PlanApplyResult, error) {
			applied++
			if req.Name != "Refactor" || len(req.Todos) != 2 {
				t.Fatalf("req = %+v", req)
			}
			return PlanApplyResult{Outcome: "accepted"}, nil
		}
	}), sys(u("plan")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if applied != 1 || !strings.Contains(resp.Content, "client: accepted") {
		t.Fatalf("applied=%d content=%q", applied, resp.Content)
	}
}

func TestACPProviderCursorUpdateTodosAndTaskAndImage(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "icon.png")
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, png, 0o600); err != nil {
		t.Fatal(err)
	}

	todoParams, _ := json.Marshal(map[string]any{
		"merge": false,
		"todos": []map[string]string{
			{"id": "1", "content": "Setup", "status": "completed"},
			{"id": "2", "content": "Auth", "status": "in_progress"},
		},
	})
	taskParams, _ := json.Marshal(map[string]any{
		"toolCallId": "task_1", "description": "Explore codebase",
	})
	imgParams, _ := json.Marshal(map[string]any{
		"toolCallId": "img_1", "filePath": imgPath,
	})

	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{
		{ClientRequest: "cursor/update_todos", ClientRequestParams: todoParams, Text: []string{"todos"}},
		{ClientRequest: "cursor/task", ClientRequestParams: taskParams, Text: []string{"task"}},
		{ClientRequest: "cursor/generate_image", ClientRequestParams: imgParams, Text: []string{"image"}},
	}})
	p := newACPTestProvider(t, in)

	updated := 0
	resp, err := p.Stream(conversation(t, "s-todos", func(c *Conversation) {
		c.UpdateTodos = func(_ context.Context, req TodoUpdateRequest) (TodoUpdateResult, error) {
			updated++
			if req.Merge || len(req.Todos) != 2 {
				t.Fatalf("req = %+v", req)
			}
			return TodoUpdateResult{Outcome: "accepted", Todos: req.Todos}, nil
		}
	}), sys(u("todos")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 || !strings.Contains(resp.Content, "client: accepted") {
		t.Fatalf("todos: updated=%d content=%q", updated, resp.Content)
	}

	var tools []AgentToolCall
	resp, err = p.Stream(conversation(t, "s-task"), sys(u("task")), nil, func(c StreamChunk) {
		if c.AgentTool != nil {
			tools = append(tools, *c.AgentTool)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Content, "client: completed") {
		t.Fatalf("task answer = %q", resp.Content)
	}
	if len(tools) == 0 || tools[0].ToolName != "cursor_task" {
		t.Fatalf("tools = %+v", tools)
	}

	var images []GeneratedImage
	resp, err = p.Stream(conversation(t, "s-img"), sys(u("image")), nil, func(c StreamChunk) {
		if c.GeneratedImage != nil {
			images = append(images, *c.GeneratedImage)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Content, "client: generated") || len(images) != 1 {
		t.Fatalf("image answer=%q images=%d", resp.Content, len(images))
	}
}

func TestACPProviderCursorUnknownMethodCancels(t *testing.T) {
	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{{
		ClientRequest: "cursor/list_available_models", ClientRequestParams: json.RawMessage(`{}`), Text: []string{"ok"},
	}}})
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1"), sys(u("hi")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Content, "client: cancelled") {
		t.Fatalf("answer = %q", resp.Content)
	}
}

func TestACPProviderNonCursorClientMethodStillNotFound(t *testing.T) {
	in, _ := acpRow(t, acptest.Script{Turns: []acptest.Turn{{ClientRequest: "fs/read_text_file"}}})
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1"), sys(u("read")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Content, "client: Method not found") {
		t.Fatalf("answer = %q", resp.Content)
	}
}
