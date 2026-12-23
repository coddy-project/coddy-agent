package serve

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestMessengerEarlyErrorsKeepSession(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	d := channel.Delivery{Peer: channel.Peer{UserID: "u1"}}
	id, err := c.sessionFor(d.Peer)
	if err != nil {
		t.Fatal(err)
	}
	d.Message.Attachments = []channel.Attachment{{Handle: "missing"}}
	for _, workspace := range []string{"", "relative"} {
		c.channel.Workspace = workspace
		answer, err := c.Deliver(t.Context(), d)
		if err == nil || answer.SessionID != id {
			t.Errorf("workspace %q: answer %+v, error %v", workspace, answer, err)
		}
	}
}

func TestMessengerOutboxRechecksWorkspace(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	state, err := c.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	platform := &messengerTestPlatform{}
	done := errors.New("stop after replay")
	c.channel.Settings = map[string]string{"session_busy_text": "Please wait"}
	box := setupDeliveryRunner(t, c, platform, done)
	runner := c.runner
	unlock, err := c.runtime.Mgr.AcquireComposerTurnLock(state.GetID(), state)
	if err != nil {
		t.Fatal(err)
	}
	_, err = runner.Deliver(t.Context(), channel.Delivery{Channel: runner.Name(), Peer: peer, Message: channel.IncomingMessage{Key: "busy", Text: "hello"}})
	unlock()
	if err != nil || len(platform.calls) != 1 || platform.calls[0].payload.(channel.SendRequest).Text != "Please wait" {
		t.Fatalf("busy reply: %+v, %v", platform.calls, err)
	}
	for i, workspace := range []string{state.GetCWD(), t.TempDir()} {
		c.channel.Workspace = workspace
		if err := box.Park(channel.OutboxEntry{Key: "retry", Peer: &peer, Conversation: peer.Conversation(), SessionID: state.GetID(), Text: "answer"}); err != nil {
			t.Fatal(err)
		}
		if err := runner.Run(t.Context()); !errors.Is(err, done) {
			t.Fatal(err)
		}
		if box.Len() != 0 || platform.count(channel.OpSend) != 2 {
			t.Fatalf("replay %d: pending %d, sends %d", i, box.Len(), platform.count(channel.OpSend))
		}
	}
}

func TestMessengerSkipsCardsAfterClear(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	id, err := c.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	c.channel.Features.Cards = true
	c.channel.PermissionsSurface = true
	c.channel.QuestionsSurface = true
	platform := &messengerTestPlatform{answer: func(messengerTestCall) (json.RawMessage, error) { return nil, errors.New("unexpected card") }}
	setupDeliveryRunner(t, c, platform, errors.New("unexpected service start"))
	sender := &extensionMessengerSender{conversation: c, delivery: channel.Delivery{Channel: c.runner.Name(), Peer: peer, SessionID: id}}
	if _, err := c.clearSession(peer); err != nil {
		t.Fatal(err)
	}
	var params acp.PermissionRequestParams
	params.ToolCall.Title = "approve?"
	params.Options = []acp.PermissionOption{{OptionID: "allow", Name: "Allow"}}
	approval, err := sender.RequestPermission(t.Context(), params)
	if err != nil || approval.Outcome != "cancelled" {
		t.Fatalf("approval %+v, %v", approval, err)
	}
	_, err = sender.RequestQuestion(t.Context(), acp.QuestionRequestParams{Questions: []acp.QuestionPrompt{{Question: "old question", Custom: true}}})
	if err != nil || platform.count(channel.OpAsk) != 0 {
		t.Fatalf("old cards: %+v, %v", platform.calls, err)
	}
}

func setupDeliveryRunner(t *testing.T, c *extensionMessengerConversation, platform *messengerTestPlatform, stop error) *channel.Outbox {
	t.Helper()
	box, err := channel.OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	c.entry.API = 3
	c.channel.Driver = "messenger"
	runner, err := channel.NewRunner(channel.RunnerOptions{
		Entry: c.entry, Channel: c.channel, Conversation: c, Platform: platform, Outbox: box,
		NewService: func(extensions.Host) (channel.LongService, error) { return nil, stop },
	})
	if err != nil {
		t.Fatal(err)
	}
	c.runner = runner
	return box
}
