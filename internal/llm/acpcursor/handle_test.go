package acpcursor

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestHandleAskQuestion(t *testing.T) {

	params, _ := json.Marshal(map[string]any{
		"toolCallId": "ask_1",
		"title":      "Need input",
		"questions": []map[string]any{{
			"id": "q1", "prompt": "Which?",
			"options": []map[string]string{{"id": "a", "label": "A"}, {"id": "b", "label": "B"}},
		}},
	})
	asked := 0
	host := &Handler{Session: Session{
		AskQuestion: func(_ context.Context, req QuestionRequest) (QuestionAnswer, error) {
			asked++
			if req.ToolCallID != "ask_1" || len(req.Questions) != 1 {
				t.Fatalf("req = %+v", req)
			}
			return QuestionAnswer{
				Outcome: "answered",
				Answers: []QuestionAnswerItem{{QuestionID: "q1", SelectedOptionIDs: []string{"b"}}},
			}, nil
		},
	}}
	raw := host.Handle(context.Background(), "cursor/ask_question", params)
	body, _ := json.Marshal(raw)
	if asked != 1 || !strings.Contains(string(body), `"answered"`) || !strings.Contains(string(body), `"b"`) {
		t.Fatalf("asked=%d body=%s", asked, body)
	}
}

func TestHandleCreatePlan(t *testing.T) {

	params, _ := json.Marshal(map[string]any{
		"name": "Ship", "plan": "Do it",
		"todos": []map[string]string{{"id": "1", "content": "One", "status": "pending"}},
	})
	host := &Handler{Session: Session{
		ApplyPlan: func(_ context.Context, req PlanApplyRequest) (PlanApplyResult, error) {
			if req.Name != "Ship" || len(req.Todos) != 1 {
				t.Fatalf("req = %+v", req)
			}
			return PlanApplyResult{Outcome: "accepted", PlanURI: "file:///p.plan.md"}, nil
		},
	}}
	raw := host.Handle(context.Background(), "cursor/create_plan", params)
	body, _ := json.Marshal(raw)
	if !strings.Contains(string(body), `"accepted"`) || !strings.Contains(string(body), `file:///p.plan.md`) {
		t.Fatalf("body=%s", body)
	}
}
