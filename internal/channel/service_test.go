package channel

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type longServiceFunc func(context.Context) (json.RawMessage, error)

func (f longServiceFunc) Run(ctx context.Context) (json.RawMessage, error) { return f(ctx) }

func runnerForTest(t *testing.T, platform Platform, conversation Conversation, service func(extensions.Host) LongService) *Runner {
	t.Helper()
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewRunner(RunnerOptions{
		Entry: extensions.Entry{Manifest: extensions.Manifest{API: 3, ID: "max"}},
		Channel: extensions.ChannelManifest{
			ID: "prod", Driver: "messenger", Limits: &channelLimitsForTest,
		},
		Platform: platform, Conversation: conversation, Outbox: box,
		NewService: func(host extensions.Host) (LongService, error) { return service(host), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	// Delivery tests exercise retries and rate limits without real sleeps.
	runner.sender.clock = (&fakeClock{at: time.Unix(1_700_000_000, 0)}).clock()
	return runner
}

var channelLimitsForTest = extensions.ChannelLimits{TextUnits: 4000, WritesPerSecond: 2, RequestsPerSecond: 30}

type switchingConversation struct {
	ConversationFunc
	current string
}

func (c *switchingConversation) SessionCurrent(_ Peer, id string) bool { return id == c.current }

func TestRunnerDropsOldSessionRetriesAfterSwitch(t *testing.T) {
	c := &switchingConversation{current: "first"}
	platform := &fakePlatform{answer: refuse(true, 0)}
	r := runnerForTest(t, platform, c, func(extensions.Host) LongService { return nil })
	r.sender.retry.TextMS = nil
	r.sender.features.Steps = true
	d := stepDelivery()
	d.SessionID = c.current
	if result, err := r.Publish(t.Context(), d.Peer, Answer{SessionID: c.current, Text: "old"}); err != nil || !result.Queued {
		t.Fatalf("queued message: %+v, %v", result, err)
	}
	if result, err := r.Step(t.Context(), d, Step{ToolCallID: "one", Status: "pending", Seq: 1}); err != nil || !result.Queued {
		t.Fatalf("queued step: %+v, %v", result, err)
	}
	box, err := OpenOutbox(r.outbox.path)
	if err != nil || box.Len() != 2 {
		t.Fatalf("reopen outbox: %v, %v", box, err)
	}
	r.outbox = box
	c.current = "second"
	platform.answer = nil
	r.flush(t.Context())
	if box.Len() != 0 || platform.count(OpStep) != 1 || platform.count(OpSend) != 1 {
		t.Fatalf("stale entries retained or sent: %+v, %+v", box.PendingAll(), platform.calls)
	}
}

func TestRunnerRechecksSessionBetweenPieces(t *testing.T) {
	c := &switchingConversation{current: "first"}
	platform := &fakePlatform{answer: func(call fakeCall) (json.RawMessage, error) {
		c.current = "second"
		return json.RawMessage(`{"ok":true}`), nil
	}}
	r := runnerForTest(t, platform, c, func(extensions.Host) LongService { return nil })
	r.sender.limits.TextUnits = 5
	result, err := r.Publish(t.Context(), stepDelivery().Peer, Answer{SessionID: c.current, Text: "first second"})
	if err != nil || result.Failed || platform.count(OpSend) != 1 {
		t.Fatalf("split message after switch: %+v, %v, %+v", result, err, platform.calls)
	}
}

func sentRequests(platform *fakePlatform) []SendRequest {
	platform.mu.Lock()
	defer platform.mu.Unlock()
	var out []SendRequest
	for _, call := range platform.calls {
		if call.Operation == OpSend {
			out = append(out, call.Request)
		}
	}
	return out
}

func testDelivery(key string) Delivery {
	return Delivery{
		Channel: "max/prod", Peer: Peer{UserID: "19527334", Display: "Vladimir", IsAdmin: true},
		Message: IncomingMessage{Key: key, Text: "hello"},
	}
}

func TestMessengerServiceDeliversAturnAndAnswersItsHealth(t *testing.T) {
	platform := &fakePlatform{}
	var delivered Delivery
	runner := runnerForTest(t, platform, ConversationFunc(func(_ context.Context, delivery Delivery) (Answer, error) {
		delivered = delivery
		return Answer{SessionID: "sess_ext_test", Text: "answer"}, nil
	}), func(host extensions.Host) LongService {
		return longServiceFunc(func(ctx context.Context) (json.RawMessage, error) {
			body, _ := json.Marshal(testDelivery("mid.1"))
			response, err := host.Call(ctx, extensions.HostRequest{Operation: "channel.deliver", Data: body})
			if err != nil {
				return nil, err
			}
			var result DeliveryResult
			if err := json.Unmarshal(response, &result); err != nil || !result.OK || result.Queued || result.TurnID != delivered.TurnID {
				t.Fatalf("delivery response %s, %v; delivery %+v", response, err, delivered)
			}
			response, err = host.Call(ctx, extensions.HostRequest{Operation: "channel.health"})
			if err != nil {
				return nil, err
			}
			var health Health
			if err := json.Unmarshal(response, &health); err != nil || !health.OK || health.Queue != 0 || health.LastDeliveryAt == nil {
				t.Fatalf("health response %s, %v", response, err)
			}
			return nil, errors.New("service stopped")
		})
	})
	if err := runner.Run(context.Background()); err == nil || err.Error() != "service stopped" {
		t.Fatalf("Run returned %v", err)
	}
	if delivered.Message.Text != "hello" || delivered.TurnID == "" || len(platform.sent()) != 1 {
		t.Fatalf("delivery %+v, sent %v", delivered, platform.sent())
	}
}

func TestMessengerDeliveryDeduplicatesTheTurnAndTheAnswer(t *testing.T) {
	platform := &fakePlatform{}
	turns := 0
	runner := runnerForTest(t, platform, ConversationFunc(func(_ context.Context, delivery Delivery) (Answer, error) {
		turns++
		return Answer{SessionID: SessionID("max", "prod", delivery.Peer), Text: "answer"}, nil
	}), func(extensions.Host) LongService { return nil })
	delivery := testDelivery("mid.1")
	first, err := runner.Deliver(context.Background(), delivery)
	if err != nil {
		t.Fatal(err)
	}
	second, err := runner.Deliver(context.Background(), delivery)
	if err != nil {
		t.Fatal(err)
	}
	if first != second || turns != 1 || platform.count(OpSend) != 1 {
		t.Fatalf("first %+v, second %+v, %d turns, %d sends", first, second, turns, platform.count(OpSend))
	}
	// A group and a direct chat have different stable sessions; two people in
	// one group share the group's conversation.
	group := Peer{ChatID: "chat-1", UserID: "user-1", IsGroup: true}
	otherGroupUser := Peer{ChatID: "chat-1", UserID: "user-2", IsGroup: true}
	if SessionID("max", "prod", group) != SessionID("max", "prod", otherGroupUser) || SessionID("max", "prod", group) == SessionID("max", "prod", delivery.Peer) {
		t.Fatal("stable session identities do not match the conversation boundaries")
	}
}

func TestMessengerDeliveryParksATransientFailureAndDrainsItOnRestart(t *testing.T) {
	platform := &fakePlatform{answer: refuse(true, 0)}
	turns := 0
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		turns++
		return Answer{Text: "answer"}, nil
	}), func(extensions.Host) LongService {
		return longServiceFunc(func(context.Context) (json.RawMessage, error) { return nil, errors.New("restart") })
	})
	result, err := runner.Deliver(context.Background(), testDelivery("mid.1"))
	if err != nil || !result.Queued || runner.outbox.Len() != 1 {
		t.Fatalf("result %+v, err %v, queue %d", result, err, runner.outbox.Len())
	}
	before := platform.count(OpSend)
	repeated, err := runner.Deliver(context.Background(), testDelivery("mid.1"))
	if err != nil || repeated != result || turns != 1 || platform.count(OpSend) != before {
		t.Fatalf("a queued delivery was run again: %+v, %v, %d turns", repeated, err, turns)
	}
	platform.answer = nil
	if err := runner.Run(context.Background()); err == nil || err.Error() != "restart" {
		t.Fatalf("Run returned %v", err)
	}
	if runner.outbox.Len() != 0 || turns != 1 {
		t.Fatalf("queue %d, turns %d", runner.outbox.Len(), turns)
	}
}

