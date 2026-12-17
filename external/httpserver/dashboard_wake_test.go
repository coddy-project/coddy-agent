//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// Stop the wake at admission, not with a sleep: even a slow poll must see
// the same card while the child hands its result back to its parent.
func TestDashboardBackgroundHandoff(t *testing.T) {
	resume := make(chan struct{})
	admitted := make(chan struct{})
	running := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	mgr, srv, _ := testHTTPServerPersistWithRunner(t, func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		if prompt[0].Text == "delegate" {
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "delegate"})
			st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "waiting for results"})
			return string(acp.StopReasonEndTurn), nil
		}
		if wake := st.TakeTurnWake(); wake != nil {
			for _, task := range wake.Tasks {
				bgtask.Default().MarkWokeAgent(st.GetID(), task.ID)
			}
		}
		close(running)
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return string(acp.StopReasonEndTurn), nil
	})
	created, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := created.SessionID
	if _, err := mgr.HandleSessionPrompt(t.Context(), acp.SessionPromptParams{SessionID: id, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "delegate"}}}); err != nil {
		t.Fatal(err)
	}
	pool := bgtask.Default()
	agent.NewBackgroundWaker(nil, func(ctx context.Context, wake agent.Wake) error {
		close(admitted)
		select {
		case <-resume:
		case <-t.Context().Done():
			return context.Canceled
		}
		_, err := srv.RunBackgroundWake(ctx, wake)
		done <- err
		return err
	}).Attach(pool)
	t.Cleanup(func() { pool.SubscribeKeyed(bgtask.WakeWatcherKey, nil); pool.StopSession(id); pool.ReleaseSession(id) })
	check := func(status string, n int, active bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/dashboard?all=true", nil))
		var result struct {
			ActiveCount int
			Sessions    []struct {
				ID, Status        string
				TurnActive        bool
				BackgroundRunning int
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Sessions) != 1 {
			t.Errorf("want one root %s in %s, got %+v", id, status, result)
			return
		}
		row := result.Sessions[0]
		wantCount := 1
		if status == "idle" {
			wantCount = 0
		}
		if row.ID != id || row.Status != status || row.BackgroundRunning != n || row.TurnActive != active || result.ActiveCount != wantCount {
			t.Errorf("want status=%s running=%d active=%t activeCount=%d, got %+v", status, n, active, wantCount, result)
		}
	}
	child := session.NewSessionID()
	finishChild := launchDashboardTask(t, bgtask.Spec{SessionID: id, Kind: bgtask.KindAgent, Agent: &bgtask.AgentInfo{Name: "worker", SessionID: child}, NotifyOnFinish: true})
	finishCommand := launchDashboardTask(t, bgtask.Spec{SessionID: child, Kind: bgtask.KindCommand, Command: "held"})
	check("background", 2, false)
	finishCommand()
	check("background", 1, false)
	finishChild()
	select {
	case <-admitted:
	case <-time.After(5 * time.Second):
		t.Fatal("no automatic continuation")
	}
	check("background", 0, false)
	close(resume)
	select {
	case <-running:
	case err := <-done:
		t.Fatalf("wake returned early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not resume")
	}
	check("working", 0, true)
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not finish")
	}
	check("idle", 0, false)
}
