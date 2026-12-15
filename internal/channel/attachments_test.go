package channel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func enableFiles(runner *Runner, home string) {
	runner.sender.features.Files = true
	runner.blobs = extensions.BlobStoreForHome(home)
}

func TestRunnerSendsAgentFilesWithCaption(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "report.pdf")
	if err := os.WriteFile(path, []byte("report"), 0o600); err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatform{}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{Text: "The report is ready", Attachments: []Attachment{{Kind: "document", Name: "report.pdf", MIME: "application/pdf", Path: path}}}, nil
	}), func(extensions.Host) LongService { return nil })
	enableFiles(runner, home)
	result, err := runner.Deliver(context.Background(), testDelivery("mid.file"))
	if err != nil || result.Queued {
		t.Fatalf("result %+v, err %v", result, err)
	}
	if platform.count(OpFile) != 1 {
		t.Fatalf("file calls %d", platform.count(OpFile))
	}
	platform.mu.Lock()
	call := platform.calls[len(platform.calls)-1]
	platform.mu.Unlock()
	if call.File.Name != "report.pdf" || call.File.Caption != "report.pdf - The report is ready" || call.File.Size != 6 || call.File.Peer.UserID != "19527334" {
		t.Fatalf("file request %+v", call.File)
	}
}

func TestRunnerRefusesAnOversizeFileBeforeUploadAndWarns(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "large.mp4")
	if err := os.WriteFile(path, []byte("large"), 0o600); err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatform{}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{Text: "video", Attachments: []Attachment{{Kind: "video", Name: "large.mp4", MIME: "video/mp4", Path: path}}}, nil
	}), func(extensions.Host) LongService { return nil })
	enableFiles(runner, home)
	runner.sender.limits.VideoBytes = 4
	_, err := runner.Deliver(context.Background(), testDelivery("mid.large"))
	if err != nil {
		t.Fatal(err)
	}
	if platform.count(OpFile) != 0 || platform.count(OpSend) != 2 { // answer + warning
		t.Fatalf("file %d, sends %d", platform.count(OpFile), platform.count(OpSend))
	}
	platform.mu.Lock()
	warning := platform.calls[len(platform.calls)-1].Request.Text
	platform.mu.Unlock()
	if !strings.Contains(warning, "over the channel limit of 4 bytes") {
		t.Fatalf("warning %q", warning)
	}
}

func TestRunnerParksAReplayableFileAndDrainsItsSnapshot(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "report.pdf")
	if err := os.WriteFile(path, []byte("report"), 0o600); err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatform{}
	var fail atomic.Bool
	fail.Store(true)
	platform.answer = func(call fakeCall) (json.RawMessage, error) {
		if call.Operation == OpFile && fail.Load() {
			return json.Marshal(map[string]any{"ok": false, "error": map[string]any{"code": "offline", "transient": true, "replayable": true}})
		}
		return nil, nil
	}
	outboxPath := filepath.Join(home, "outbox.json")
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{Attachments: []Attachment{{Kind: "document", Name: "report.pdf", MIME: "application/pdf", Path: path}}}, nil
	}), func(extensions.Host) LongService {
		return longServiceFunc(func(context.Context) (json.RawMessage, error) { return nil, errors.New("restart") })
	})
	enableFiles(runner, home)
	runner.outbox.path = outboxPath
	result, err := runner.Deliver(context.Background(), testDelivery("mid.file"))
	if err != nil || !result.Queued {
		t.Fatalf("result %+v, err %v", result, err)
	}
	pending := runner.outbox.PendingAll()
	if len(pending) != 1 || pending[0].Attachment == nil || !strings.HasPrefix(pending[0].Attachment.Path, outboxPath+".media") {
		t.Fatalf("pending %+v", pending)
	}
	if _, err := os.Stat(pending[0].Attachment.Path); err != nil {
		t.Fatal(err)
	}
	if runner.outbox.Len() != 1 {
		t.Fatalf("queue %d before restart, want 1", runner.outbox.Len())
	}
	fail.Store(false)
	if err := runner.Run(context.Background()); err == nil || err.Error() != "restart" {
		t.Fatalf("restart returned %v", err)
	}
	if runner.outbox.Len() != 0 || platform.count(OpFile) != 5 {
		t.Fatalf("queue %d, file calls %d", runner.outbox.Len(), platform.count(OpFile))
	}
}

