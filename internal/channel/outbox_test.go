package channel

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func parked(conversation, key string) OutboxEntry {
	return OutboxEntry{Conversation: conversation, Key: key, Text: "the answer of " + key, Format: "markdown"}
}

func TestOutboxKeepsWhatWasNotSentAcrossARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "extension-data", "max", "channel-prod-outbox.json")
	box, err := OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := box.Park(parked("user:1", "turn_1")); err != nil {
		t.Fatal(err)
	}
	if err := box.Park(parked("user:2", "turn_2")); err != nil {
		t.Fatal(err)
	}
	// The console, serve and the scheduler are separate processes: what one
	// parked the next one still holds.
	reopened, err := OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	pending := reopened.Pending("user:1")
	if len(pending) != 1 || pending[0].Key != "turn_1" || pending[0].Text != "the answer of turn_1" || pending[0].CreatedAt.IsZero() {
		t.Fatalf("pending %v", pending)
	}
	if len(reopened.Pending("user:3")) != 0 || reopened.Len() != 2 {
		t.Fatalf("a conversation with nothing parked holds %v, all hold %d", reopened.Pending("user:3"), reopened.Len())
	}
	if err := reopened.Sent(pending[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("one answer is still parked, and the file is gone: %v", err)
	}
	if err := reopened.Sent(OutboxEntry{Conversation: "user:2", Key: "turn_2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("nothing is parked, and the file is still there: %v", err)
	}
}

func TestOutboxHoldsAtMostFiftyAndDropsTheOldest(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= DefaultOutboxMax+1; index++ {
		if err := box.Park(parked("user:1", keyOf(index))); err != nil {
			t.Fatal(err)
		}
	}
	pending := box.Pending("user:1")
	if len(pending) != DefaultOutboxMax || pending[0].Key != keyOf(2) {
		t.Fatalf("%d parked, the oldest now %s", len(pending), pending[0].Key)
	}
}

func keyOf(index int) string { return fmt.Sprintf("turn_%05d", index) }

func TestOutboxLetsGoOfWhatOutlivedADay(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_700_000_000, 0)
	box.now = func() time.Time { return at }
	if err := box.Park(parked("user:1", "turn_1")); err != nil {
		t.Fatal(err)
	}
	at = at.Add(DefaultOutboxTTL - time.Minute)
	if err := box.Park(parked("user:1", "turn_2")); err != nil {
		t.Fatal(err)
	}
	at = at.Add(2 * time.Minute)
	// The first is a day and a minute old, the second two minutes.
	if pending := box.Pending("user:1"); len(pending) != 1 || pending[0].Key != "turn_2" {
		t.Fatalf("pending %v", pending)
	}
}

func TestOutboxTriesAParkedAnswerFiveTimes(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	entry := parked("user:1", "turn_1")
	if err := box.Park(entry); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt < maxOutboxAttempts; attempt++ {
		dropped, err := box.Failed(entry)
		if err != nil || dropped {
			t.Fatalf("attempt %d: dropped %v, %v", attempt, dropped, err)
		}
		if pending := box.Pending("user:1"); len(pending) != 1 || pending[0].Attempts != attempt {
			t.Fatalf("after attempt %d: %v", attempt, pending)
		}
	}
	// A platform that keeps refusing one answer must not keep the ones
	// after it.
	if dropped, err := box.Failed(entry); err != nil || !dropped || box.Len() != 0 {
		t.Fatalf("the last attempt: dropped %v, %v, %d left", dropped, err, box.Len())
	}
}

func TestOutboxReplacesAParkedAnswerOfTheSameKey(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	entry := parked("user:1", "turn_1")
	if err := box.Park(entry); err != nil {
		t.Fatal(err)
	}
	entry.Attempts = 3
	if err := box.Park(entry); err != nil {
		t.Fatal(err)
	}
	// Parking again is a new answer under the same key, not a reason to
	// send the old one twice.
	if pending := box.Pending("user:1"); len(pending) != 1 || pending[0].Attempts != 0 {
		t.Fatalf("pending %v", pending)
	}
}

func TestOutboxSetsADamagedFileAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	if err := os.WriteFile(path, []byte(`[{"conversation":"user:1","key":`), 0o600); err != nil {
		t.Fatal(err)
	}
	box, err := OpenOutbox(path)
	if err != nil || box.Len() != 0 {
		t.Fatalf("a damaged outbox: %v, %d entries", err, box.Len())
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatalf("the damaged file was not kept for a person to look at: %v", err)
	}
	if err := box.Park(parked("user:1", "turn_1")); err != nil {
		t.Fatal(err)
	}
	// A damaged file a second time replaces the one set aside before.
	if err := os.WriteFile(path, []byte(`not even JSON`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenOutbox(path); err != nil {
		t.Fatal(err)
	}
}

func TestOutboxResplitPreservesAttemptsAndPieceKeys(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	entry := OutboxEntry{Conversation: "user:1", Key: "turn", Text: "a b", NeedsSplit: true, Attempts: 2}
	if err := box.Park(entry); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := box.Failed(entry); err != nil {
			t.Fatal(err)
		}
	}
	entry = box.PendingAll()[0]
	if err := box.Resplit(entry, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	pending := box.PendingAll()
	if len(pending) != 2 || pending[0].Key != "turn" || pending[1].Key != "turn:2" || pending[0].NeedsSplit || pending[1].NeedsSplit {
		t.Fatalf("pending %+v", pending)
	}
	if pending[0].Attempts != 2 || pending[1].Attempts != 2 {
		t.Fatalf("attempts = %d, %d", pending[0].Attempts, pending[1].Attempts)
	}
}

func TestOutboxResplitOverflowKeepsFullAnswerAcrossRestart(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	box.max = 1
	entry := OutboxEntry{Conversation: "user:1", Key: "turn", Text: "a b", NeedsSplit: true}
	if err := box.Park(entry); err != nil {
		t.Fatal(err)
	}
	if err := box.Resplit(entry, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenOutbox(box.path)
	if err != nil {
		t.Fatal(err)
	}
	pending := reopened.PendingAll()
	if reopened.Len() != 1 || len(pending) != 2 || pending[0].Key != "turn" || pending[0].Text != "a" {
		t.Fatalf("pending %+v", pending)
	}
	runner := runnerForTest(t, &fakePlatform{}, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		return Answer{}, nil
	}), func(extensions.Host) LongService { return nil })
	runner.outbox = reopened
	runner.flush(context.Background())
	sent := sentRequests(runner.platform.(*fakePlatform))
	if len(sent) != 2 || sent[0].Key != "turn" || sent[0].Text != "a" || !sent[0].First || sent[0].Last ||
		sent[1].Key != "turn:2" || sent[1].Text != "b" || sent[1].First || !sent[1].Last || reopened.Len() != 0 {
		t.Fatalf("sent %+v, %d still pending", sent, reopened.Len())
	}
}

func TestOutboxEvictsWholeResplitAnswer(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	box.max = 2
	entry := OutboxEntry{Conversation: "user:1", Key: "turn", Text: "a b", NeedsSplit: true}
	for _, queued := range []OutboxEntry{entry, parked("user:1", "keep")} {
		if err := box.Park(queued); err != nil {
			t.Fatal(err)
		}
	}
	if err := box.Resplit(entry, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if pending := box.PendingAll(); len(pending) != 3 || pending[0].Key != "turn" || pending[1].Key != "turn:2" || pending[2].Key != "keep" {
		t.Fatalf("resplit displaced an answer: %+v", pending)
	}
	if err := box.Park(parked("user:1", "new")); err != nil {
		t.Fatal(err)
	}
	if pending := box.PendingAll(); len(pending) != 2 || pending[0].Key != "keep" || pending[1].Key != "new" {
		t.Fatalf("eviction did not remove the whole answer: %+v", pending)
	}
}

func TestOutboxReplacementPreservesAttempts(t *testing.T) {
	box, err := OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	entry := OutboxEntry{Conversation: "user:1", Key: "turn", Text: "old"}
	if err := box.Park(entry); err != nil {
		t.Fatal(err)
	}
	if _, err := box.Failed(entry); err != nil {
		t.Fatal(err)
	}
	entry.Text = "new"
	if err := box.Park(entry); err != nil {
		t.Fatal(err)
	}
	if got := box.PendingAll()[0].Attempts; got != 1 {
		t.Fatalf("attempts = %d", got)
	}
}
