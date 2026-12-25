package session

import (
	"context"
	"errors"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func TestAttentionParallelTurns(t *testing.T) {
	var a TurnAttention
	check := func(event string, revision uint64, active bool) {
		t.Helper()
		if got := a.Snapshot(); got != (AttentionSnapshot{Event: event, Revision: revision, Active: active}) {
			t.Fatalf("want %s revision %d, got %+v", event, revision, got)
		}
	}
	check("idle", 0, false)
	a.BeginTurn()
	a.BeginTurn()
	check("running", 1, true)
	answer := a.WaitQuestion()
	allow := a.WaitPermission()
	check("permission", 3, true)
	a.EndTurn(false)
	check("permission", 3, true)
	allow()
	check("question", 4, true)
	answer()
	check("running", 5, true)
	a.EndTurn(true)
	check("error", 6, false)
}

func TestAttentionFailedTurn(t *testing.T) {
	for _, tc := range []struct {
		stop string
		err  error
	}{{"", errors.New("private detail")}, {string(acp.StopReasonCancelled), nil}} {
		m := &Manager{runner: func(context.Context, *State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
			return tc.stop, tc.err
		}}
		st := &State{ID: "failed"}
		st.SetMode("ask")
		_, err := m.runSupervisedTurn(t.Context(), st, nil, nil, nil)
		if got := m.Attention.Snapshot(); err != tc.err || got.Event != "error" || got.Active {
			t.Fatalf("snapshot %+v, error %v", got, err)
		}
	}
}

func TestAttentionOutlivingPrompt(t *testing.T) {
	var a TurnAttention
	a.BeginTurn()
	release := a.WaitPermission()
	a.EndTurn(true)
	if got := a.Snapshot(); got.Event != "permission" || !got.Active {
		t.Fatal(got)
	}
	release()
	if got := a.Snapshot(); got.Event != "error" || got.Active {
		t.Fatal(got)
	}
}

func TestAttentionDiscardedKickoff(t *testing.T) {
	m := &Manager{}
	st := &State{ID: "expired"}
	_, err := m.runSupervisedTurn(t.Context(), st, nil, nil, &PromptRunOpts{goalKickoff: &chainKickoff{goalID: "old"}})
	if got := m.Attention.Snapshot(); err != nil || got.Revision != 0 {
		t.Fatalf("discarded kickoff: %+v, %v", got, err)
	}
}

func TestAttentionDetachedPromptDoesNotReplayTerminal(t *testing.T) {
	var a TurnAttention
	a.BeginTurn()
	a.EndTurn(true)
	release := a.WaitPermission()
	release()
	if got := a.Snapshot(); got.Event != "idle" || got.Active {
		t.Fatal(got)
	}
}
