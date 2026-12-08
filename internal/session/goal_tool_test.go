package session_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestGoalToolSetQueuesTheTypedCommandWithoutChangingTheGoal(t *testing.T) {
	h := newGoalHarness(t)
	h.st().OpenMessageQueue()
	defer h.st().CloseMessageQueue()
	objective := "document the --model flag"
	notice, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{
		Kind: session.GoalCommandSet, Objective: objective, Model: "p2/gpt-4o-mini",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notice, "after the current turn") {
		t.Fatalf("notice = %q", notice)
	}
	if g := h.st().GetGoal(); g.Set() {
		t.Fatalf("the queued set changed the current goal early: %+v", g)
	}
	queued := h.st().QueuedMessages()
	if len(queued) != 1 || queued[0].Mode != session.QueueModeAfterTurn || queued[0].Goal == nil {
		t.Fatalf("queue = %+v", queued)
	}
	if got := queued[0].Goal.Objective; got != objective {
		t.Fatalf("typed objective = %q, want %q", got, objective)
	}
}

func TestGoalToolValidatesBeforeQueueing(t *testing.T) {
	h := newGoalHarness(t)
	h.st().OpenMessageQueue()
	defer h.st().CloseMessageQueue()
	_, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{
		Kind: session.GoalCommandSet, Objective: "ship it", Model: "missing/model",
	})
	if err == nil || !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("error = %v", err)
	}
	if got := h.st().QueuedMessages(); len(got) != 0 {
		t.Fatalf("invalid command was queued: %+v", got)
	}
}

func TestGoalToolKeepsModeAndTurnRestrictionGates(t *testing.T) {
	h := newGoalHarness(t)
	h.st().OpenMessageQueue()
	defer h.st().CloseMessageQueue()
	h.st().SetMode("plan")
	_, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandSet, Objective: "ship it"})
	if err == nil || !strings.Contains(err.Error(), "agent mode") {
		t.Fatalf("plan mode error = %v", err)
	}
	h.st().SetMode("agent")
	h.st().SetGoal(mustGoal(t, "existing"))
	if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandResume}); err != nil {
		t.Fatal(err)
	}
	h.st().SetTurnRestriction(&session.TurnRestriction{})
	_, err = h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandPause})
	if err == nil || !strings.Contains(err.Error(), "admins") {
		t.Fatalf("restricted pause error = %v", err)
	}
	if got := h.st().QueuedMessages(); len(got) != 1 || got[0].Goal == nil || got[0].Goal.Kind != session.GoalCommandResume {
		t.Fatalf("restricted pause changed the queue: %+v", got)
	}
	_, err = h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandClear})
	if err == nil || !strings.Contains(err.Error(), "admins") {
		t.Fatalf("restricted clear error = %v", err)
	}
	if got := h.st().QueuedMessages(); len(got) != 1 || got[0].Goal == nil || got[0].Goal.Kind != session.GoalCommandResume {
		t.Fatalf("restricted clear changed the queue: %+v", got)
	}
	if got := h.st().GetGoal().Status; got != session.GoalActive {
		t.Fatalf("restricted pause changed status to %q", got)
	}
	if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandShow}); err != nil {
		t.Fatalf("restricted show: %v", err)
	}
}

func TestGoalToolSetNeedsTheRunningTurnQueue(t *testing.T) {
	h := newGoalHarness(t)
	_, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandSet, Objective: "ship it"})
	if !errors.Is(err, session.ErrNoActiveTurn) {
		t.Fatalf("error = %v, want ErrNoActiveTurn", err)
	}
}

func TestGoalToolClearCancelsPendingSet(t *testing.T) {
	h := newGoalHarness(t)
	h.st().OpenMessageQueue()
	defer h.st().CloseMessageQueue()
	if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{
		Kind: session.GoalCommandSet, Objective: "ship it",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandClear}); err != nil {
		t.Fatal(err)
	}
	if got := h.st().GetGoal(); got.Set() {
		t.Fatalf("clear left a goal behind: %+v", got)
	}
	if got := h.st().QueuedMessages(); len(got) != 0 {
		t.Fatalf("clear left queued goal mutations behind: %+v", got)
	}
}

func TestGoalToolPauseStoresPendingSetWithoutKickoff(t *testing.T) {
	h := newGoalHarness(t)
	h.st().OpenMessageQueue()
	defer h.st().CloseMessageQueue()
	if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{
		Kind: session.GoalCommandSet, Objective: "ship it",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: session.GoalCommandPause}); err != nil {
		t.Fatal(err)
	}
	goal := h.st().GetGoal()
	if !goal.Set() || goal.Status != session.GoalPaused || goal.Objective != "ship it" {
		t.Fatalf("pause did not store the pending goal as paused: %+v", goal)
	}
	if got := h.st().QueuedMessages(); len(got) != 0 {
		t.Fatalf("pause left a kickoff queued: %+v", got)
	}
}

