package channel

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func stepDelivery() Delivery {
	return Delivery{Channel: "max/prod", Peer: Peer{UserID: "19527334"}, TurnID: "turn_test"}
}

func TestRunnerStepIsIdempotentAndNeverRegresses(t *testing.T) {
	platform := &fakePlatform{answer: func(call fakeCall) (json.RawMessage, error) {
		key := call.Step.MessageKey
		if key == "" {
			key = "mid-1"
		}
		return json.Marshal(map[string]any{"ok": true, "message_key": key})
	}}
	store, err := OpenStepStore(filepath.Join(t.TempDir(), "steps.json"))
	if err != nil {
		t.Fatal(err)
	}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.sender.features.Steps = true
	runner.steps = store
	for index, step := range []Step{
		{ToolCallID: "call-1", Title: "run_command", Status: "pending", Seq: 1},
		{ToolCallID: "call-1", Title: "df -h", Status: "in_progress", Seq: 2},
		{ToolCallID: "call-1", Title: "df -h", Status: "in_progress", Seq: 2},
		{ToolCallID: "call-1", Title: "df -h", Status: "completed", Text: "ok", Seq: 3},
		{ToolCallID: "call-1", Title: "df -h", Status: "in_progress", Seq: 4},
	} {
		response, err := runner.Step(context.Background(), stepDelivery(), step)
		if err != nil || !response.OK || response.MessageKey != "mid-1" {
			t.Fatalf("step %d: response %+v, err %v", index, response, err)
		}
	}
	if got := platform.count(OpStep); got != 3 {
		t.Fatalf("%d backend calls, want 3", got)
	}
	reopened, err := OpenStepStore(store.path)
	if err != nil {
		t.Fatal(err)
	}
	state, ok := reopened.Get("turn_test:call-1")
	if !ok || state.Status != "completed" || state.Seq != 3 || state.MessageKey != "mid-1" {
		t.Fatalf("stored state %+v, found %v", state, ok)
	}
}

func TestRunnerStepOutboxKeepsOnlyTheNewestState(t *testing.T) {
	platform := &fakePlatform{answer: refuse(true, 0)}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.sender.features.Steps = true
	runner.sender.retry.TextMS = nil
	for _, step := range []Step{
		{ToolCallID: "call-1", Title: "df -h", Status: "in_progress", Seq: 1},
		{ToolCallID: "call-1", Title: "df -h", Status: "completed", Text: "ok", Seq: 2},
	} {
		response, err := runner.Step(context.Background(), stepDelivery(), step)
		if err != nil || !response.Queued {
			t.Fatalf("response %+v, err %v", response, err)
		}
	}
	pending := runner.outbox.PendingAll()
	if len(pending) != 1 || pending[0].StepRequest == nil || pending[0].StepRequest.Step.Status != "completed" {
		t.Fatalf("pending %+v", pending)
	}
	platform.answer = nil
	runner.flush(context.Background())
	if runner.outbox.Len() != 0 {
		t.Fatalf("outbox still holds %d entries", runner.outbox.Len())
	}
	calls := platform.count(OpStep)
	if calls != 2 {
		t.Fatalf("%d calls, want one refused state and the newest queued state", calls)
	}
	last := platform.calls[len(platform.calls)-1]
	if last.Step.Step.Status != "completed" {
		t.Fatalf("replayed status %q", last.Step.Step.Status)
	}
}

func TestRunnerStepNeedsFeatureAndValidStatus(t *testing.T) {
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	if _, err := runner.Step(context.Background(), stepDelivery(), Step{ToolCallID: "call-1", Status: "completed", Seq: 1}); err == nil {
		t.Fatal("step without features.steps was accepted")
	}
	runner.sender.features.Steps = true
	if _, err := runner.Step(context.Background(), stepDelivery(), Step{ToolCallID: "call-1", Status: "later", Seq: 1}); err == nil {
		t.Fatal("unknown status was accepted")
	}
	if _, err := runner.Step(context.Background(), stepDelivery(), Step{ToolCallID: "call-1", Status: "completed", Seq: 0}); err == nil {
		t.Fatal("zero sequence was accepted")
	}
}

func TestStepStoreEvictsTheOldestState(t *testing.T) {
	store, err := OpenStepStore("")
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < maxStepStates+1; index++ {
		key := string(rune(index + 1))
		if err := store.Put(key, stepState{Seq: 1, Status: "completed"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := store.Get(string(rune(1))); ok {
		t.Fatal("the oldest state was retained")
	}
	if got := len(store.order); got != maxStepStates {
		t.Fatalf("%d states, want %d", got, maxStepStates)
	}
}

func TestStepTimestampsSurviveTheWire(t *testing.T) {
	at := time.Date(2026, 12, 13, 9, 31, 2, 0, time.UTC)
	raw, err := json.Marshal(Step{StartedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	var step Step
	if err := json.Unmarshal(raw, &step); err != nil || !step.StartedAt.Equal(at) {
		t.Fatalf("step %+v, err %v", step, err)
	}
}

func TestCancelledAnswerIsNotParked(t *testing.T) {
	platform := &fakePlatform{answer: refuse(true, 0)}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := runner.sendAnswer(ctx, stepDelivery(), Answer{Text: "late"})
	if err == nil || result.Queued || runner.outbox.Len() != 0 {
		t.Fatalf("result %+v, err %v, queue %d", result, err, runner.outbox.Len())
	}
}

func TestRunnerFailedStepReplayStaysQueued(t *testing.T) {
	platform := &fakePlatform{answer: refuse(true, 0)}
	runner := runnerForTest(t, platform, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.sender.features.Steps = true
	runner.sender.retry.TextMS = nil
	response, err := runner.Step(context.Background(), stepDelivery(), Step{ToolCallID: "call-1", Title: "work", Status: "in_progress", Seq: 1})
	if err != nil || !response.Queued {
		t.Fatalf("step %+v, %v", response, err)
	}
	runner.flush(context.Background())
	if runner.outbox.Len() != 1 {
		t.Fatal("failed replay was acknowledged")
	}
	platform.answer = nil
	runner.flush(context.Background())
	if runner.outbox.Len() != 0 {
		t.Fatal("successful replay remained queued")
	}
	state, ok := runner.steps.Get("turn_test:call-1")
	if !ok || state.Seq != 1 || state.Status != "in_progress" {
		t.Fatalf("stored step %+v, %v", state, ok)
	}
}
