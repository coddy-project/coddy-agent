package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestFirstTokenBudgetSurvivesCompactionThresholdRestart(t *testing.T) {
	for _, tc := range []struct {
		name          string
		threshold     bool
		fallbackDelay time.Duration
		retry         bool
		wantTimeout   bool
	}{
		{name: "plain fallback times out", fallbackDelay: 180 * time.Millisecond, wantTimeout: true},
		{name: "threshold restart also times out", threshold: true, fallbackDelay: 180 * time.Millisecond, wantTimeout: true},
		{name: "fallback can answer within the remainder", threshold: true, fallbackDelay: 40 * time.Millisecond},
		{name: "ordinary retry gets a fresh budget", threshold: true, fallbackDelay: 180 * time.Millisecond, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := stateOf(t)
			synctest.Test(t, func(t *testing.T) {
				stream, timeout, retries := true, 250, 0
				if tc.retry {
					retries = 1
				}
				fallbackWindow := 20000
				if tc.threshold {
					fallbackWindow = 10000
				}
				a, _ := windowAgent(t, st, config.Compaction{ThresholdPercent: 80}, nil, 20000, 0, 0)
				a.cfg.Models[0].Stream = &stream
				a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fake/fallback", MaxContextTokens: fallbackWindow, Stream: &stream})
				a.cfg.Agent.LLMFirstTokenTimeoutMS, a.cfg.Agent.LLMRetryMax = &timeout, &retries
				a.subagent = &session.SubagentMeta{PromptTemplate: "Fixture instructions.", FallbackModels: []string{"fake/fallback"}}
				// The fallback is already over threshold, but this turn has no
				// prior history to fold. The restart must keep the elapsed time.
				st.SetLastContextBreakdown(&session.ContextBreakdown{ProviderModel: "fake/fallback", ProviderInputTokens: 8500, ProviderEstimateTokens: 2000})
				wait := func(ctx context.Context, d time.Duration) error {
					select {
					case <-time.After(d):
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				answer := func(onChunk func(llm.StreamChunk)) *llm.Response {
					return answerStep("done")(nil, nil, onChunk)
				}
				var primaryCalls, fallbackCalls int
				primary := retryBudgetStreamFunc(func(ctx context.Context, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
					primaryCalls++
					if err := wait(ctx, 180*time.Millisecond); err != nil {
						return nil, err
					}
					if primaryCalls == 2 {
						return answer(onChunk), nil
					}
					return nil, errors.New("fixture primary unavailable")
				})
				fallback := retryBudgetStreamFunc(func(ctx context.Context, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
					fallbackCalls++
					if err := wait(ctx, tc.fallbackDelay); err != nil {
						return nil, err
					}
					return answer(onChunk), nil
				})
				a.providerFactory = func(input llm.ProviderInput) (llm.Provider, error) {
					if input.Model == "fallback" {
						return fallback, nil
					}
					return primary, nil
				}
				stop, err := a.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Continue."}})
				if tc.wantTimeout {
					if err == nil || !strings.Contains(err.Error(), "no output within 250ms") {
						t.Errorf("stop=%q, error=%v; want first-token timeout", stop, err)
					}
				} else if err != nil || stop != string(acp.StopReasonEndTurn) {
					t.Errorf("stop=%q, error=%v; want a normal answer", stop, err)
				}
				wantPrimary := 1
				if tc.retry {
					wantPrimary++
				}
				if primaryCalls != wantPrimary || fallbackCalls != 1 || a.autoCompactSkipLogged != tc.threshold {
					t.Errorf("primary calls=%d (want %d), fallback calls=%d (want one), fold skipped=%t (want %t)", primaryCalls, wantPrimary, fallbackCalls, a.autoCompactSkipLogged, tc.threshold)
				}
			})
		})
	}
}

func TestFirstTokenBudgetExcludesFallbackWindowDiscovery(t *testing.T) {
	for _, silent := range []bool{false, true} {
		name := "fallback answers after discovery"
		if silent {
			name = "silent fallback still times out"
		}
		t.Run(name, func(t *testing.T) {
			const returnedWindow = 32768
			stream, zero, ms := true, 0, 100
			cfg := &config.Config{
				Providers: []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: "http://unused.invalid", APIKey: "fixture", Proxy: "none"}},
				Models:    []config.ModelEntry{{Model: "fixture/primary", MaxContextTokens: 10000, Stream: &stream}, {Model: "fixture/fallback", Stream: &stream}},
				Agent:     config.Agent{Model: "fixture/primary", LLMRetryMax: &zero, LLMFirstTokenTimeoutMS: &ms},
			}
			log := slog.New(slog.DiscardHandler)
			cwd := t.TempDir()
			mgr := session.NewManager(cfg, nil, nil, log, cwd, nil)
			mgr.SetContextWindowLister(func(ctx context.Context, _ llm.ProviderInput) ([]llm.ModelEntry, error) {
				timer := time.NewTimer(300 * time.Millisecond)
				defer timer.Stop()
				select {
				case <-timer.C:
					return []llm.ModelEntry{{ID: "fallback", ContextWindow: returnedWindow}}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}, nil)
			st := mgr.NewEphemeralState()
			st.CWD = cwd
			a := NewAgent(cfg, st, resumePermissionSender{}, log)
			a.subagent = &session.SubagentMeta{PromptTemplate: "Fixture instructions.", FallbackModels: []string{"fixture/fallback"}}
			primary := &failingStreamProvider{err: errors.New("fixture primary unavailable")}
			mute := &silentLaneProvider{}
			answer := scripted(answerStep("done"))
			a.providerFactory = func(input llm.ProviderInput) (llm.Provider, error) {
				if input.Model != "fallback" {
					return primary, nil
				}
				if silent {
					return mute, nil
				}
				return answer, nil
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			stop, err := a.Run(ctx, []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Continue."}})
			if window, _ := a.contextWindowFor("fixture/fallback"); window != returnedWindow {
				t.Errorf("fallback window = %d, want the discovered %d", window, returnedWindow)
			}
			if silent {
				if mute.calls != 1 || err == nil || !strings.Contains(err.Error(), "no output within 100ms") {
					t.Fatalf("silent fallback calls=%d, stop=%q, error=%v", mute.calls, stop, err)
				}
			} else if err != nil || stop != string(acp.StopReasonEndTurn) || len(answer.requests) != 1 {
				t.Fatalf("answering fallback calls=%d, stop=%q, error=%v", len(answer.requests), stop, err)
			}
			if primary.calls != 1 {
				t.Fatalf("primary calls=%d, want one", primary.calls)
			}
		})
	}
}

func TestPromptCacheResponsesProjectionTriggersAutomaticCompaction(t *testing.T) {
	on, off, keep := true, false, 1
	st := stateOf(t, fixtureTurn("Previous prompt", 2, 1, 150), fixtureTurn("Current prompt", 1, 1, 150))
	summarizer := &compactCannedProvider{t: t, summary: "The previous task is complete."}
	a, _ := windowAgent(t, st, config.Compaction{KeepRecentTurns: &keep, ThresholdPercent: 80}, summarizer, 10000, 0, 0)
	provider, err := llm.NewProvider(llm.ProviderInput{Type: "openai", Model: "fixture", SessionID: st.GetID(), APIKey: "fixture", BaseURL: "http://127.0.0.1:1/v1", ProxyURL: "none", Responses: config.ResponsesModelOptions{UseAPI: true, LosslessReplay: &on, DynamicInstructions: &off}})
	if err != nil {
		t.Fatal(err)
	}
	transport := llmTransport{provider: provider, model: a.state.EffectiveModelID(a.cfg)}
	sys := &systemPromptBuild{Content: "Standing rules remain in effect."}
	transient := strings.Repeat("temporary external context. ", 850)
	runtime := turnRuntimeContext{legacy: transient, appendOnlyUserData: &transient, appendOnly: &llm.ResponsesRuntimeState{Workspace: llm.ResponsesRuntimeWorkspace{CWD: st.GetCWD()}}}
	estimate := func(runtime turnRuntimeContext) int {
		_, projection, _ := a.prepareResponsesContext(t.Context(), transport, a.buildTurnMessages(sys), nil, runtime, false, nil, 0)
		if !projection.Valid() {
			t.Fatal("no side-effect-free Responses projection")
		}
		a.useResponsesEstimate(projection)
		if got := st.GetLastContextBreakdown().EstimatedTotal; got != projection.EstimatedTokens() {
			t.Fatalf("context total %d, projection %d", got, projection.EstimatedTokens())
		}
		return projection.EstimatedTokens()
	}
	if n := estimate(turnRuntimeContext{}); n >= 8000 || a.maybeAutoCompact(t.Context()) {
		t.Fatalf("small canonical request compacted: %d tokens", n)
	}
	if n := estimate(runtime); n < 8000 {
		t.Fatalf("projected request missed threshold: %d tokens", n)
	}
	if !a.maybeAutoCompact(t.Context(), func() int { return estimate(turnRuntimeContext{}) }) {
		t.Fatal("projected request did not trigger a fold")
	}
	if got := windowOf(st)[0].Content; !strings.Contains(got, summarizer.summary) {
		t.Fatalf("window did not start with the completed summary: %s", got)
	}
	if len(summarizer.requests) != 1 {
		t.Fatalf("fold calls: %d", len(summarizer.requests))
	}
}

func TestPromptCacheResponsesProjectionAuthenticatedFoldBeforeDispatch(t *testing.T) {
	for _, responsesFallback := range []bool{false, true} {
		name := "Responses primary"
		if responsesFallback {
			name = "Responses fallback"
		}
		t.Run(name, func(t *testing.T) { checkAuthenticatedFoldBeforeDispatch(t, responsesFallback) })
	}
}

func checkAuthenticatedFoldBeforeDispatch(t *testing.T, responsesFallback bool) {
	t.Helper()
	const oldMarker = "older-history-marker"
	const summary = "The previous task is complete."
	var mainRequests, failedPrimaryRequests atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if responsesFallback && r.URL.Path == "/v1/chat/completions" {
			failedPrimaryRequests.Add(1)
			if !strings.Contains(string(body), oldMarker) || strings.Contains(string(body), summary) {
				t.Errorf("the wider Chat Completions primary was folded for the narrower fallback")
			}
			http.Error(w, "fixture unauthorized", http.StatusUnauthorized)
			return
		}
		mainRequests.Add(1)
		if strings.Contains(string(body), oldMarker) || !strings.Contains(string(body), summary) {
			t.Errorf("main request did not start with the folded history")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"Done.\",\"annotations\":[]}]}]}}\n\n")
	}))
	t.Cleanup(backend.Close)
	st := stateOf(t, []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat(oldMarker+" ", 1500)},
		{Role: llm.RoleAssistant, Content: "I finished the work."},
	})
	on, off, keep, zero := true, false, 1, 0
	fold := &compactCannedProvider{t: t, summary: summary}
	a, _ := windowAgent(t, st, config.Compaction{Model: "fold/model", KeepRecentTurns: &keep}, fold, 10000, 0, 0)
	a.cfg.Agent.LLMRetryMax = &zero
	a.cfg.Providers = append(a.cfg.Providers, config.ProviderConfig{Name: "fold", Type: "openai", APIKey: "fixture"})
	a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fold/model", MaxContextTokens: 128000})
	if responsesFallback {
		a.cfg.Models[0].MaxContextTokens = 128000
		a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fake/fallback", MaxContextTokens: 10000})
		a.subagent = &session.SubagentMeta{PromptTemplate: "Fixture instructions.", FallbackModels: []string{"fake/fallback"}}
	}
	a.providerFactory = func(input llm.ProviderInput) (llm.Provider, error) {
		if input.Name == "fold" {
			return fold, nil
		}
		input.BaseURL, input.ProxyURL = backend.URL+"/v1", "none"
		if !responsesFallback || input.Model == "fallback" {
			input.Responses = config.ResponsesModelOptions{UseAPI: true, LosslessReplay: &on, DynamicInstructions: &off}
		}
		provider, err := llm.NewProvider(input)
		if err != nil {
			return nil, err
		}
		if responsesFallback {
			return provider, nil
		}
		// A chain cannot predict which route will be used. The authenticated
		// primary must pause before making an HTTP request with the old window.
		return llm.NewFallbackChain([]llm.FallbackCandidate{{Provider: provider}, {Provider: fold}}, nil), nil
	}
	if _, err := a.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Continue."}}); err != nil {
		t.Fatal(err)
	}
	if mainRequests.Load() != 1 || len(fold.requests) != 1 {
		t.Fatalf("main HTTP calls=%d, fold calls=%d", mainRequests.Load(), len(fold.requests))
	}
	if responsesFallback && failedPrimaryRequests.Load() != 1 {
		t.Fatalf("failed primary attempts = %d, want 1", failedPrimaryRequests.Load())
	}
}

