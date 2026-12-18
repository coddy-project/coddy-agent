package session_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestCancelWithoutAnActiveTurnDoesNotMarkTheNextOne(t *testing.T) {
	mgr := session.NewManager(testConfig(), noopSender{}, func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}, slog.Default(), "/tmp", nil)
	created, err := mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: created.SessionID})
	if _, err := mgr.HandleSessionPrompt(context.Background(), acp.SessionPromptParams{
		SessionID: created.SessionID,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "hello"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, message := range mgr.SessionByID(created.SessionID).GetMessages() {
		if message.InterruptedTurn {
			t.Fatalf("an idle cancel wrote an interruption: %+v", message)
		}
	}
}
