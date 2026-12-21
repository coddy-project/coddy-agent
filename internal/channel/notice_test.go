package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/cucumber/godog"
)

func noticeRunner(t *testing.T, p *fakePlatform) *Runner {
	t.Helper()
	r := runnerForTest(t, p, ConversationFunc(func(context.Context, Delivery) (Answer, error) {
		t.Fatal("notice started a turn")
		return Answer{}, nil
	}), nil)
	r.entry.API = 4
	r.sender.features.Notice = true
	return r
}

func TestNoticeReportRepublication(t *testing.T) {
	p := &fakePlatform{}
	r := noticeRunner(t, p)
	home := t.TempDir()
	enableFiles(r, home)
	path := filepath.Join(home, "report.txt")
	if err := os.WriteFile(path, []byte("body"), 0600); err != nil {
		t.Fatal(err)
	}
	n := Notice{Kind: "scheduler.report", Title: "Daily", Key: "run1", Text: "result", Attachments: []Attachment{{Name: "report.txt", Path: path, Kind: "document"}}}
	peer := Peer{UserID: "one"}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := r.PublishNotice(t.Context(), peer, n); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	restarted := noticeRunner(t, p)
	restarted.outbox = r.outbox
	if _, err := restarted.PublishNotice(t.Context(), peer, n); err != nil {
		t.Fatal(err)
	}
	if p.count(OpNotice) != 1 || p.count(OpFile) != 1 || p.count(OpSend) != 0 {
		t.Fatal(p.calls)
	}
	first := p.calls[0].Request
	if first.Kind != n.Kind || first.Title != n.Title || first.IdempotencyKey != first.Key || first.Attachments[0].Key != p.calls[1].File.Key {
		t.Fatal(first)
	}
	if _, err := r.PublishNotice(t.Context(), Peer{UserID: "other"}, n); err != nil || p.count(OpNotice) != 2 {
		t.Fatal(err)
	}
}

func TestNoticeSplitKeys(t *testing.T) {
	p := &fakePlatform{}
	r := noticeRunner(t, p)
	r.sender.limits.TextUnits = 5
	result, err := r.PublishNotice(t.Context(), Peer{UserID: "one"}, Notice{
		Kind: "scheduler.report", Key: "run", Title: "Build", Text: "first next",
	})
	if err != nil || p.count(OpNotice) != 2 {
		t.Fatal(err, p.calls)
	}
	first, last := p.calls[0].Request, p.calls[1].Request
	if first.IdempotencyKey != result.TurnID || last.IdempotencyKey != result.TurnID ||
		first.Key != result.TurnID || last.Key != result.TurnID+":2" ||
		!first.First || first.Last || last.First || !last.Last || first.Text != "first" || last.Text != "next" {
		t.Fatal(first, last)
	}
}

func TestNoticeRevokedBeforeRetry(t *testing.T) {
	p := &fakePlatform{answer: func(fakeCall) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":false,"error":{"code":"busy","transient":true}}`), nil
	}}
	r := noticeRunner(t, p)
	r.sender.retry.TextMS = nil
	peer := Peer{UserID: "one"}
	result, err := r.PublishNotice(t.Context(), peer, Notice{Kind: "scheduler.report", Key: "run", Title: "Build", Text: "result"})
	if err != nil || !result.Queued {
		t.Fatal(err, result)
	}
	r.allowNotice = func(Peer, NoticeScope) bool { return false }
	r.flush(t.Context())
	if r.outbox.Len() != 0 || p.count(OpNotice) != 1 {
		t.Fatal(p.calls)
	}
}

func TestNoticeOutboxRestart(t *testing.T) {
	p := &fakePlatform{answer: func(fakeCall) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":false,"error":{"code":"busy","transient":true}}`), nil
	}}
	r := noticeRunner(t, p)
	r.sender.retry.TextMS = []int{2}
	peer := Peer{UserID: "one"}
	n := Notice{Kind: "background.completed", Title: "Build", Text: "ok", Key: "task"}
	result, err := r.PublishNotice(t.Context(), peer, n)
	if err != nil || !result.Queued || p.count(OpNotice) != 2 {
		t.Fatal(result, err, p.calls)
	}
	restored := noticeRunner(t, p)
	restored.outbox, err = OpenOutbox(r.outbox.path)
	if err != nil {
		t.Fatal(err)
	}
	p.answer = nil
	if _, err = restored.PublishNotice(t.Context(), peer, n); err != nil || p.count(OpNotice) != 2 {
		t.Fatal(err)
	}
	restored.flush(t.Context())
	if restored.outbox.Len() != 0 || p.count(OpNotice) != 3 || p.calls[2].Request.Kind != n.Kind || p.calls[2].Request.Key != result.TurnID {
		t.Fatal(p.calls)
	}
}