type chatCompactionCase struct {
	name                string
	mixed, betweenSteps bool
	responsesPrimary    bool
	primaryRecovers     bool
	ordinaryRetry       bool
	widerFallback       bool
	restoredModel       string
	chatOnly            bool
	countPromptContext  bool
}

func TestPromptCacheCanonicalCompactionReusesExtensionContext(t *testing.T) {
	for _, tc := range []chatCompactionCase{
		{name: "initial Chat fold"},
		{name: "Chat-only chain threshold restart", mixed: true, chatOnly: true},
		{name: "fresh contribution on each tool step", mixed: true, chatOnly: true, betweenSteps: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.countPromptContext = true
			checkChatFallbackCompaction(t, tc)
		})
	}
}

func TestPromptCacheMixedFallbackKeepsChatCompaction(t *testing.T) {
	for _, tc := range []chatCompactionCase{
		{name: "first step control"},
		{name: "first step with fallback", mixed: true},
		{name: "between steps control", betweenSteps: true},
		{name: "between steps with fallback", mixed: true, betweenSteps: true},
		{name: "between steps on Chat fallback", mixed: true, betweenSteps: true, responsesPrimary: true},
		{name: "ordinary retry tries primary again", mixed: true, betweenSteps: true, responsesPrimary: true, ordinaryRetry: true},
		{name: "primary recovers between steps", mixed: true, betweenSteps: true, responsesPrimary: true, primaryRecovers: true},
		{name: "wider fallback is below its threshold", mixed: true, betweenSteps: true, responsesPrimary: true, widerFallback: true},
		{name: "restored Chat measurement belongs to fallback", mixed: true, responsesPrimary: true, restoredModel: "fake/fallback"},
		{name: "restored Chat measurement from a different model is ignored", mixed: true, responsesPrimary: true, restoredModel: "fake/unrelated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkChatFallbackCompaction(t, tc)
		})
	}
}