func TestMessengerSupervisorRestartsWithoutOverlap(t *testing.T) {
	oldBackoff := serviceRestartBackoff
	serviceRestartBackoff = 10 * time.Millisecond
	t.Cleanup(func() { serviceRestartBackoff = oldBackoff })
	platform := &fakePlatform{}
	var runs, active, overlapped atomic.Int32
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService {
		return longServiceFunc(func(ctx context.Context) (json.RawMessage, error) {
			run := runs.Add(1)
			if active.Add(1) != 1 {
				overlapped.Add(1)
			}
			defer active.Add(-1)
			if run == 1 {
				return nil, errors.New("crashed")
			}
			<-ctx.Done()
			return nil, ctx.Err()
		})
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, []*Runner{runner}, nil) }()
	deadline := time.Now().Add(2 * time.Second)
	for runs.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("supervisor did not stop")
	}
	if runs.Load() < 2 || overlapped.Load() != 0 {
		t.Fatalf("%d runs, %d overlaps", runs.Load(), overlapped.Load())
	}
}

func TestMessengerDeliveryRefusesAnotherChannelAndAnInvalidPeer(t *testing.T) {
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	for _, delivery := range []Delivery{
		{Channel: "other/prod", Peer: Peer{UserID: "1"}, Message: IncomingMessage{Key: "1", Text: "hi"}},
		{Channel: "max/prod", Message: IncomingMessage{Key: "1", Text: "hi"}},
		{Channel: "max/prod", Peer: Peer{UserID: "1", IsGroup: true}, Message: IncomingMessage{Key: "1", Text: "hi"}},
	} {
		if _, err := runner.Deliver(context.Background(), delivery); err == nil {
			t.Fatalf("accepted invalid delivery %+v", delivery)
		}
	}
}

