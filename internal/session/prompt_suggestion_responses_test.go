package session

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestPromptCacheResponsesSuggestionGuard(t *testing.T) {
	const model = "fixture/model"
	for _, tc := range []struct {
		name   string
		mutate func(*PromptSuggestionFork)
		change func(*testing.T, *Manager, *State)
	}{
		{name: "compatible"},
		{name: "changed prefix", mutate: func(fork *PromptSuggestionFork) { fork.Messages[1].Content = "different prompt" }},
		{name: "changed credential", mutate: func(fork *PromptSuggestionFork) { fork.Input.APIKey = "another-key" }},
		{name: "changed output budget", mutate: func(fork *PromptSuggestionFork) { fork.Input.MaxTokens = 4096 }},
		{name: "missing assistant replay", mutate: func(fork *PromptSuggestionFork) { fork.Messages[2].ResponsesReplay = nil }},
		{name: "unsupported provider mode", mutate: func(fork *PromptSuggestionFork) { fork.Input.Responses.UseAPI = false }},
		{name: "changed permission", change: func(_ *testing.T, _ *Manager, st *State) { st.SetPermissionMode("bypass") }},
		{name: "changed grant", change: func(_ *testing.T, _ *Manager, st *State) { st.AddCommandGrantIfNew("go test") }},
		{name: "reloaded route", change: func(t *testing.T, m *Manager, _ *State) {
			next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("suggestion must not contact the replacement route with the retired turn")
				http.Error(w, "unexpected provider request", http.StatusBadRequest)
			}))
			t.Cleanup(next.Close)
			cfg := *m.Cfg()
			cfg.Providers = []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: next.URL + "/v1", APIKey: "replacement-key"}}
			m.ReplaceConfig(&cfg)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			bodies := make(chan map[string]json.RawMessage, 2)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) > 2 || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer fixture-key" {
					t.Error("unexpected provider request")
					http.Error(w, "unexpected provider request", http.StatusBadRequest)
					return
				}
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode provider request: %v", err)
					http.Error(w, "invalid JSON", http.StatusBadRequest)
					return
				}
				bodies <- body
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"resp_fixture","status":"completed","output":[{"type":"message","id":"msg_fixture","status":"completed","role":"assistant","content":[{"type":"output_text","text":"run the tests","annotations":[]}]}]}`)
			}))
			t.Cleanup(srv.Close)

			cfg := &config.Config{
				Paths:     config.Paths{Home: t.TempDir()},
				Agent:     config.Agent{Model: model},
				Providers: []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: srv.URL + "/v1", APIKey: "fixture-key", Proxy: "none"}},
				Models:    []config.ModelEntry{{Model: model}},
			}
			st := &State{ID: "sess_responses_suggestion"}
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "fix the bug"})
			m := NewManager(cfg, nil, nil, nil, "", nil)
			m.sessions[st.ID] = st
			on, off := true, false
			fork := PromptSuggestionFork{
				Model:     model,
				Auxiliary: st.CaptureAuxiliaryProvenance(cfg, true),
				Input: llm.ProviderInput{
					Name: "fixture", Type: "openai", Model: "model", APIKey: "fixture-key", SessionID: st.ID,
					BaseURL: srv.URL + "/v1", ProxyURL: "none", MaxTokens: 8192, RetryDisabled: true,
					Responses: config.ResponsesModelOptions{UseAPI: true, DynamicInstructions: &off, LosslessReplay: &on},
				},
				Messages: []llm.Message{
					{Role: llm.RoleSystem, Content: "standing prompt"},
					{Role: llm.RoleUser, Content: "fix the bug"},
					{Role: llm.RoleUser, Content: "legacy context", Ephemeral: true, Runtime: &llm.RuntimeContext{
						AppendOnly: &llm.ResponsesRuntimeState{Workspace: llm.ResponsesRuntimeWorkspace{Branch: "fixture"}},
					}},
				},
				Tools: []llm.ToolDefinition{{Name: "read", InputSchema: map[string]any{"type": "object"}}},
			}
			provider, err := llm.NewProvider(fork.Input)
			if err != nil {
				t.Fatal(err)
			}
			main, err := provider.Complete(t.Context(), fork.Messages, fork.Tools)
			if err != nil {
				t.Fatal(err)
			}
			fork.ResponsesProjection = main.ResponsesProjection
			if !fork.ResponsesProjection.Runtime() || main.ResponsesReplay == nil {
				t.Fatal("main request did not produce a runtime projection and replay")
			}
			answer := llm.Message{Role: llm.RoleAssistant, Content: main.Content, ResponsesReplay: main.ResponsesReplay}
			st.AddMessage(answer)
			fork.Messages = append(fork.Messages[:2], answer)
			if tc.mutate != nil {
				tc.mutate(&fork)
			}
			st.SetPromptSuggestionFork(fork)
			if tc.change != nil {
				tc.change(t, m, st)
			}
			text, err := m.GeneratePromptSuggestion(t.Context(), st.ID)
			if tc.mutate != nil || tc.change != nil {
				if text != "" || !IsPromptSuggestionSuppressed(err) || calls.Load() != 1 {
					t.Fatalf("incompatible fork: text=%q err=%v requests=%d", text, err, calls.Load())
				}
				return
			}
			if text != "run the tests" || err != nil || calls.Load() != 2 {
				t.Fatalf("compatible fork: text=%q err=%v requests=%d", text, err, calls.Load())
			}
			mainBody, suggestionBody := <-bodies, <-bodies
			var mainItems, suggestionItems []json.RawMessage
			if err := json.Unmarshal(mainBody["input"], &mainItems); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(suggestionBody["input"], &suggestionItems); err != nil {
				t.Fatal(err)
			}
			if len(suggestionItems) != len(mainItems)+2 ||
				!strings.Contains(string(suggestionItems[len(mainItems)]), `"id":"msg_fixture"`) ||
				!strings.Contains(string(suggestionItems[len(mainItems)+1]), "SUGGESTION MODE") {
				t.Fatalf("suggestion must append only the accepted answer and its instruction: %s", suggestionItems)
			}
			for i, item := range mainItems {
				if !bytes.Equal(item, suggestionItems[i]) {
					t.Fatalf("suggestion changed main input item %d", i)
				}
			}
			for _, field := range []string{"instructions", "tools", "max_output_tokens"} {
				if !bytes.Equal(mainBody[field], suggestionBody[field]) {
					t.Fatalf("suggestion changed %s", field)
				}
			}
			st.SetPermissionMode("bypass")
			text, err = m.GeneratePromptSuggestion(t.Context(), st.ID)
			if text != "" || !IsPromptSuggestionSuppressed(err) || calls.Load() != 2 {
				t.Fatalf("cached suggestion survived permission change: text=%q err=%v requests=%d", text, err, calls.Load())
			}
		})
	}
}