func TestRunnerAcknowledgesAsyncDeliveryBeforeTurn(t *testing.T) {
	platform := &fakePlatform{}
	answered := make(chan struct{})
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		close(answered)
		return Answer{Text: "done"}, nil
	}), func(extensions.Host) LongService {
		return longServiceFunc(func(ctx context.Context) (json.RawMessage, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	delivery := testDelivery("mid.async")
	delivery.Async = true
	result, err := runner.Deliver(context.Background(), delivery)
	if err != nil || !result.Accepted || result.TurnID == "" {
		t.Fatalf("result %+v, err %v", result, err)
	}
	select {
	case <-answered:
	case <-time.After(5 * time.Second):
		t.Fatal("async turn did not run")
	}
	deadline := time.Now().Add(5 * time.Second)
	for platform.count(OpSend) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	repeated, err := runner.Deliver(context.Background(), delivery)
	if err != nil || !repeated.Accepted || repeated.TurnID != result.TurnID {
		t.Fatalf("completed repeat %+v, err %v", repeated, err)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("expected cancellation")
	}
}

func TestRunnerAskAppliesOnlyTheRightPersonsAnswer(t *testing.T) {
	platform := &fakePlatform{}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) { return Answer{}, nil }), func(extensions.Host) LongService { return nil })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	type result struct {
		answer AskResult
		err    error
	}
	done := make(chan result, 1)
	go func() {
		answer, err := runner.Ask(ctx, AskRequest{
			Channel: "max/prod", Conversation: "user:19527334", UserID: "19527334", Kind: "permission", Text: "Allow?", Options: []AskOption{{ID: "allow", Label: "Allow"}},
		})
		done <- result{answer: answer, err: err}
	}()
	answer := AskAnswer{Channel: "max/prod", AskID: "", Choice: "allow", Peer: Peer{UserID: "19527334"}}
	deadline := time.Now().Add(time.Second)
	for {
		runner.askMu.Lock()
		pendingCount := len(runner.asks)
		runner.askMu.Unlock()
		if pendingCount == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("card was not registered")
		}
		time.Sleep(time.Millisecond)
	}
	runner.askMu.Lock()
	for _, pending := range runner.asks {
		answer.AskID = pending.request.AskID
	}
	runner.askMu.Unlock()
	answer.Peer.UserID = "other"
	if applied, err := runner.AnswerAsk(answer); err == nil || applied {
		t.Fatalf("another user's answer applied: %v, %v", applied, err)
	}
	answer.Peer.UserID = "19527334"
	if applied, err := runner.AnswerAsk(answer); err != nil || !applied {
		t.Fatalf("answer not applied: %v, %v", applied, err)
	}
	got := <-done
	if got.err != nil || got.answer.Choice != "allow" {
		t.Fatalf("answer %+v, err %v", got.answer, got.err)
	}
	if applied, err := runner.AnswerAsk(answer); err != nil || applied {
		t.Fatalf("late answer was applied: %v, %v", applied, err)
	}
}

func TestRunnerAskRejectsMalformedAnswerWithoutClosingCard(t *testing.T) {
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.asks = map[string]*pendingAsk{}
	tests := []struct {
		name    string
		request AskRequest
		answer  AskAnswer
	}{
		{
			name:    "custom answer was not offered",
			request: AskRequest{Kind: "question", Conversation: "user:19527334", Options: []AskOption{{ID: "a"}}},
			answer:  AskAnswer{Text: "my answer"},
		},
		{
			name:    "multiple choices were not offered",
			request: AskRequest{Kind: "question", Conversation: "user:19527334", Options: []AskOption{{ID: "a"}, {ID: "b"}}},
			answer:  AskAnswer{Choices: []string{"a", "b"}},
		},
		{
			name:    "custom text does not hide an invalid choice",
			request: AskRequest{Kind: "question", Conversation: "user:19527334", Custom: true, Options: []AskOption{{ID: "a"}}},
			answer:  AskAnswer{Text: "my answer", Choice: "unknown"},
		},
		{
			name:    "permission text is not a choice",
			request: AskRequest{Kind: "permission", Conversation: "user:19527334", Options: []AskOption{{ID: "a"}}},
			answer:  AskAnswer{Text: "my answer"},
		},
		{
			name:    "permission choices array is not a choice",
			request: AskRequest{Kind: "permission", Conversation: "user:19527334", Options: []AskOption{{ID: "a"}}},
			answer:  AskAnswer{Choices: []string{"a"}},
		},
		{
			name:    "permission choice cannot mask another answer field",
			request: AskRequest{Kind: "permission", Conversation: "user:19527334", Options: []AskOption{{ID: "a"}}},
			answer:  AskAnswer{Choice: "a", Choices: []string{"b"}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pending := &pendingAsk{request: test.request, answer: make(chan AskAnswer, 1)}
			runner.askMu.Lock()
			runner.asks["ask-1"] = pending
			runner.askMu.Unlock()
			test.answer.Channel = "max/prod"
			test.answer.AskID = "ask-1"
			test.answer.Peer = Peer{UserID: "19527334"}
			applied, err := runner.AnswerAsk(test.answer)
			if err == nil || applied {
				t.Fatalf("malformed answer applied: %v, %v", applied, err)
			}
			runner.askMu.Lock()
			kept := runner.asks["ask-1"] == pending
			runner.askMu.Unlock()
			if !kept {
				t.Fatal("a malformed answer closed the card")
			}
			applied, err = runner.AnswerAsk(AskAnswer{Channel: "max/prod", AskID: "ask-1", Peer: test.answer.Peer, Choice: "a"})
			if err != nil || !applied {
				t.Fatalf("valid follow-up not applied: %v, %v", applied, err)
			}
		})
	}
}
