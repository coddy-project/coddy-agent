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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestSubagentMessageSteersNestedProviderAgent(t *testing.T) {
	for _, providerType := range []string{config.CursorProviderType, "acp"} {
		t.Run(providerType, func(t *testing.T) {
			t.Setenv(llm.ACPDepthEnv, "")
			t.Cleanup(llm.StopACPAgents)
			s := &subagentsHTTPState{}
			t.Cleanup(s.close)
			log := filepath.Join(t.TempDir(), "acp.log")
			permission := &acptest.Permission{Title: "Write review file", Kind: "edit", Options: []acptest.Option{
				{ID: "allow", Name: "Allow", Kind: "allow_once"}, {ID: "reject", Name: "Reject", Kind: "reject_once"},
			}}
			cmd, args := acptest.Command(t, acptest.Script{Log: log, Turns: []acptest.Turn{
				{Text: []string{"first reply"}, DelayMS: 1500, Permission: permission},
				{Echo: true, Permission: permission},
			}})
			if err := s.startMessagingSubagentNamed("crossreview", func(cfg *config.Config) {
				cfg.Providers = append(cfg.Providers, config.ProviderConfig{Name: "reviewer", Type: providerType,
					ACP: &config.ACPProviderConfig{Command: cmd, Args: args, Permissions: "deny"}})
				cfg.Models = append(cfg.Models, config.ModelEntry{Model: "reviewer/default", MaxContextTokens: 32768})
			}); err != nil {
				t.Fatal(err)
			}
			parentID := s.messageChild
			s.messageChild = session.NewSessionID()
			if err := s.liveMessagingChild(parentID, s.messageChild, "explore", "reviewer/default"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			for len(acptest.Methods(acptest.ReadLog(t, log), "session/prompt")) == 0 {
				select {
				case <-ctx.Done():
					t.Fatal("reviewer did not start its ACP prompt")
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := s.readDirectMessageTranscript(); err != nil {
				t.Fatal(err)
			}
			next := *s.srv.activeCfg()
			next.HTTPServer.AuthToken = "operator-test-token"
			s.srv.ReplaceConfig(&next)
			endpoint := "/coddy/sessions/" + s.messageChild + "/subagent-message"
			if code, _ := httpJSON(t, s.ts, http.MethodPost, endpoint, `{"text":"unauthenticated"}`, nil); code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated child send: %d", code)
			}
			auth := map[string]string{"Authorization": "Bearer operator-test-token"}
			const followUp = `{"text":"review Windows too"}`
			s.status, s.body = httpJSON(t, s.ts, http.MethodPost, endpoint, followUp, auth)
			if err := s.checkChildMessage("steered"); err != nil {
				t.Fatal(err)
			}
			ref := s.tasks[s.messageChild]
			if task, err := bgtask.Default().Wait(ctx, ref.parentID, ref.taskID, 0); err != nil || task.Status != bgtask.StatusSucceeded {
				t.Fatalf("reviewer task: %v, %v", task, err)
			}
			calls := acptest.ReadLog(t, log)
			prompts := acptest.Methods(calls, "session/prompt")
			if len(prompts) != 2 || len(acptest.Methods(calls, "session/new")) != 1 || len(acptest.Methods(calls, "session/cancel")) != 0 {
				t.Fatalf("want two prompts on one uninterrupted provider session: %v", calls)
			}
			var ids [2]struct{ SessionID string }
			for i, prompt := range prompts {
				if err := json.Unmarshal(prompt.Params, &ids[i]); err != nil {
					t.Fatal(err)
				}
			}
			if ids[0].SessionID == "" || ids[0] != ids[1] || !strings.Contains(string(prompts[1].Params), "review Windows too") || strings.Contains(string(prompts[1].Params), "initial task") {
				t.Fatalf("follow-up reached the wrong provider prompt: %s %s", prompts[0].Params, prompts[1].Params)
			}
			code, transcript := httpJSON(t, s.ts, http.MethodGet, "/coddy/sessions/"+s.messageChild+"/messages", "", auth)
			meta, _ := transcript["subagent"].(map[string]any)
			if code != http.StatusOK || meta["directMessage"] != false {
				t.Fatalf("finished reviewer transcript: status %d, subagent %v; want directMessage false", code, meta)
			}
			if code, body := httpJSON(t, s.ts, http.MethodPost, endpoint, followUp, auth); code != http.StatusConflict {
				t.Fatalf("repeated send to finished reviewer: status %d, body %v; want 409", code, body)
			}
			messages, _ := json.Marshal(transcript["messages"])
			if strings.Count(string(messages), "permission: reject") != 2 {
				t.Fatalf("provider permission must be denied on both prompts: %d %s", code, messages)
			}
		})
	}
}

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