func TestMessengerConcurrentRepeatsShareOneTurn(t *testing.T) {
	platform := &fakePlatform{}
	var turns atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		turns.Add(1)
		close(started)
		<-release
		return Answer{Text: "answer"}, nil
	}), func(extensions.Host) LongService { return nil })
	var group sync.WaitGroup
	results := make(chan DeliveryResult, 2)
	errorsSeen := make(chan error, 2)
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			result, err := runner.Deliver(context.Background(), testDelivery("mid.1"))
			results <- result
			errorsSeen <- err
		}()
	}
	<-started
	close(release)
	group.Wait()
	close(results)
	close(errorsSeen)
	for err := range errorsSeen {
		if err != nil {
			t.Fatal(err)
		}
	}
	for result := range results {
		if !result.OK || result.TurnID == "" {
			t.Fatalf("result %+v", result)
		}
	}
	if turns.Load() != 1 || platform.count(OpSend) != 1 {
		t.Fatalf("%d turns, %d sends", turns.Load(), platform.count(OpSend))
	}
}

type stopConversation struct {
	ConversationFunc
	active bool
	calls  int
}

func (c *stopConversation) Stop(context.Context, Delivery) error {
	c.calls++
	return nil
}

func (c *stopConversation) StopWithStatus(context.Context, Delivery) (bool, error) {
	c.calls++
	return c.active, nil
}

func TestMessengerStopReportsStatusAndSendsAVisibleAcknowledgement(t *testing.T) {
	for _, active := range []bool{true, false} {
		t.Run(strconv.FormatBool(active), func(t *testing.T) {
			platform := &fakePlatform{}
			conversation := &stopConversation{active: active}
			runner := runnerForTest(t, platform, conversation, func(extensions.Host) LongService { return nil })
			raw, err := runner.ChannelHost().Call(context.Background(), extensions.HostRequest{Operation: "channel.stop", Data: json.RawMessage(`{"channel":"max/prod","peer":{"user_id":"19527334"},"message":{"key":"mid-stop"}}`)})
			if err != nil {
				t.Fatal(err)
			}
			var result StopResult
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			if !result.OK || result.Stopped != active || conversation.calls != 1 {
				t.Fatalf("result %+v, calls %d", result, conversation.calls)
			}
			sent := sentRequests(platform)
			if len(sent) != 1 {
				t.Fatalf("%d acknowledgements", len(sent))
			}
			want := "No active turn to stop."
			if active {
				want = "Turn interrupted."
			}
			if sent[0].Text != want || sent[0].Key == "" {
				t.Fatalf("acknowledgement %+v", sent[0])
			}
		})
	}
}

