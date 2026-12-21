package serve

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type messengerTestCall struct {
	operation string
	payload   any
}

type messengerTestPlatform struct {
	mu     sync.Mutex
	calls  []messengerTestCall
	answer func(messengerTestCall) (json.RawMessage, error)
}

func (p *messengerTestPlatform) Call(_ context.Context, operation string, payload any) (json.RawMessage, error) {
	p.mu.Lock()
	call := messengerTestCall{operation: operation, payload: payload}
	p.calls = append(p.calls, call)
	answer := p.answer
	p.mu.Unlock()
	if answer != nil {
		return answer(call)
	}
	return json.Marshal(map[string]any{"ok": true, "message_key": "mid-1"})
}

func (p *messengerTestPlatform) count(operation string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for _, call := range p.calls {
		if call.operation == operation {
			count++
		}
	}
	return count
}

func messengerSenderForTest(t *testing.T, features extensions.ChannelFeatures) (*extensionMessengerSender, *messengerTestPlatform, *channel.Runner, *channel.StepStore) {
	t.Helper()
	platform := &messengerTestPlatform{}
	outbox, err := channel.OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	steps, err := channel.OpenStepStore("")
	if err != nil {
		t.Fatal(err)
	}
	conversation := &extensionMessengerConversation{
		runtime: &Runtime{Log: slog.Default()},
		channel: extensions.ChannelManifest{ID: "prod", Driver: "messenger", Features: features},
	}
	runner, err := channel.NewRunner(channel.RunnerOptions{
		Entry:   extensions.Entry{Manifest: extensions.Manifest{API: 3, ID: "max"}},
		Channel: conversation.channel, Platform: platform, Outbox: outbox, StepStore: steps,
		Conversation: channel.ConversationFunc(func(context.Context, channel.Delivery) (channel.Answer, error) {
			return channel.Answer{}, nil
		}),
		NewService: func(extensions.Host) (channel.LongService, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	conversation.runner = runner
	sender := &extensionMessengerSender{
		conversation: conversation,
		delivery:     channel.Delivery{Channel: "max/prod", Peer: channel.Peer{UserID: "u1"}, TurnID: "turn-1"},
	}
	return sender, platform, runner, steps
}

func TestMessengerToolCallUpdatesBecomeOneStepLifecycle(t *testing.T) {
	sender, platform, _, steps := messengerSenderForTest(t, extensions.ChannelFeatures{Steps: true})
	sender.recordSessionUpdate(acp.ToolCallUpdate{ToolCallID: "call-1", Name: "run_command", Kind: "execute", Title: "run_command", Status: "pending"})
	sender.recordSessionUpdate(acp.ToolCallStatusUpdate{ToolCallID: "call-1", Status: "in_progress", Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "df -h"}}}})
	sender.recordSessionUpdate(acp.ToolCallStatusUpdate{ToolCallID: "call-1", Status: "completed", Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "ok"}}}})
	sender.recordSessionUpdate(acp.ToolCallStatusUpdate{ToolCallID: "call-1", Status: "completed", Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "ok"}}}})
	if got := platform.count(channel.OpStep); got != 3 {
		t.Fatalf("%d step calls, want 3", got)
	}
	state, ok := steps.Get("turn-1:call-1")
	if !ok || state.Status != "completed" || state.Seq != 3 || state.MessageKey != "mid-1" {
		t.Fatalf("state %+v, found %v", state, ok)
	}
}

func TestMessengerStreamDeliversTextOnceAndReasoningExplicitly(t *testing.T) {
	sender, platform, _, _ := messengerSenderForTest(t, extensions.ChannelFeatures{Stream: true, Reasoning: true})
	for _, update := range []acp.MessageChunkUpdate{
		{SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "msg-1", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "hel"}},
		{SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "msg-1", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "lo"}},
		{SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "msg-2", Content: acp.ContentBlock{Type: acp.ContentTypeReasoning, Text: "think"}},
	} {
		if err := sender.SendSessionUpdate("sess", update); err != nil {
			t.Fatal(err)
		}
	}
	sender.finish(context.Background(), false)
	if got := platform.count(channel.OpSend); got != 2 {
		t.Fatalf("%d sends, want text and reasoning", got)
	}
	if got := sender.remaining(); got != "" {
		t.Fatalf("remaining text %q duplicates the stream", got)
	}
	if got := sender.streams["msg-2|reasoning"].sent.String(); got != "think" {
		t.Fatalf("reasoning stream %q", got)
	}
}

func TestMessengerStreamRequiresReasoningOptIn(t *testing.T) {
	sender, platform, _, _ := messengerSenderForTest(t, extensions.ChannelFeatures{Stream: true})
	sender.recordMessageChunk(acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "msg-1", Content: acp.ContentBlock{Type: acp.ContentTypeReasoning, Text: "think"}})
	sender.finish(context.Background(), false)
	if got := platform.count(channel.OpSend); got != 0 {
		t.Fatalf("%d sends without reasoning opt-in", got)
	}
}

