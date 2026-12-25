//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

func attentionResponse(s *Server, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/coddy/attention", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestTurnAttentionFeature(t *testing.T) {
	ask := make(chan struct{})
	mgr, s, _ := testHTTPServerPersistWithRunner(t, func(ctx context.Context, st *session.State, _ []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		select {
		case <-ask:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if _, err := sender.RequestPermission(ctx, acp.PermissionRequestParams{SessionID: st.GetID(), ToolCall: acp.PermissionToolCall{ToolCallID: "call", Title: "private command"}}); err != nil {
			return "", err
		}
		_, err := sender.RequestQuestion(ctx, acp.QuestionRequestParams{SessionID: st.GetID(), RequestID: "q"})
		return string(acp.StopReasonEndTurn), err
	})
	s.SetExtraAuthTokens([]string{"test-phone"})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sn, err := mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := sn.SessionID
	var revision uint64
	check := func(want string) error {
		for {
			r := attentionResponse(s, "test-phone")
			if r.Code != 200 {
				return fmt.Errorf("GET /coddy/attention: %d", r.Code)
			}
			var got struct {
				Active   bool
				Event    string
				Revision uint64
			}
			d := json.NewDecoder(r.Body)
			d.DisallowUnknownFields()
			if err := d.Decode(&got); err != nil {
				return err
			}
			if got.Event == want {
				if got.Active != (want != "idle" && want != "done") || (want != "idle" && got.Revision <= revision) || r.Header().Get("Cache-Control") != "no-store" {
					return fmt.Errorf("invalid snapshot: %+v", got)
				}
				revision = got.Revision
				return nil
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("expected %s, got %+v", want, got)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	done := make(chan error, 1)
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a phone polling the protected attention endpoint$`, func() error {
			if err := check("idle"); err != nil {
				return err
			}
			if code := attentionResponse(s, "").Code; code != 401 {
				return fmt.Errorf("unauthenticated status %d", code)
			}
			return nil
		})
		sc.Step(`^a turn starts on the server$`, func() {
			sender := s.configureSender(NewSender(s.activeCfg(), io.Discard, true, "model"))
			go func() {
				_, err := mgr.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{SessionID: id, Prompt: []acp.ContentBlock{{Type: "text", Text: "private prompt"}}}, sender, nil)
				done <- err
			}()
		})
		sc.Step(`^the phone sees "([^"]*)"$`, check)
		sc.Step(`^the agent asks for permission$`, func() { close(ask) })
		sc.Step(`^the operator grants permission$`, func() error {
			if !CompletePermissionAnswer(id, "call", &acp.PermissionResult{Outcome: "selected", OptionID: "allow"}) {
				return fmt.Errorf("permission not pending")
			}
			return nil
		})
		sc.Step(`^the operator answers the question$`, func() error {
			if !CompleteQuestionAnswer(id, "q", &acp.QuestionResult{}) {
				return fmt.Errorf("question not pending")
			}
			select {
			case err := <-done:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/turn_attention.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("attention feature failed")
	}
}
