//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestSubagentMessageRefusesForeignActiveChild(t *testing.T) {
	s := &subagentsHTTPState{}
	t.Cleanup(s.close)
	if err := s.startMessagingSubagent(); err != nil {
		t.Fatal(err)
	}
	cfg := s.mgr.Cfg()
	other := session.NewManager(cfg, noopSender{}, func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		t.Error("foreign manager ran a prompt")
		return "", fmt.Errorf("unexpected prompt")
	}, slog.Default(), s.root, &session.FileStore{Root: s.sessRoot})
	srv := New(cfg, other, slog.Default(), s.root)
	t.Cleanup(srv.Drain)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	status, body := httpJSON(t, ts, http.MethodPost, "/coddy/sessions/"+s.messageChild+"/subagent-message", `{"text":"do not deliver"}`, nil)
	if status != http.StatusConflict {
		t.Fatalf("got %d: %v", status, body)
	}
	if q := s.mgr.SessionByID(s.messageChild).QueuedMessages(); len(q) != 0 {
		t.Fatalf("foreign request queued %v", q)
	}
	if err := s.finishMessagingSubagent(); err != nil {
		t.Fatal(err)
	}
}

func TestSubagentMessageRefusesDefinitionReplacedByUntrustedProjectFile(t *testing.T) {
	s := &subagentsHTTPState{}
	t.Cleanup(s.close)
	if err := s.startMessagingSubagent(); err != nil {
		t.Fatal(err)
	}
	if err := s.finishMessagingSubagent(); err != nil {
		t.Fatal(err)
	}
	if err := s.workspaceDefinition("explore"); err != nil {
		t.Fatal(err)
	}
	if err := s.sendChildMessage("do not resume"); err != nil {
		t.Fatal(err)
	}
	if s.status != http.StatusConflict || !strings.Contains(fmt.Sprint(s.body), "not approved") {
		t.Fatalf("got %d: %v", s.status, s.body)
	}
	if tasks := bgtask.Default().List(s.sessionID); len(tasks) != 1 {
		t.Fatalf("refusal created a task: %v", tasks)
	}
}

func TestSubagentMessageCancelsStartupAndReleasesParent(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		name := "disconnect"
		if deadline {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			s := finishedMessagingChild(t)
			setup, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var first sync.Once
			remove := s.mgr.AddTurnObserver(func(ev session.TurnEvent) {
				if ev.SessionID == s.messageChild && ev.Phase == session.TurnPhaseStarted {
					first.Do(func() { close(setup); <-release })
				}
			})
			defer remove()
			ctx, cancel := context.WithCancel(context.Background())
			if deadline {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 500*time.Millisecond)
				defer stop()
			}
			defer cancel()
			done := postChildMessage(s, ctx, "discard this message")
			awaitSubagentTest(t, setup)
			if !deadline {
				cancel()
			}
			rec := awaitSubagentTest(t, done)
			if rec.Code != http.StatusConflict {
				t.Fatalf("got %d: %s", rec.Code, rec.Body)
			}
			if s.mgr.SessionTurnActiveInProcess(s.sessionID) {
				t.Fatal("parent still held after refusal")
			}
			parentCtx, finish, err := s.mgr.BeginSessionWork(context.Background(), s.sessionID)
			if err != nil {
				t.Fatalf("parent lock leaked: %v", err)
			}
			finish()
			if parentCtx.Err() == nil {
				t.Fatal("parent work was not released")
			}
			rows := bgtask.Default().List(s.sessionID)
			if len(rows) != 2 {
				t.Fatalf("expected one startup attempt, got %v", rows)
			}
			unblock()
			waitCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			task, err := bgtask.Default().Wait(waitCtx, s.sessionID, rows[1].ID, 0)
			if err != nil || !task.Status.Finished() || task.Status == bgtask.StatusSucceeded {
				t.Fatalf("startup settled as %v: %v", task.Status, err)
			}
			if s.mgr.SessionByID(s.messageChild) != nil || s.mgr.SessionTurnActiveInProcess(s.messageChild) {
				t.Fatal("cancelled child was not retired")
			}
			select {
			case call := <-s.messageProvider.calls:
				t.Fatalf("refusal still called the model: %q", call.text)
			default:
			}
			if err := s.getMessages(s.messageChild); err != nil {
				t.Fatal(err)
			}
			if err := s.messagesContain("initial task"); err != nil {
				t.Fatal(err)
			}
			if err := s.messagesContain("discard this message"); err == nil {
				t.Fatal("refused prompt was persisted")
			}
			if err := s.sendChildMessage("retry after cancelled startup"); err != nil {
				t.Fatal(err)
			}
			if err := s.checkChildMessage("resumed"); err != nil {
				t.Fatal(err)
			}
			s.tasks[s.messageChild] = subagentTaskRef{s.sessionID, s.body["task_id"].(string)}
			if err := s.waitForChildModel("retry after cancelled startup"); err != nil {
				t.Fatal(err)
			}
			if err := s.finishMessagingSubagent(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSubagentMessageDetachesAfterAdmission(t *testing.T) {
	s := finishedMessagingChild(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := postChildMessage(s, ctx, "continue independently")
	if err := s.waitForChildModel("continue independently"); err != nil {
		t.Fatal(err)
	}
	cancel() // Can race the HTTP response, but cannot undo the admitted prompt.
	rec := awaitSubagentTest(t, done)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	var result subagentMessageResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	s.tasks[s.messageChild] = subagentTaskRef{s.sessionID, result.TaskID}
	if err := s.finishMessagingSubagent(); err != nil {
		t.Fatal(err)
	}
	if s.mgr.SessionByID(s.messageChild) != nil || s.mgr.SessionTurnActiveInProcess(s.messageChild) {
		t.Fatal("finished child was not retired")
	}
	if err := s.getMessages(s.messageChild); err != nil {
		t.Fatal(err)
	}
	if err := s.messagesContain("continue independently"); err != nil {
		t.Fatal(err)
	}
}

func finishedMessagingChild(t *testing.T) *subagentsHTTPState {
	t.Helper()
	s := &subagentsHTTPState{}
	t.Cleanup(s.close)
	if err := s.startMessagingSubagent(); err != nil {
		t.Fatal(err)
	}
	if err := s.finishMessagingSubagent(); err != nil {
		t.Fatal(err)
	}
	return s
}

func postChildMessage(s *subagentsHTTPState, ctx context.Context, text string) <-chan *httptest.ResponseRecorder {
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		body, _ := json.Marshal(map[string]string{"text": text})
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/coddy/sessions/"+s.messageChild+"/subagent-message", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		s.srv.Handler().ServeHTTP(rec, req)
		result <- rec
	}()
	return result
}

func awaitSubagentTest[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for subagent startup or HTTP response")
		var v T
		return v
	}
}