func TestMessengerDeliveryStripsArtifactMarkersBeforeMeasuringAndSending(t *testing.T) {
	platform := &fakePlatform{}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	if _, err := runner.sendAnswer(context.Background(), testDelivery("marked"), Answer{Text: "Report ready.\n\n<coddy_file id=\"artifact-1\"/>"}); err != nil {
		t.Fatal(err)
	}
	sent := sentRequests(platform)
	if len(sent) != 1 || sent[0].Text != "Report ready." {
		t.Fatalf("sent %+v", sent)
	}
	if _, err := runner.sendAnswer(context.Background(), testDelivery("marker-only"), Answer{Text: "<coddy_file id=\"artifact-1\"/>"}); err != nil {
		t.Fatal(err)
	}
	if got := len(platform.sent()); got != 1 {
		t.Fatalf("a marker-only answer produced %d messages", got-1)
	}
}

func TestMessengerDeliveryFailureGetsAVisibleAnswer(t *testing.T) {
	platform := &fakePlatform{}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, &extensions.HostCallError{Code: "permission_denied", Message: "this chat is not allowed"}
	}), func(extensions.Host) LongService { return nil })
	result, err := runner.Deliver(context.Background(), testDelivery("denied"))
	if err != nil || !result.OK {
		t.Fatalf("result %+v, err %v", result, err)
	}
	sent := sentRequests(platform)
	if len(sent) != 1 || sent[0].Text != "this chat is not allowed" {
		t.Fatalf("sent %+v", sent)
	}
}

func TestPlainTextHasNoPlatformFormat(t *testing.T) {
	platform := &fakePlatform{}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	if _, err := runner.sendAnswer(context.Background(), testDelivery("plain"), Answer{Text: "stopped", Format: "plain"}); err != nil {
		t.Fatal(err)
	}
	sent := sentRequests(platform)
	if len(sent) != 1 || sent[0].Format != "" {
		t.Fatalf("format = %q, want no platform format", sent[0].Format)
	}
}

func TestRunnerReturnsTheGuestFailureEnvelope(t *testing.T) {
	if got := guestFailure(json.RawMessage(`{"ok":false,"error":{"code":"proto.payload","message":"Can't deserialize body"}}`)); got != "proto.payload: Can't deserialize body" {
		t.Fatalf("direct guest failure = %q", got)
	}
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService {
		return longServiceFunc(func(context.Context) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":false,"error":{"code":"proto.payload","message":"Can't deserialize body"}}`), nil
		})
	})
	err := runner.Run(context.Background())
	if err == nil || err.Error() != "proto.payload: Can't deserialize body" {
		t.Fatalf("run error = %v", err)
	}
}

func TestPermanentDeliveryFailureWarnsWithoutRestartingTheChannel(t *testing.T) {
	platform := &fakePlatform{answer: refuse(false, 0)}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{Text: "answer"}, nil
	}), func(extensions.Host) LongService { return nil })
	result, err := runner.Deliver(context.Background(), testDelivery("mid-permanent"))
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK || !result.Failed || result.Queued {
		t.Fatalf("result %+v", result)
	}
	sent := sentRequests(platform)
	if len(sent) != 2 || sent[1].Format != "" || !strings.Contains(sent[1].Text, "was not delivered") {
		t.Fatalf("sent %+v", sent)
	}
}

