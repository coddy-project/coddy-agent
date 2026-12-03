package serve

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

// A permission prompt over an extension channel must never be allowed: the
// peer is anything that can reach the channel's listener, so the prompt is
// answered cancelled, the way extensionSchedulePromptSender answers it.
func TestExtensionChannelDoesNotAllowPermissionPrompts(t *testing.T) {
	sender := &extensionChannelSender{}
	result, err := sender.RequestPermission(context.Background(), acp.PermissionRequestParams{})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.Outcome != "cancelled" {
		t.Fatalf("permission result = %+v, want a cancelled outcome", result)
	}
	if result.Outcome == "allow" || result.OptionID == "allow" {
		t.Fatalf("permission prompt was allowed: %+v", result)
	}
}

// Structured questions have no answer surface over a plain-text channel, so
// the sender refuses instead of answering for whoever is on the peer side.
func TestExtensionChannelRefusesQuestions(t *testing.T) {
	sender := &extensionChannelSender{}
	result, err := sender.RequestQuestion(context.Background(), acp.QuestionRequestParams{})
	if err == nil || result != nil {
		t.Fatalf("question result = %+v, err = %v; want a refusal", result, err)
	}
}