func TestMessengerCancellationSuppressesPendingTextAndClosesSteps(t *testing.T) {
	sender, platform, _, steps := messengerSenderForTest(t, extensions.ChannelFeatures{Steps: true, Stream: true})
	sender.recordSessionUpdate(acp.ToolCallUpdate{ToolCallID: "call-1", Title: "run_command", Status: "pending"})
	sender.recordMessageChunk(acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "msg-1", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "draft"}})
	before := platform.count(channel.OpSend)
	sender.finish(context.Background(), true)
	if got := platform.count(channel.OpSend); got != before {
		t.Fatal("pending text was sent after cancellation")
	}
	state, ok := steps.Get("turn-1:call-1")
	if !ok || state.Status != "cancelled" {
		t.Fatalf("state %+v, found %v", state, ok)
	}
}

func TestMessengerMirrorAssignsTurnIDToSteps(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	conversation.channel.Driver = "messenger"
	conversation.channel.Features.Steps = true
	conversation.channel.Features.Stream = true
	platform := &messengerTestPlatform{}
	outbox, err := channel.OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	steps, err := channel.OpenStepStore("")
	if err != nil {
		t.Fatal(err)
	}
	runner, err := channel.NewRunner(channel.RunnerOptions{
		Entry: extensions.Entry{Manifest: extensions.Manifest{API: 3, ID: "max"}}, Channel: conversation.channel,
		Platform: platform, Conversation: conversation, Outbox: outbox, StepStore: steps,
		NewService: func(extensions.Host) (channel.LongService, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	conversation.runner = runner
	peer := channel.Peer{UserID: "u1"}
	sessionID, err := conversation.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	state, err := conversation.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	conversation.bindings = map[string]messengerBinding{sessionID: {peer: peer, state: state}}
	ctx, cancel := context.WithCancel(context.Background())
	mirror := &extensionMessengerMirror{ctx: ctx, conversation: conversation, runner: runner}
	mirrored, release := mirror.MirrorTurn(sessionID, commandNoopSender{})
	defer func() {
		cancel()
		release()
	}()
	sender := mirrored.(*extensionMessengerMirrorSender)
	sender.recordToolCall("call-mirror", "run_command", "execute", "run_command", "in_progress", nil)
	if got := platform.count(channel.OpStep); got != 1 {
		t.Fatalf("%d mirror steps, want 1", got)
	}
	if sender.delivery.TurnID == "" || platform.calls[0].payload.(channel.StepRequest).TurnID == "" {
		t.Fatalf("mirror delivery %+v, step %+v", sender.delivery, platform.calls[0].payload)
	}
	sender.recordMessageChunk(acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk, Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "buffered"}})
	if _, err := conversation.clearSession(peer); err != nil {
		t.Fatal(err)
	}
	sender.recordToolCall("late", "read", "read", "read", "pending", nil)
	sender.publishNotice(t.Context(), "late", "old notice")
	if err := sender.flushStream(t.Context(), "", "markdown"); err != nil {
		t.Fatal(err)
	}
	sender.finish(t.Context(), true)
	if platform.count(channel.OpStep) != 1 || platform.count(channel.OpSend) != 0 {
		t.Fatalf("old turn posted after clear: %+v", platform.calls)
	}
	conversation.mirrorClosed.Store(true)
	_, closedRelease := mirror.MirrorTurn(sessionID, commandNoopSender{})
	closedRelease()
}

func TestMessengerStreamUsesStableIDWhenMessageIDEmpty(t *testing.T) {
	sender, platform, _, _ := messengerSenderForTest(t, extensions.ChannelFeatures{Stream: true})
	update := acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk, Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "local answer"}}
	if err := sender.SendSessionUpdate("sess", update); err != nil {
		t.Fatal(err)
	}
	sender.finish(context.Background(), false)
	if got := platform.count(channel.OpSend); got != 1 {
		t.Fatalf("%d sends, want 1", got)
	}
	if sender.streams[""] != nil || sender.streams["turn|markdown"] == nil {
		t.Fatalf("stream states %+v", sender.streams)
	}
	if got := sender.remaining(); got != "" {
		t.Fatalf("remaining text %q duplicates the stream", got)
	}
}

func TestMessengerStreamFailedDeliveryRemainsPending(t *testing.T) {
	sender, platform, _, _ := messengerSenderForTest(t, extensions.ChannelFeatures{Stream: true})
	platform.answer = func(messengerTestCall) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":false,"error":{"code":"refused","message":"permanent","transient":false}}`), nil
	}
	update := acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk, Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "do not lose me"}}
	if err := sender.SendSessionUpdate("sess", update); err != nil {
		t.Fatal(err)
	}
	if err := sender.flushStream(context.Background(), "", "markdown"); err == nil {
		t.Fatal("failed publication was reported as sent")
	}
	if got := sender.remaining(); got != "do not lose me" {
		t.Fatalf("remaining text %q, want the unpublished answer", got)
	}
	firstKey := platform.calls[0].payload.(channel.SendRequest).Key
	platform.answer = nil
	if err := sender.flushStream(context.Background(), "", "markdown"); err != nil {
		t.Fatal(err)
	}
	lastKey := platform.calls[len(platform.calls)-1].payload.(channel.SendRequest).Key
	if firstKey != lastKey {
		t.Fatalf("retry key %q != original %q", lastKey, firstKey)
	}
}