func TestChannelAdminsComesFromTheLiveHostPolicy(t *testing.T) {
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.admins = func() []string { return []string{"u1", "u2"} }
	raw, err := runner.ChannelHost().Call(context.Background(), extensions.HostRequest{Operation: OpAdmins})
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Admins []string `json:"admins"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Admins) != 2 || response.Admins[0] != "u1" || response.Admins[1] != "u2" {
		t.Fatalf("admins %v", response.Admins)
	}
}

func TestMessengerCancelledDeliveryCanBeRetried(t *testing.T) {
	platform := &fakePlatform{}
	turns := 0
	runner := runnerForTest(t, platform, ConversationFunc(func(ctx context.Context, _ Delivery) (Answer, error) {
		turns++
		if turns == 1 {
			return Answer{}, ctx.Err()
		}
		return Answer{Text: "answer"}, nil
	}), func(extensions.Host) LongService { return nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runner.Deliver(ctx, testDelivery("retry-cancel")); err == nil {
		t.Fatal("cancelled delivery succeeded")
	}
	result, err := runner.Deliver(context.Background(), testDelivery("retry-cancel"))
	if err != nil || !result.OK || turns != 2 || platform.count(OpSend) != 1 {
		t.Fatalf("retry result %+v, err %v, turns %d", result, err, turns)
	}
}

func TestMessengerSynchronousRepeatOfQueuedDeliveryDoesNotStartAnotherTurn(t *testing.T) {
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{Text: "answer"}, nil
	}), func(extensions.Host) LongService { return nil })
	delivery := testDelivery("queued-repeat")
	delivery.Async = true
	accepted, err := runner.Deliver(context.Background(), delivery)
	if err != nil || !accepted.Accepted {
		t.Fatalf("enqueue %+v, %v", accepted, err)
	}
	delivery.Async = false
	repeated, err := runner.Deliver(context.Background(), delivery)
	if err != nil || repeated != accepted {
		t.Fatalf("repeat %+v != %+v, err %v", repeated, accepted, err)
	}
}

func TestMessengerInboxDoesNotBlockAnotherChat(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	sent := make(chan string, 3)
	platform := &fakePlatform{answer: func(call fakeCall) (json.RawMessage, error) {
		if call.Operation == OpSend {
			sent <- call.Request.Text
		}
		return nil, nil
	}}
	runner := runnerForTest(t, platform, ConversationFunc(func(ctx context.Context, delivery Delivery) (Answer, error) {
		if delivery.Message.Key == "first" {
			close(firstStarted)
			select {
			case <-releaseFirst:
			case <-ctx.Done():
				return Answer{}, ctx.Err()
			}
		}
		return Answer{Text: delivery.Message.Key}, nil
	}), func(extensions.Host) LongService { return nil })
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		runner.runInbox(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-workerDone
	})
	queue := func(key, user string) {
		t.Helper()
		delivery := testDelivery(key)
		delivery.Peer.UserID = user
		delivery.Async = true
		if result, err := runner.Deliver(ctx, delivery); err != nil || !result.Accepted {
			t.Fatalf("enqueue %s: %+v, %v", key, result, err)
		}
	}
	queue("first", "slow")
	select {
	case <-firstStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("first chat never started")
	}
	queue("second", "slow")
	started := time.Now()
	queue("independent", "fast")
	expectSent := func(want string) {
		t.Helper()
		select {
		case got := <-sent:
			if got != want {
				t.Fatalf("sent %q before %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("chat blocked for %v waiting for %q", time.Since(started), want)
		}
	}
	expectSent("independent")
	t.Logf("independent chat sent after %v while first chat remained blocked", time.Since(started))
	close(releaseFirst)
	expectSent("first")
	expectSent("second")
}

func TestMessengerRunWaitsForInboxWorkersOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	stopping := make(chan struct{})
	release := make(chan struct{})
	releaseWorker := sync.OnceFunc(func() { close(release) })
	defer releaseWorker()
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(ctx context.Context, _ Delivery) (Answer, error) {
		close(started)
		<-ctx.Done()
		close(stopping)
		<-release
		return Answer{}, ctx.Err()
	}), func(extensions.Host) LongService {
		return longServiceFunc(func(ctx context.Context) (json.RawMessage, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
	})
	delivery := testDelivery("cancel-async")
	delivery.Async = true
	if result, err := runner.Deliver(ctx, delivery); err != nil || !result.Accepted {
		t.Fatalf("enqueue: %+v, %v", result, err)
	}
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never started")
	}
	cancel()
	select {
	case <-stopping:
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not receive cancellation")
	}
	select {
	case err := <-done:
		t.Fatalf("Run returned %v while the worker was still stopping", err)
	case <-time.After(100 * time.Millisecond):
	}
	releaseWorker()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestMessengerInboxBoundsActiveAndWaitingChats(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, maxInboxChats+maxInbox)
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(ctx context.Context, _ Delivery) (Answer, error) {
		started <- struct{}{}
		<-ctx.Done()
		return Answer{}, ctx.Err()
	}), func(extensions.Host) LongService { return nil })
	done := make(chan struct{})
	go func() {
		defer close(done)
		runner.runInbox(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	queue := func(index int) error {
		delivery := testDelivery("message")
		delivery.Peer.UserID = strconv.Itoa(index)
		delivery.Async = true
		_, err := runner.Deliver(ctx, delivery)
		return err
	}
	for i := range maxInboxChats {
		if err := queue(i); err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d chats started", i)
		}
	}
	for i := maxInboxChats; i < maxInboxChats+maxInbox; i++ {
		if err := queue(i); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}
	var full *extensions.HostCallError
	if err := queue(maxInboxChats + maxInbox); !errors.As(err, &full) || full.Code != "queue_full" {
		t.Fatalf("overflow should be rejected: %v", err)
	}
	if inbox := runner.Health().Inbox; inbox != maxInbox {
		t.Fatalf("inbox has %d waiting, want %d", inbox, maxInbox)
	}
}

func TestMessengerConcurrentPublicationsShareOneSend(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	platform := &fakePlatform{answer: func(call fakeCall) (json.RawMessage, error) {
		if call.Operation == OpSend {
			once.Do(func() { close(started) })
			<-release
		}
		return json.RawMessage(`{"ok":true}`), nil
	}}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	answer := Answer{Text: "answer", OriginID: "same-origin"}
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := runner.Publish(context.Background(), Peer{UserID: "u1"}, answer); err != nil {
				t.Error(err)
			}
		}()
	}
	<-started
	close(release)
	group.Wait()
	if got := platform.count(OpSend); got != 1 {
		t.Fatalf("%d sends, want 1", got)
	}
}

func TestMessengerRepeatedStopIsIdempotent(t *testing.T) {
	platform := &fakePlatform{}
	conversation := &stopConversation{active: true}
	runner := runnerForTest(t, platform, conversation, func(extensions.Host) LongService { return nil })
	request := extensions.HostRequest{Operation: "channel.stop", Data: json.RawMessage(`{"channel":"max/prod","peer":{"user_id":"19527334"},"message":{"key":"mid-stop"}}`)}
	first, err := runner.ChannelHost().Call(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	conversation.active = false
	second, err := runner.ChannelHost().Call(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) || conversation.calls != 1 || platform.count(OpSend) != 1 {
		t.Fatalf("first %s second %s calls %d sends %d", first, second, conversation.calls, platform.count(OpSend))
	}
}

type measureFailurePlatform struct {
	*fakePlatform
	failed bool
}

func (p *measureFailurePlatform) Call(ctx context.Context, operation string, payload any) (json.RawMessage, error) {
	if operation == OpMeasure && !p.failed {
		p.failed = true
		return json.RawMessage(`{"ok":false,"error":{"code":"unavailable","transient":true}}`), nil
	}
	return p.fakePlatform.Call(ctx, operation, payload)
}

func TestRunnerMeasurementFailureIsSplitOnReplay(t *testing.T) {
	base := &fakePlatform{units: func(text string) int { return len(text) }}
	platform := &measureFailurePlatform{fakePlatform: base}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.sender.features.Measure = true
	runner.sender.retry.TextMS = nil
	result, err := runner.sendAnswer(context.Background(), testDelivery("measure"), Answer{Text: "answer"})
	if err != nil || !result.Queued {
		t.Fatalf("park %+v, %v", result, err)
	}
	runner.flush(context.Background())
	runner.flush(context.Background())
	if runner.outbox.Len() != 0 || base.count(OpMeasure) != 1 || base.count(OpSend) != 1 {
		t.Fatalf("queue %d measure %d send %d", runner.outbox.Len(), base.count(OpMeasure), base.count(OpSend))
	}
}

type blockingStopConversation struct {
	ConversationFunc
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *blockingStopConversation) Stop(context.Context, Delivery) error { return nil }

func TestMessengerConcurrentStopsShareOneCancellation(t *testing.T) {
	conversation := &blockingStopConversation{started: make(chan struct{}), release: make(chan struct{})}
	conversation.ConversationFunc = func(context.Context, Delivery) (Answer, error) { return Answer{}, nil }
	runner := runnerForTest(t, &fakePlatform{}, conversation, func(extensions.Host) LongService { return nil })
	request := extensions.HostRequest{Operation: "channel.stop", Data: json.RawMessage(`{"channel":"max/prod","peer":{"user_id":"19527334"},"message":{"key":"mid-stop"}}`)}
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := runner.ChannelHost().Call(context.Background(), request); err != nil {
				t.Error(err)
			}
		}()
	}
	<-conversation.started
	close(conversation.release)
	group.Wait()
	if got := conversation.calls.Load(); got != 1 {
		t.Fatalf("%d cancellations", got)
	}
}

func (c *blockingStopConversation) StopWithStatus(context.Context, Delivery) (bool, error) {
	c.calls.Add(1)
	c.once.Do(func() { close(c.started) })
	<-c.release
	return true, nil
}

type cancelAckStopConversation struct {
	ConversationFunc
	calls  atomic.Int32
	cancel context.CancelFunc
}

func (c *cancelAckStopConversation) Stop(context.Context, Delivery) error { return nil }
func (c *cancelAckStopConversation) StopWithStatus(context.Context, Delivery) (bool, error) {
	c.calls.Add(1)
	c.cancel()
	return true, nil
}

func TestMessengerStopRetriesAcknowledgementWithoutCancellingAgain(t *testing.T) {
	platform := &fakePlatform{answer: refuse(true, 0)}
	ctx, cancel := context.WithCancel(context.Background())
	conversation := &cancelAckStopConversation{cancel: cancel}
	conversation.ConversationFunc = func(context.Context, Delivery) (Answer, error) { return Answer{}, nil }
	runner := runnerForTest(t, platform, conversation, func(extensions.Host) LongService { return nil })
	runner.sender.retry.TextMS = nil
	request := extensions.HostRequest{Operation: "channel.stop", Data: json.RawMessage(`{"channel":"max/prod","peer":{"user_id":"19527334"},"message":{"key":"mid-stop"}}`)}
	if _, err := runner.ChannelHost().Call(ctx, request); err == nil {
		t.Fatal("acknowledgement unexpectedly succeeded")
	}
	_, _ = runner.ChannelHost().Call(context.Background(), request)
	if got := conversation.calls.Load(); got != 1 {
		t.Fatalf("%d cancellations, want 1", got)
	}
}

func TestRunnerStepStateFailureKeepsReplay(t *testing.T) {
	platform := &fakePlatform{}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.sender.features.Steps = true
	response, err := runner.Step(context.Background(), stepDelivery(), Step{ToolCallID: "call-1", Title: "work", Status: "in_progress", Seq: 1})
	if err != nil || !response.OK {
		t.Fatalf("step %+v, %v", response, err)
	}
	failedStep := Step{ToolCallID: "call-1", Title: "work", Status: "completed", Seq: 2}
	response, err = runner.Step(context.Background(), stepDelivery(), failedStep)
	if err != nil || !response.OK {
		t.Fatalf("second step %+v, %v", response, err)
	}
	if err := runner.outbox.Park(OutboxEntry{Conversation: "user:19527334", Key: "turn_test:call-1", StepRequest: &StepRequest{Channel: "max/prod", Conversation: "user:19527334", Peer: stepDelivery().Peer, TurnID: "turn_test", Key: "turn_test:call-1", Step: failedStep}}); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStepStore("")
	if err != nil {
		t.Fatal(err)
	}
	store.path = t.TempDir()
	runner.steps = store
	runner.flush(context.Background())
	if runner.outbox.Len() != 1 {
		t.Fatal("step replay was acknowledged despite state persistence failure")
	}
}

type typingPlatform struct {
	fakePlatform
	typingMu sync.Mutex
	events   []bool
	onTyping func(context.Context, string, bool)
}

func (p *typingPlatform) Call(ctx context.Context, op string, payload any) (json.RawMessage, error) {
	if op == OpTyping {
		request := payload.(map[string]any)
		active := request["active"].(bool)
		p.typingMu.Lock()
		p.events = append(p.events, active)
		p.typingMu.Unlock()
		if p.onTyping != nil {
			p.onTyping(ctx, request["conversation"].(string), active)
		}
	}
	return p.fakePlatform.Call(ctx, op, payload)
}

func TestTypingRefreshStopsBeforeFinalOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &typingPlatform{}
		r := runnerForTest(t, p, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
			time.Sleep(2500 * time.Millisecond)
			return Answer{Text: "done"}, nil
		}), nil)
		if r.sender.limits.TypingIntervalMS != 4000 {
			t.Fatal("wrong default interval")
		}
		r.sender.features.Typing = true
		r.sender.limits.TypingIntervalMS = 1000
		if _, err := r.Deliver(t.Context(), testDelivery("long")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		if len(p.events) != 4 || !p.events[0] || !p.events[1] || !p.events[2] || p.events[3] {
			t.Fatalf("typing events %v", p.events)
		}
	})
}

func TestTypingStaysActiveUntilLastDeliveryInChat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &typingPlatform{}
		firstStarted, secondStarted := make(chan struct{}), make(chan struct{})
		finishFirst, finishSecond := make(chan struct{}), make(chan struct{})
		releaseSecond := sync.OnceFunc(func() { close(finishSecond) })
		defer releaseSecond()
		r := runnerForTest(t, p, ConversationFunc(func(_ context.Context, d Delivery) (Answer, error) {
			if d.Message.Key == "first" {
				close(firstStarted)
				<-finishFirst
			} else {
				close(secondStarted)
				<-finishSecond
			}
			return Answer{}, nil
		}), nil)
		r.sender.features.Typing = true
		start := func(ctx context.Context, key string) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, err := r.Deliver(ctx, testDelivery(key))
				done <- err
			}()
			return done
		}
		firstCtx, cancelFirst := context.WithCancel(t.Context())
		defer cancelFirst()
		first := start(firstCtx, "first")
		<-firstStarted
		second := start(t.Context(), "second")
		<-secondStarted
		cancelFirst()
		close(finishFirst)
		if err := <-first; err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if len(p.events) != 2 || !p.events[0] || !p.events[1] {
			t.Fatalf("typing events with second delivery active = %v, want initial on and one refresh", p.events)
		}
		releaseSecond()
		if err := <-second; err != nil {
			t.Fatal(err)
		}
		if len(p.events) != 3 || p.events[2] {
			t.Fatalf("typing events after both deliveries = %v, want one final off", p.events)
		}
	})
}

func TestTypingCancelsBlockedRefreshWithoutBlockingOtherChats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := testDelivery("slow")
		fast := testDelivery("fast")
		fast.Peer.UserID = "other"
		refreshStarted := make(chan struct{})
		refreshCancelled := make(chan error, 1)
		finishSlow, unblockRefresh := make(chan struct{}), make(chan struct{})
		releaseSlow := sync.OnceFunc(func() { close(finishSlow) })
		defer releaseSlow()
		defer close(unblockRefresh)
		var slowOn int
		p := &typingPlatform{onTyping: func(ctx context.Context, chat string, active bool) {
			if chat != slow.Peer.Conversation() || !active {
				return
			}
			slowOn++
			if slowOn == 2 {
				close(refreshStarted)
				select {
				case <-ctx.Done():
					refreshCancelled <- ctx.Err()
				case <-unblockRefresh:
				}
			}
		}}
		r := runnerForTest(t, p, ConversationFunc(func(_ context.Context, d Delivery) (Answer, error) {
			if d.Message.Key == "slow" {
				<-finishSlow
			}
			return Answer{}, nil
		}), nil)
		r.sender.features.Typing = true
		start := func(d Delivery) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, err := r.Deliver(t.Context(), d)
				done <- err
			}()
			return done
		}
		slowDone := start(slow)
		<-refreshStarted
		fastDone := start(fast)
		synctest.Wait()
		select {
		case err := <-fastDone:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("another chat waited for the blocked typing refresh")
		}
		releaseSlow()
		synctest.Wait()
		select {
		case err := <-refreshCancelled:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("refresh ended with %v, want cancellation", err)
			}
		default:
			t.Fatal("blocked refresh was not cancelled when delivery finished")
		}
		select {
		case err := <-slowDone:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("delivery did not finish after cancelling the refresh")
		}
		if p.events[len(p.events)-1] {
			t.Fatalf("typing events %v, want final off", p.events)
		}
	})
}
