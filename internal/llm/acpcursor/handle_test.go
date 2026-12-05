package acpcursor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestGenerateImageDoesNotReadAgentPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.png")
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, png, 0600); err != nil {
		t.Fatal(err)
	}
	params, _ := json.Marshal(map[string]any{"filePath": path})
	var chunks []llm.StreamChunk
	host := &llm.ACPExtHost{Emit: func(c llm.StreamChunk) { chunks = append(chunks, c) }}
	_, err = New().Handle(context.Background(), "cursor/generate_image", params, host)
	if err != nil || len(chunks) != 1 || chunks[0].GeneratedImage != nil || chunks[0].AgentTool == nil {
		t.Fatalf("chunks = %+v, err = %v", chunks, err)
	}
}

func TestGenerateImageUsesInlineData(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	params, _ := json.Marshal(map[string]any{"imageData": png})
	var chunks []llm.StreamChunk
	host := &llm.ACPExtHost{Emit: func(c llm.StreamChunk) { chunks = append(chunks, c) }}
	_, err := New().Handle(context.Background(), "cursor/generate_image", params, host)
	if err != nil || len(chunks) != 1 || chunks[0].GeneratedImage == nil {
		t.Fatalf("chunks = %+v, err = %v", chunks, err)
	}
}

func TestGenerateImageShowsARowForAFileItDoesNotRead(t *testing.T) {
	dir := t.TempDir()
	params, _ := json.Marshal(map[string]any{"toolCallId": "img_1", "description": "A cat", "filePath": dir})
	var chunks []llm.StreamChunk
	host := &llm.ACPExtHost{Conv: &llm.Conversation{}, Emit: func(c llm.StreamChunk) { chunks = append(chunks, c) }}
	raw, err := New().Handle(context.Background(), "cursor/generate_image", params, host)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(raw)
	if !strings.Contains(string(body), `"generated"`) {
		t.Fatalf("body=%s", body)
	}
	if len(chunks) != 1 || chunks[0].GeneratedImage != nil || chunks[0].AgentTool == nil {
		t.Fatalf("chunks = %+v", chunks)
	}
	if row := chunks[0].AgentTool; row.ID != "img_1" || row.Title != "A cat" || row.Output != dir {
		t.Fatalf("row = %+v", row)
	}
}

func TestHandleAskQuestion(t *testing.T) {
	ext := New()
	params, _ := json.Marshal(map[string]any{
		"toolCallId": "ask_1",
		"title":      "Need input",
		"questions": []map[string]any{{
			"id": "q1", "prompt": "Which?",
			"options": []map[string]string{{"id": "a", "label": "A"}, {"id": "b", "label": "B"}},
		}},
	})
	asked := 0
	host := &llm.ACPExtHost{Conv: &llm.Conversation{
		AskQuestion: func(_ context.Context, req llm.QuestionRequest) (llm.QuestionAnswer, error) {
			asked++
			if req.ToolCallID != "ask_1" || len(req.Questions) != 1 {
				t.Fatalf("req = %+v", req)
			}
			return llm.QuestionAnswer{
				Outcome: "answered",
				Answers: []llm.QuestionAnswerItem{{QuestionID: "q1", SelectedOptionIDs: []string{"b"}}},
			}, nil
		},
	}}
	raw, err := ext.Handle(context.Background(), "cursor/ask_question", params, host)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(raw)
	if asked != 1 || !strings.Contains(string(body), `"answered"`) || !strings.Contains(string(body), `"b"`) {
		t.Fatalf("asked=%d body=%s", asked, body)
	}
}

func TestHandleNilHostCancels(t *testing.T) {
	ext := New()
	raw, err := ext.Handle(context.Background(), "cursor/ask_question", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(raw)
	if !strings.Contains(string(body), `"cancelled"`) {
		t.Fatalf("body=%s", body)
	}
}

func TestHandleCreatePlan(t *testing.T) {
	ext := New()
	params, _ := json.Marshal(map[string]any{
		"name": "Ship", "plan": "Do it",
		"todos": []map[string]string{{"id": "1", "content": "One", "status": "pending"}},
	})
	host := &llm.ACPExtHost{Conv: &llm.Conversation{
		ApplyPlan: func(_ context.Context, req llm.PlanApplyRequest) (llm.PlanApplyResult, error) {
			if req.Name != "Ship" || len(req.Todos) != 1 {
				t.Fatalf("req = %+v", req)
			}
			return llm.PlanApplyResult{Outcome: "accepted", PlanURI: "file:///p.plan.md"}, nil
		},
	}}
	raw, err := ext.Handle(context.Background(), "cursor/create_plan", params, host)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(raw)
	if !strings.Contains(string(body), `"accepted"`) || !strings.Contains(string(body), `file:///p.plan.md`) {
		t.Fatalf("body=%s", body)
	}
}