func TestLegacyChannelSenderKeepsReasoningOutOfAnswer(t *testing.T) {
	sender := &extensionChannelSender{}
	_ = sender.SendSessionUpdate("sess", acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "reason", Content: acp.ContentBlock{Type: acp.ContentTypeReasoning, Text: "think"}})
	_ = sender.SendSessionUpdate("sess", acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "answer", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "answer"}})
	if got := sender.String(); got != "answer" {
		t.Fatalf("legacy answer %q", got)
	}
}

func TestMessengerHiddenStepsWarnOncePerTurn(t *testing.T) {
	sender, platform, _, _ := messengerSenderForTest(t, extensions.ChannelFeatures{Steps: true, Cards: true})
	sender.delivery.Peer = channel.Peer{UserID: "u1", ChatID: "g1", IsGroup: true}
	c, _, _ := commandConversationForTest(t)
	off := false
	c.runtime.Mgr.Cfg().Extensions.Channels["max/prod"].Chats["g1"] = config.ExtensionChannelChatPolicy{
		Access: "allow", Presentation: &config.ExtensionChannelPresentation{Steps: &off, Cards: &off},
	}
	c.channel.Features = sender.conversation.channel.Features
	features := c.presentationFor(sender.delivery.Peer)
	sender.features = &features
	sender.conversation.channel.Settings = map[string]string{"tool_failure_text": "Не удалось выполнить действие."}
	sender.recordSessionUpdate(acp.ToolCallUpdate{ToolCallID: "read-1", Name: "read", Title: "read /private/file", Status: "pending"})
	for _, status := range []string{"in_progress", "completed", "cancelled"} {
		sender.recordSessionUpdate(acp.ToolCallStatusUpdate{ToolCallID: status, Status: status})
	}
	if len(platform.calls) != 0 {
		t.Fatalf("unexpected messages before failure: %+v", platform.calls)
	}
	failure := &acp.ToolCallStatusUpdate{ToolCallID: "read-1", Status: "failed", Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "no such file /private/file"}}}}
	sender.recordSessionUpdate(failure)
	sender.recordSessionUpdate(*failure)
	sender.recordSessionUpdate(acp.ToolCallUpdate{ToolCallID: "read-2", Name: "read", Status: "failed"})
	sender.finish(t.Context(), false)
	if len(platform.calls) != 1 || platform.calls[0].operation != channel.OpSend {
		t.Fatalf("want one send and no steps: %+v", platform.calls)
	}
	got := platform.calls[0].payload.(channel.SendRequest)
	if got.Conversation != "chat:g1" || got.Format != "" || got.Text != "Не удалось выполнить действие." || len(sender.steps) != 0 || sender.remaining() != "" {
		t.Fatalf("unexpected notice or hidden step data: %+v", got)
	}
	next := &extensionMessengerSender{conversation: sender.conversation, delivery: sender.delivery, features: sender.features}
	next.delivery.TurnID = "turn-2"
	next.conversation.channel.Settings = nil
	next.recordSessionUpdate(failure)
	if platform.count(channel.OpSend) != 2 || platform.calls[1].payload.(channel.SendRequest).Text != "⚠️ A tool failed. The answer may be incomplete." {
		t.Fatalf("missing default notice on next turn: %+v", platform.calls)
	}
}

func TestMessengerVisibleAndCancelledStepsDoNotWarn(t *testing.T) {
	sender, platform, _, _ := messengerSenderForTest(t, extensions.ChannelFeatures{Steps: true})
	sender.delivery.Peer = channel.Peer{UserID: "u1", ChatID: "g1", IsGroup: true}
	sender.recordToolCall("call", "read", "read", "read", "failed", nil)
	if platform.count(channel.OpStep) != 1 || platform.count(channel.OpSend) != 0 {
		t.Fatalf("visible failure: %+v", platform.calls)
	}
	sender.features = &extensions.ChannelFeatures{}
	sender.delivery.Peer = channel.Peer{UserID: "u1"}
	sender.recordToolCall("direct", "read", "read", "read", "failed", nil)
	if platform.count(channel.OpSend) != 0 {
		t.Fatal("group notice sent in a direct message")
	}
	sender.delivery.Peer = channel.Peer{UserID: "u1", ChatID: "g1", IsGroup: true}
	sender.finish(t.Context(), true)
	sender.recordToolCall("late", "read", "read", "read", "failed", nil)
	if platform.count(channel.OpSend) != 0 {
		t.Fatal("late failure after stop")
	}
}
