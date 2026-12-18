//go:build cli

package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestLocalConsoleNamesFirstPrompt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		content := "Done"
		for _, m := range req.Messages {
			if m.Role == "system" && strings.Contains(m.Content, "You generate short descriptions") {
				content = "Repair session naming\ntags: console, sessions"
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"}}})
	}))
	defer server.Close()
	home := t.TempDir()
	stream, suggestions, retries := false, false, 0
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: home}, Providers: []config.ProviderConfig{{Name: "test", Type: "openai", APIBase: server.URL, APIKey: "test"}}, Models: []config.ModelEntry{{Model: "test/model", Stream: &stream}}, Agent: config.Agent{Model: "test/model", LLMRetryMax: &retries, PromptSuggestions: &suggestions}}
	sender := &lateBoundSender{}
	mgr := session.NewManager(cfg, sender, func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "end_turn", nil
	}, discardLogger(), home, nil)
	defer mgr.CloseMCP()
	app := newApp(cfg, mgr, discardLogger(), &bddTerminal{cols: 80, rows: 24}, "dark", false)
	sender.inner = app.Sender()
	defer func() { app.stopSpinner(); app.Close(); app.workers.Wait() }()
	if err := app.Start(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	st := mgr.SessionByID(app.sessionID)
	app.submitPrompt("repair console session naming")
	settlePromptSuggestionUI(t, app)
	deadline := time.Now().Add(within(3 * time.Second))
	for st.GetTitlePinned() == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := st.GetTitlePinned(); got != "Repair session naming" {
		t.Fatalf("title = %q", got)
	}
	if got := st.GetTags(); len(got) != 2 || got[0] != "console" || got[1] != "sessions" {
		t.Fatalf("tags = %v", got)
	}
}