func checkChatFallbackCompaction(t *testing.T, tc chatCompactionCase) {
	t.Helper()
	const oldMarker = "older-history-marker"
	const summary = "The previous task is complete."
	wantFold := !tc.widerFallback && !tc.primaryRecovers && tc.restoredModel != "fake/unrelated"
	var chatRequests, responsesRequests atomic.Int32
	var promptContextCalls func() int
	var home string
	if tc.countPromptContext {
		home = t.TempDir()
		promptContextCalls = installPromptContextCounter(t, home)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tc.responsesPrimary && r.URL.Path == "/v1/responses" {
			attempt := responsesRequests.Add(1)
			if tc.primaryRecovers && attempt == 2 || tc.ordinaryRetry && attempt == 3 {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				if strings.Contains(string(body), oldMarker) != tc.primaryRecovers {
					t.Errorf("unexpected history sent to the recovered primary on attempt %d", attempt)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Done.","annotations":[]}]}]}}`+"\n\n")
				return
			}
			http.Error(w, "fixture unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected fallback request: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		step := chatRequests.Add(1)
		if promptContextCalls != nil {
			if got := promptContextCalls(); got != 1 {
				t.Errorf("Chat request %d saw %d new extension context calls, want one", step, got)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if tc.betweenSteps && step == 1 {
			if !strings.Contains(string(body), oldMarker) || strings.Contains(string(body), summary) {
				t.Error("the first Chat Completions request folded before reaching the threshold")
			}
			// Provider usage updates the ordinary canonical estimate for
			// the next step, past 80% of the 10,000-token window.
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_fixture","type":"function","function":{"name":"coddy_todo_plan_read","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":8500,"completion_tokens":10}}`+"\n\ndata: [DONE]\n\n")
			return
		}
		if strings.Contains(string(body), oldMarker) == wantFold || strings.Contains(string(body), summary) != wantFold {
			t.Errorf("unexpected Chat Completions history: want fold=%t", wantFold)
		}
		if tc.responsesPrimary && responsesRequests.Load() != step {
			t.Error("resuming the threshold-paused fallback redispatched the primary")
		}
		if tc.ordinaryRetry && step == 2 {
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Done.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(backend.Close)
	oldWords, wantCalls := 2000, int32(1)
	if tc.betweenSteps {
		oldWords, wantCalls = 250, 2
	} else if tc.restoredModel != "" {
		oldWords = 250
	}
	st := stateOf(t, []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat(oldMarker+" ", oldWords)},
		{Role: llm.RoleAssistant, Content: "I finished the work."},
	})
	on, off, keep, retries, threshold := true, false, 1, 0, 80
	if tc.ordinaryRetry {
		retries = 1
	}
	primaryWindow, fallbackWindow := 10000, 10000
	if tc.responsesPrimary && !tc.widerFallback {
		primaryWindow = 128000 // Its window must not suppress a narrower fallback's fold.
	}
	if tc.widerFallback {
		fallbackWindow = 16000 // Its window must not inherit the primary's smaller threshold.
	}
	fold := &compactCannedProvider{t: t, summary: summary}
	a, logs := windowAgent(t, st, config.Compaction{Model: "fold/model", KeepRecentTurns: &keep, ThresholdPercent: threshold}, fold, primaryWindow, 0, 0)
	a.cfg.Paths.Home = home
	a.cfg.Agent.LLMRetryMax = &retries
	a.cfg.Providers = append(a.cfg.Providers, config.ProviderConfig{Name: "fold", Type: "openai", APIKey: "fixture"})
	a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fold/model", MaxContextTokens: 128000})
	a.subagent = &session.SubagentMeta{PromptTemplate: "Fixture instructions."}
	if tc.mixed {
		a.subagent.FallbackModels = []string{"fake/fallback"}
		a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fake/fallback", MaxContextTokens: fallbackWindow})
	}
	a.providerFactory = func(input llm.ProviderInput) (llm.Provider, error) {
		if input.Name == "fold" {
			return fold, nil
		}
		input.BaseURL, input.ProxyURL = backend.URL+"/v1", "none"
		if tc.mixed && !tc.chatOnly && (input.Model == "fallback") != tc.responsesPrimary {
			input.Responses = config.ResponsesModelOptions{UseAPI: true, LosslessReplay: &on, DynamicInstructions: &off}
		}
		return llm.NewProvider(input)
	}
	if tc.restoredModel != "" {
		st.SessionDir = t.TempDir()
		restored := &session.ContextBreakdown{Conversation: 3000, EstimatedTotal: 3000, ProviderInputTokens: 8500, ProviderEstimateTokens: 3000, ProviderModel: tc.restoredModel}
		if err := session.WriteSessionContextBreakdown(st.SessionDir, restored); err != nil {
			t.Fatal(err)
		}
		stats, err := session.ReadSessionStats(st.SessionDir)
		if err != nil {
			t.Fatal(err)
		}
		st.SetLastContextBreakdown(stats.ContextBreakdown)
	}
	if _, err := a.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Continue."}}); err != nil {
		t.Fatal(err)
	}
	wantFolds, wantResponses := 0, wantCalls
	if wantFold {
		wantFolds = 1
	}
	if tc.primaryRecovers {
		wantCalls = 1
	}
	if tc.ordinaryRetry {
		wantResponses++
	}
	if chatRequests.Load() != wantCalls || len(fold.requests) != wantFolds {
		t.Fatalf("Chat Completions calls=%d, fold calls=%d\n%s", chatRequests.Load(), len(fold.requests), logs)
	}
	if tc.responsesPrimary && responsesRequests.Load() != wantResponses {
		t.Fatalf("Responses attempts=%d, want %d", responsesRequests.Load(), wantResponses)
	}
}
