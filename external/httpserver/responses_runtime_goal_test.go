//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheResponsesRuntimeGoalContinuation(t *testing.T) {
	const (
		objective = "Write and verify the marker."
		remaining = "Verify the marker without rewriting it."
		oldTodo   = "Write fixture marker"
		newTodo   = "Inspect fixture marker"
	)
	s := newResponsesReplayStand(t, false, false)
	st, err := s.mgr.EnsureHTTPSession(t.Context(), session.NewSessionID(), s.cfg.Paths.CWD)
	if err != nil {
		t.Fatal(err)
	}
	s.sid = st.GetID()
	st.SetPlan([]acp.PlanEntry{{Content: oldTodo, Status: "pending"}})
	_, initialRevision := st.RuntimePlanSnapshot()

	var checks int
	var latestRevision string
	s.mgr.SetGoalJudge(func(_ context.Context, _ *config.Config, checked *session.State, req session.GoalCheckRequest) (session.GoalCheckResult, error) {
		if checked != st || req.Implicit || req.Objective != objective {
			return session.GoalCheckResult{}, fmt.Errorf("unexpected goal judge request: %+v", req)
		}
		checks++
		switch checks {
		case 1:
			// The kickoff's tool must have run before the automatic continuation.
			if err := s.checkMarker(replayMarker); err != nil {
				return session.GoalCheckResult{}, err
			}
			// Re-executing the cached write would overwrite this edit.
			if err := os.WriteFile(s.markerPath(), []byte(replayReplacement), 0o600); err != nil {
				return session.GoalCheckResult{}, err
			}
			// Change the todo revision without changing its pending count.
			checked.SetPlan([]acp.PlanEntry{{Content: newTodo, Status: "pending"}})
			_, latestRevision = checked.RuntimePlanSnapshot()
			return session.GoalCheckResult{Verdict: session.GoalVerdictNotMet, Remaining: []string{remaining}}, nil
		case 2:
			return session.GoalCheckResult{Verdict: session.GoalVerdictMet}, nil
		default:
			return session.GoalCheckResult{}, fmt.Errorf("unexpected goal judge call %d", checks)
		}
	})

	if err := s.prompt(t.Context(), "/goal "+objective, "The background task finished."); err != nil {
		t.Fatal(err)
	}
	goal := st.GetGoal()
	if checks != 2 || goal.Status != session.GoalComplete || goal.Continuations != 1 {
		t.Fatalf("goal did not complete after one automatic continuation: checks=%d goal=%+v", checks, goal)
	}
	if err := s.checkMarker(replayReplacement); err != nil {
		t.Fatalf("marker changed during replay: %v", err)
	}
	requests, err := s.captured(3)
	if err != nil {
		t.Fatal(err)
	}
	first, toolStep, continued := requests[0], requests[1], requests[2]
	for i, next := range requests[1:] {
		prev := requests[i]
		if prev.Instructions != next.Instructions || !bytes.Equal(prev.Tools, next.Tools) {
			t.Fatalf("request %d changed the standing instructions or tool definitions", i+2)
		}
		if err := checkReplayInputPrefix(prev.Input, next.Input); err != nil {
			t.Fatalf("request %d did not preserve the exact Responses prefix: %v", i+2, err)
		}
	}

	original := []json.RawMessage{json.RawMessage(replayCommentary), json.RawMessage(replayReasoning1), json.RawMessage(replayReasoning2), json.RawMessage(replayWriteCall)}
	if len(first.Input) != 2 || !bytes.Contains(first.Input[0], []byte(objective)) {
		t.Fatalf("initial request did not send the goal kickoff before the runtime checkpoint: %s", first.Input)
	}
	exchange := toolStep.Input[len(first.Input):]
	if len(exchange) != len(original)+1 {
		t.Fatalf("expected the original provider items followed by one tool result: %s", exchange)
	}
	if err := checkReplayInputPrefix(original, exchange); err != nil {
		t.Fatalf("tool exchange changed: %v", err)
	}
	result := exchange[len(original)]
	if !bytes.Contains(result, []byte(`"type":"function_call_output"`)) ||
		!bytes.Contains(result, []byte(`"call_id":"call_marker"`)) || !bytes.Contains(result, []byte("wrote 15 bytes to ")) {
		t.Fatalf("tool exchange did not end with the actual write result: %s", result)
	}

	added := continued.Input[len(toolStep.Input):]
	const finalAnswer = `{"type":"message","id":"msg_step_2","role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":"The marker is ready.","annotations":[]}]}`
	if len(added) != 3 || !bytes.Equal(added[0], []byte(finalAnswer)) || !bytes.Contains(added[1], []byte(`"role":"user"`)) ||
		!bytes.Contains(added[1], []byte("[Goal continuation 1 of ")) || !bytes.Contains(added[1], []byte(remaining)) {
		t.Fatalf("automatic continuation must append the original final answer, the supervisor prompt and the runtime update in order: %s", added)
	}
	initial, err := readReplayRuntime(first.Input[1:])
	if err != nil {
		t.Fatal(err)
	}
	updates, err := readReplayRuntime(added[2:])
	if err != nil {
		t.Fatal(err)
	}
	if len(initial) != 1 || initial[0].Todo == nil || initial[0].Todo.Pending != 1 || initialRevision == "" || initial[0].Todo.Revision != initialRevision {
		t.Fatalf("kickoff did not send the initial todo revision %q: %s", initialRevision, first.Input[1])
	}
	if len(updates) != 1 || updates[0].Todo == nil || updates[0].Todo.Pending != 1 || latestRevision == initialRevision || updates[0].Todo.Revision != latestRevision || updates[0].Background != nil {
		t.Fatalf("continuation did not send only changed groups with the newest todo revision %q: %s", latestRevision, added[2])
	}
	if bytes.Contains(first.Input[1], []byte(oldTodo)) || bytes.Contains(added[2], []byte(newTodo)) {
		t.Fatal("runtime data should carry only compact todo state, not the checklist text")
	}
}