func TestGoalToolStructuredCommandSurvivesInterruptBatch(t *testing.T) {
	for _, tc := range []struct {
		name          string
		ordinaryFirst bool
		wantKinds     []string
	}{
		{name: "goal first", wantKinds: []string{"user", acp.GoalTurnKickoff, "user"}},
		{name: "ordinary prefix", ordinaryFirst: true, wantKinds: []string{"user", "user", acp.GoalTurnKickoff, "user"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newGoalHarness(t)
			h.steps = make(map[int]goalStep, len(tc.wantKinds))
			started := make(chan struct{})
			h.steps[0] = func(ctx context.Context, _ *session.State, _ acp.UpdateSender, _ int) (string, error) {
				close(started)
				<-ctx.Done()
				return string(acp.StopReasonCancelled), ctx.Err()
			}
			for n := 1; n < len(tc.wantKinds); n++ {
				h.steps[n] = func(ctx context.Context, _ *session.State, _ acp.UpdateSender, _ int) (string, error) {
					if !session.BeginQueuedPromptRead(ctx, h.sid) {
						t.Error("queued prompt was not claimed")
					}
					return string(acp.StopReasonEndTurn), nil
				}
			}
			done := make(chan error, 1)
			go func() {
				_, err := h.mgr.HandleSessionPrompt(context.Background(), acp.SessionPromptParams{
					SessionID: h.sid,
					Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "start"}},
				})
				done <- err
			}()
			<-started
			enqueue := func(text string) {
				t.Helper()
				if _, _, err := h.mgr.EnqueueTurnMessageWithMode(h.sid, text, session.QueueModeAfterTurn, nil); err != nil {
					t.Fatal(err)
				}
			}
			if tc.ordinaryFirst {
				enqueue("before goal")
			}
			const objective = "document the --model flag and @notes.md literally"
			if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{
				Kind: session.GoalCommandSet, Objective: objective,
			}); err != nil {
				t.Fatal(err)
			}
			enqueue("after goal")
			if !h.mgr.TryInterruptQueuedTurn(h.sid) {
				t.Fatal("queued interrupt was refused")
			}
			if err := <-done; err != nil {
				t.Fatalf("prompt run: %v; prompts=%q; turns=%v", err, h.prompts, h.kinds())
			}
			goal := h.st().GetGoal()
			if !goal.Set() || goal.Objective != objective {
				t.Fatalf("goal = %+v, want literal objective %q", goal, objective)
			}
			if got := h.kinds(); !reflect.DeepEqual(got, tc.wantKinds) {
				t.Fatalf("turns = %v, want %v", got, tc.wantKinds)
			}
			for _, prompt := range h.prompts {
				if strings.Contains(prompt, "/goal document") {
					t.Fatalf("synthetic command leaked into the model prompt: %q", prompt)
				}
			}
			if got := h.prompts[len(h.prompts)-1]; got != "after goal" {
				t.Fatalf("last prompt = %q, want the queued message", got)
			}
			if tc.ordinaryFirst && h.prompts[1] != "before goal" {
				t.Fatalf("prefix prompt = %q, want the earlier queued message", h.prompts[1])
			}
		})
	}
}

func TestGoalToolImmediateActionReconcilesReservedInterruptCommand(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action session.GoalCommandKind
	}{{name: "pause", action: session.GoalCommandPause}, {name: "clear", action: session.GoalCommandClear}} {
		t.Run(tc.name, func(t *testing.T) {
			action := tc.action
			h := newGoalHarness(t)
			h.steps = make(map[int]goalStep, 2)
			started := make(chan struct{})
			release := make(chan struct{})
			h.steps[0] = func(ctx context.Context, _ *session.State, _ acp.UpdateSender, _ int) (string, error) {
				close(started)
				<-ctx.Done()
				<-release
				return string(acp.StopReasonCancelled), ctx.Err()
			}
			h.steps[1] = func(ctx context.Context, _ *session.State, _ acp.UpdateSender, _ int) (string, error) {
				if !session.BeginQueuedPromptRead(ctx, h.sid) {
					t.Error("queued prompt was not claimed")
				}
				return string(acp.StopReasonEndTurn), nil
			}
			done := make(chan error, 1)
			go func() {
				_, err := h.mgr.HandleSessionPrompt(context.Background(), acp.SessionPromptParams{
					SessionID: h.sid,
					Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "start"}},
				})
				done <- err
			}()
			<-started
			const objective = "reserved objective"
			if _, err := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{
				Kind: session.GoalCommandSet, Objective: objective,
			}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.mgr.EnqueueTurnMessageWithMode(h.sid, "after goal", session.QueueModeAfterTurn, nil); err != nil {
				t.Fatal(err)
			}
			if !h.mgr.TryInterruptQueuedTurn(h.sid) {
				t.Fatal("queued interrupt was refused")
			}
			_, actionErr := h.mgr.ControlGoal(context.Background(), h.sid, session.GoalCommand{Kind: action})
			close(release)
			if actionErr != nil {
				t.Fatal(actionErr)
			}
			if err := <-done; err != nil {
				t.Fatalf("prompt run: %v; prompts=%q; turns=%v", err, h.prompts, h.kinds())
			}
			goal := h.st().GetGoal()
			switch action {
			case session.GoalCommandPause:
				if !goal.Set() || goal.Status != session.GoalPaused || goal.Objective != objective {
					t.Fatalf("pause did not reserve the pending objective as paused: %+v", goal)
				}
			case session.GoalCommandClear:
				if goal.Set() {
					t.Fatalf("clear left a goal behind: %+v", goal)
				}
			}
			if got := h.kinds(); !reflect.DeepEqual(got, []string{"user", "user"}) {
				t.Fatalf("turns = %v, want two ordinary user turns", got)
			}
			if got := h.prompts[1]; got != "after goal" {
				t.Fatalf("last prompt = %q, want the ordinary queued message", got)
			}
		})
	}
}
