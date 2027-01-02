package session_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func TestPromptWakeRestoresDispatchDepthWithoutLeaking(t *testing.T) {
	var got []int
	runner := func(ctx context.Context, _ *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		got = append(got, swarm.DispatchDepth(ctx))
		return string(acp.StopReasonEndTurn), nil
	}
	dir := t.TempDir()
	m := session.NewManager(testConfig(), noopSender{}, runner, slog.Default(), dir, nil)
	created, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	prompt := acp.SessionPromptParams{SessionID: created.SessionID, Prompt: []acp.ContentBlock{{Type: "text", Text: "x"}}}
	for _, opts := range []*session.PromptRunOpts{{BackgroundWake: &llm.BackgroundWake{}, WakeDispatchDepth: 2}, nil} {
		if _, err := m.HandleSessionPromptWithSender(context.Background(), prompt, noopSender{}, opts); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got[0] != 2 || got[1] != 0 {
		t.Fatalf("depths = %v, want [2 0]", got)
	}
}