func TestNoticeDistinctTargets(t *testing.T) {
	suite := godog.TestSuite{Name: "extension-notices", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/extension_notices.feature"}, TestingT: t, Strict: true}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		p := &fakePlatform{}
		r := noticeRunner(t, p)
		home := t.TempDir()
		targets := []string{"alpha", "beta"}
		sc.Step(`^a messenger with two targets and a five-unit message limit$`, func() {
			r.sender.limits.TextUnits = 5
			enableFiles(r, home)
		})
		sc.Step(`^the scheduler publishes the same report with a file twice to both targets$`, func() error {
			path := filepath.Join(home, "report.txt")
			if err := os.WriteFile(path, []byte("body"), 0600); err != nil {
				return err
			}
			n := Notice{Kind: "scheduler.report", Key: "run", Title: "Build", Text: "first next", Attachments: []Attachment{{Name: "report.txt", Path: path, Kind: "document"}}}
			for range 2 {
				for _, target := range targets {
					if _, err := r.PublishNotice(t.Context(), Peer{UserID: "one", TargetID: target}, n); err != nil {
						return err
					}
				}
			}
			return nil
		})
		sc.Step(`^each target receives two text pieces and one file with its own keys$`, func() error {
			if len(p.calls) != 6 || p.calls[0].Request.Key == p.calls[3].Request.Key {
				return fmt.Errorf("unexpected deliveries: %v", p.calls)
			}
			for i, target := range targets {
				first, next, file := p.calls[i*3].Request, p.calls[i*3+1].Request, p.calls[i*3+2].File
				if first.Peer.TargetID != target || next.Peer.TargetID != target || file.Peer.TargetID != target {
					return fmt.Errorf("message or file sent to the wrong target: %s", target)
				}
				if next.Key != first.Key+":2" || len(first.Attachments) != 1 || first.Attachments[0].Key != first.Key+":file:1" || file.Key != first.Attachments[0].Key {
					return fmt.Errorf("wrong delivery for %s: %v", target, p.calls)
				}
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("messenger notice scenario failed")
	}
}

func TestNoticeReceiptWriteRetry(t *testing.T) {
	p := &fakePlatform{}
	r := noticeRunner(t, p)
	n := Notice{Kind: "report", Key: "run", Title: "Build", Text: "result"}
	peer := Peer{UserID: "one"}
	tmp := r.outbox.path + ".notices.tmp"
	if err := os.MkdirAll(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PublishNotice(t.Context(), peer, n); err == nil {
		t.Fatal("expected write error")
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PublishNotice(t.Context(), peer, n); err != nil {
		t.Fatal(err)
	}
	restarted := noticeRunner(t, p)
	restarted.outbox = r.outbox
	if _, err := restarted.PublishNotice(t.Context(), peer, n); err != nil {
		t.Fatal(err)
	}
	if p.count(OpNotice) != 1 {
		t.Fatalf("notice calls = %d", p.count(OpNotice))
	}
}

func TestNoticePendingAfterReceiptEviction(t *testing.T) {
	p := &fakePlatform{}
	r := noticeRunner(t, p)
	peer := Peer{UserID: "one"}
	n := Notice{Kind: "report", Key: "run", Title: "Build", Text: "result"}
	id := turnID(r.name, peer.Conversation(), "notice:"+n.Kind+"\x00"+n.Key)
	entry := OutboxEntry{Conversation: peer.Conversation(), Peer: &peer, Key: id + ":2", Notice: &NoticeHeader{IdempotencyKey: id}}
	if err := r.outbox.Park(entry); err != nil {
		t.Fatal(err)
	}
	restarted := noticeRunner(t, p)
	var err error
	restarted.outbox, err = OpenOutbox(r.outbox.path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := restarted.PublishNotice(t.Context(), peer, n)
	if err != nil || !result.Queued || p.count(OpNotice) != 0 {
		t.Fatalf("result=%+v err=%v calls=%d", result, err, p.count(OpNotice))
	}
}

func TestNoticeLegacyKeyAndPendingAttachment(t *testing.T) {
	p := &fakePlatform{}
	r := noticeRunner(t, p)
	peer := Peer{UserID: "one"}
	n := Notice{Kind: "report", Key: "run", Title: "Build", Text: "result"}
	id := turnID(r.name, peer.Conversation(), "notice:"+n.Kind+"\x00"+n.Key)
	entry := OutboxEntry{Conversation: peer.Conversation(), Peer: &peer, Key: id + ":file:1", NoticeScope: &NoticeScope{}}
	if err := r.outbox.Park(entry); err != nil {
		t.Fatal(err)
	}
	result, err := r.PublishNotice(t.Context(), peer, n)
	if err != nil || result.TurnID != id || !result.Queued || p.count(OpNotice) != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
