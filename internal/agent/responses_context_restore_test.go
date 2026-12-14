package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheResponsesFallbackUsageDoesNotAnchorResumedChat(t *testing.T) {
	const oldMarker = "older-history-marker"
	const reportedInput = 8500
	var resume atomic.Bool
	var responsesCalls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			if !resume.Load() {
				http.Error(w, "fixture primary unavailable", http.StatusUnauthorized)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			if !strings.Contains(string(body), oldMarker) {
				t.Error("resumed Chat Completions lost uncompressed history")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"Done."},"finish_reason":"stop"}],"usage":{"prompt_tokens":3000,"completion_tokens":10}}`+"\n\ndata: [DONE]\n\n")
		case "/v1/responses":
			responsesCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Done.","annotations":[]}]}],"usage":{"input_tokens":8500,"output_tokens":10,"total_tokens":8510}}}`+"\n\n")
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(backend.Close)

	on, off, keep, zero := true, false, 1, 0
	fold := &compactCannedProvider{t: t, summary: "History folded."}
	newAgent := func(st *session.State) *Agent {
		a, _ := windowAgent(t, st, config.Compaction{Model: "fold/model", KeepRecentTurns: &keep, ThresholdPercent: 80}, fold, 10000, 0, 0)
		a.cfg.Agent.LLMRetryMax = &zero
		a.cfg.Providers = append(a.cfg.Providers, config.ProviderConfig{Name: "fold", Type: "openai", APIKey: "fixture"})
		a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fold/model", MaxContextTokens: 128000}, config.ModelEntry{Model: "fake/fallback"})
		a.subagent = &session.SubagentMeta{PromptTemplate: "Fixture instructions.", FallbackModels: []string{"fake/fallback"}}
		a.providerFactory = func(input llm.ProviderInput) (llm.Provider, error) {
			if input.Name == "fold" {
				return fold, nil
			}
			input.BaseURL, input.ProxyURL = backend.URL+"/v1", "none"
			if input.Model == "fallback" {
				input.Responses = config.ResponsesModelOptions{UseAPI: true, LosslessReplay: &on, DynamicInstructions: &off}
			}
			return llm.NewProvider(input)
		}
		return a
	}
	st := stateOf(t, []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat(oldMarker+" ", 250)},
		{Role: llm.RoleAssistant, Content: "I finished the work."},
	})
	st.SessionDir = t.TempDir()
	prompt := []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Continue."}}
	if _, err := newAgent(st).Run(t.Context(), prompt); err != nil {
		t.Fatal(err)
	}
	live := st.GetLastContextBreakdown()
	if live == nil || !live.ResponsesEstimate || live.ProviderInputTokens != reportedInput {
		t.Fatalf("expected a live Responses measurement: %+v", live)
	}
	stats, err := session.ReadSessionStats(st.SessionDir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.ContextBreakdown == nil || stats.TokenUsageTotal.InputTokens != reportedInput {
		t.Fatalf("fallback breakdown and usage totals were not persisted: %+v", stats)
	}

	// Restore exactly the breakdown available to a child on resume, without
	// its previous in-process projection or request replay proof.
	resumed := stateOf(t, st.GetMessages())
	resumed.SessionDir = st.SessionDir
	a := newAgent(resumed)
	resumed.SetLastContextBreakdown(stats.ContextBreakdown)
	resume.Store(true)
	if _, err := a.Run(t.Context(), prompt); err != nil {
		t.Fatal(err)
	}
	if responsesCalls.Load() != 1 || len(fold.requests) != 0 {
		t.Fatalf("Responses calls=%d, folds=%d; want one fallback and no fold", responsesCalls.Load(), len(fold.requests))
	}
	if b := stats.ContextBreakdown; b.ProviderInputTokens != 0 || b.ProviderEstimateTokens != 0 || b.ProviderModel != "" {
		t.Fatalf("Responses measurement persisted as a canonical usage anchor: %+v", b)
	}
	resumedStats, err := session.ReadSessionStats(resumed.SessionDir)
	if err != nil {
		t.Fatal(err)
	}
	if b := resumedStats.ContextBreakdown; b == nil || b.ProviderInputTokens != 3000 || b.ProviderEstimateTokens == 0 || b.ProviderModel != "fake/model" {
		t.Fatalf("canonical Chat usage anchor was not persisted: %+v", b)
	}
}
