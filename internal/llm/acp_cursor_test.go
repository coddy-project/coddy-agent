package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acpcursor"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
)

func TestACPProviderPlainACPRejectsCursorMethods(t *testing.T) {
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
		t.Fatalf("plain ACP: want method-not-found, got %q", resp.Content)
	}
}

func cursorACPRow(t *testing.T, script acptest.Script) (ProviderInput, string) {
	t.Helper()
	in, log := acpRow(t, script)
	in.Type = config.CursorProviderType
	return in, log
}

func TestACPCursorProcessKeyIsSeparateFromPlainACP(t *testing.T) {
	in, _ := cursorACPRow(t, acptest.Script{})
	in.ACP = config.CursorACPConfig(in.ACP)
	cursor, err := resolveACPSpec(in, "s1", "")
	if err != nil {
		t.Fatal(err)
	}
	in.Type = "acp"
	plain, err := resolveACPSpec(in, "s1", "")
	if err != nil {
		t.Fatal(err)
	}
	if !cursor.cursor || plain.cursor || cursor.key == plain.key {
		t.Fatalf("Cursor and ACP must not share a process: %q, %q", cursor.key, plain.key)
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

func TestACPProviderCursorUpdateTodosAndTaskAndImage(t *testing.T) {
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
		"toolCallId": "img_1", "imageData": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
	})

	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{
		{ClientRequest: "cursor/update_todos", ClientRequestParams: todoParams, Text: []string{"todos"}},
		{ClientRequest: "cursor/task", ClientRequestParams: taskParams, Text: []string{"task"}},
		{ClientRequest: "cursor/generate_image", ClientRequestParams: imgParams, Text: []string{"image"}},
	}})
	p := newACPTestProvider(t, in)

	updated := 0
	resp, err := p.Stream(conversation(t, "s-todos", func(c *Conversation) {
		c.Cursor.UpdateTodos = func(_ context.Context, req acpcursor.TodoUpdateRequest) (acpcursor.TodoUpdateResult, error) {
			updated++
			if req.Merge || len(req.Todos) != 2 {
				t.Fatalf("req = %+v", req)
			}
			return acpcursor.TodoUpdateResult{Outcome: "accepted", Todos: req.Todos}, nil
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
	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{{ClientRequest: "fs/read_text_file"}}})
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1"), sys(u("read")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Content, "client: Method not found") {
		t.Fatalf("answer = %q", resp.Content)
	}
}

func TestACPProviderCursorImageDoesNotReadAgentPath(t *testing.T) {
	const imageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	png, err := base64.StdEncoding.DecodeString(imageData)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "image.png")
	if err := os.WriteFile(path, png, 0600); err != nil {
		t.Fatal(err)
	}
	params, _ := json.Marshal(map[string]string{"filePath": path})
	in, _ := cursorACPRow(t, acptest.Script{Turns: []acptest.Turn{{ClientRequest: "cursor/generate_image", ClientRequestParams: params}}})
	var row *AgentToolCall
	resp, err := newACPTestProvider(t, in).Stream(conversation(t, "s1"), sys(u("image")), nil, func(chunk StreamChunk) {
		if chunk.GeneratedImage != nil {
			t.Error("image must not be read from agent-provided path")
		}
		if chunk.AgentTool != nil {
			row = chunk.AgentTool
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if row == nil || row.ToolName != "cursor_generate_image" || row.Output != path || !strings.Contains(resp.Content, "client: generated") {
		t.Fatalf("row = %+v, response = %q", row, resp.Content)
	}
}

func TestCursorACPDoesNotInheritAdminKeys(t *testing.T) {
	t.Setenv("WORK_CURSOR_ADMIN_API_KEY", "secret")
	t.Setenv("OTHER_CURSOR_ADMIN_API_KEY", "other-secret")
	t.Setenv("CURSOR_TEST_VISIBLE", "present")
	in, _ := cursorACPRow(t, acptest.Script{})
	in.ACP.Env = map[string]string{"THIRD_CURSOR_ADMIN_API_KEY": "override-secret"}
	spec, err := resolveACPSpec(in, "s1", "")
	if err != nil {
		t.Fatal(err)
	}
	visible := false
	for _, entry := range spec.env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasSuffix(strings.ToUpper(key), "_CURSOR_ADMIN_API_KEY") {
			t.Errorf("admin credential was inherited: %s", key)
		}
		if entry == "CURSOR_TEST_VISIBLE=present" {
			visible = true
		}
	}
	if !visible {
		t.Fatal("ordinary environment variable was removed")
	}
}
