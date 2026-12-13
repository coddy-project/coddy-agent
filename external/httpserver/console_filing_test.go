//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestRemoteConsoleFilingOptIn(t *testing.T) {
	for _, want := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/responses" {
				http.NotFound(w, r)
				return
			}
			var req struct {
				Metadata json.RawMessage `json:"metadata"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			opts := httpPromptRunOpts(req.Metadata)
			if opts.AutoDescribe != want || opts.SurfaceSystemPrompt != "" || opts.Lang != "ru" {
				t.Errorf("metadata %s: AutoDescribe=%v, want %v; lang=%q, web prompt=%t", req.Metadata, opts.AutoDescribe, want, opts.Lang, opts.SurfaceSystemPrompt != "")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer srv.Close()
		h, err := remote.NewHandler(remote.Options{BaseURL: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		_, err = h.HandleSessionPromptWithSender(t.Context(), acp.SessionPromptParams{
			SessionID: "sess_test", Prompt: []acp.ContentBlock{{Type: "text", Text: "git status"}},
		}, noopSender{}, &session.PromptRunOpts{AutoDescribe: want, Lang: "ru"})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{`{}`, `{"surface":"webui"}`, `{"surface":"unknown"}`, `{"surface":true}`} {
		if httpPromptRunOpts(json.RawMessage(raw)).AutoDescribe {
			t.Errorf("unexpected auto-description for %s", raw)
		}
	}
}

func (s *remoteClientState) sendConsolePrompts() error {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || req.Messages[1].Content != "Check the release notes" {
			http.Error(w, "expected only the first prompt", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Release notes\ntags: Release, docs, release"},"finish_reason":"stop"}]}`))
	}))
	defer model.Close()
	cfg := *s.cfg
	cfg.Providers = []config.ProviderConfig{{Name: "remote", Type: "openai", APIKey: "demo", APIBase: model.URL + "/v1"}}
	stream := false
	cfg.Models = []config.ModelEntry{{Model: "remote/alpha", Stream: &stream}}
	s.srv.ReplaceConfig(&cfg)
	s.mgr.ReplaceConfig(&cfg)
	for _, text := range []string{"Check the release notes", "Check the links too"} {
		_, err := s.client.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
			SessionID: s.sessionID, Prompt: []acp.ContentBlock{{Type: "text", Text: text}},
		}, s.sender, &session.PromptRunOpts{AutoDescribe: true})
		if err != nil {
			return err
		}
		// The client sees [DONE] before the HTTP handler's deferred unlock.
		deadline := time.Now().Add(5 * time.Second)
		for s.srv.sessionTurnActive(s.sessionID) {
			if time.Now().After(deadline) {
				return fmt.Errorf("console session %s still busy after %q", s.sessionID, text)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := s.mgr.FileStore().ListSnapshots("", false)
		if err != nil {
			return err
		}
		if len(rows) == 1 && len(rows[0].Tags) > 0 {
			if n := calls.Load(); n != 1 {
				return fmt.Errorf("got %d naming requests for two turns, want one", n)
			}
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("console session %s received no tags", s.sessionID)
}

func (s *remoteClientState) checkConsoleFiling() (err error) {
	req, err := http.NewRequest(http.MethodGet, s.ts.URL+"/coddy/sessions?tags=release", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	res, err := s.ts.Client().Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := res.Body.Close(); err == nil {
			err = closeErr
		}
	}()
	var rows struct {
		Sessions []struct {
			ID, Title string
			Tags      []string
		} `json:"sessions"`
	}
	if err := json.NewDecoder(res.Body).Decode(&rows); err != nil {
		return err
	}
	if len(rows.Sessions) != 1 || rows.Sessions[0].ID != s.sessionID || rows.Sessions[0].Title != "Release notes" || !slices.Equal(rows.Sessions[0].Tags, []string{"release", "docs"}) {
		return fmt.Errorf("unexpected console history: %+v", rows.Sessions)
	}
	return nil
}
