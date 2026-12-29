package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const answerEvents = `data: {"type":"response.output_text.delta","delta":"Ready"}

data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Ready","annotations":[]}]}]}}

`

type slowCodexStep struct {
	agent *Agent
	state *session.State
	calls int
	stop  string
	err   error
}

func newSlowCodexStep(t *testing.T) *slowCodexStep {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, answerEvents)
	}))
	t.Cleanup(srv.Close)
	t.Setenv(llm.EnvCodexBaseURL, srv.URL)
	home := t.TempDir()
	writeAgentCodexCredential(t, home, "fake")
	s := &slowCodexStep{}
	s.agent, s.state = outputLimitAgent(t, nil, func(c *config.Config) {
		c.Paths.Home = home
		c.Providers[0] = config.ProviderConfig{Name: "fake", Type: "codex", Proxy: "none"}
		c.Models[0].ReasoningLevels = &[]string{"xhigh"}
		c.Models[0].ReasoningDefault = "xhigh"
	})
	s.agent.providerFactory = func(in llm.ProviderInput) (llm.Provider, error) {
		if in.Type != "codex" || in.ReasoningEffort != "xhigh" || in.CallBudget != 90*time.Second {
			return nil, fmt.Errorf("provider=%s effort=%s quota budget=%s", in.Type, in.ReasoningEffort, in.CallBudget)
		}
		provider, err := llm.NewProvider(in)
		if err != nil {
			return nil, err
		}
		return retryBudgetStreamFunc(func(ctx context.Context, emit func(llm.StreamChunk)) (*llm.Response, error) {
			s.calls++
			// A real socket blocks the synctest clock. Model the silent interval
			// inside Stream, then deliver the answer through the Codex SSE client.
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(2 * time.Minute):
			}
			return provider.Stream(ctx, []llm.Message{{Role: llm.RoleUser, Content: "Hello"}}, nil, emit)
		}), nil
	}
	return s
}

func (s *slowCodexStep) run(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { s.stop, s.err = runOutputLimitTurn(s.agent) })
}

func (s *slowCodexStep) check() error {
	msgs := s.state.GetMessages()
	if s.calls != 1 || s.err != nil || s.stop != string(acp.StopReasonEndTurn) || len(msgs) == 0 || msgs[len(msgs)-1].Content != "Ready" {
		return fmt.Errorf("calls=%d stop=%s err=%v", s.calls, s.stop, s.err)
	}
	return nil
}

func TestResponsesPrivateReasoningStopsFirstTokenTimer(t *testing.T) {
	for _, kind := range []string{"response.reasoning_text.delta", "response.reasoning.delta"} {
		t.Run(kind, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "data: {\"type\":%q,\"delta\":\"PRIVATE_SENTINEL\"}\n\n", kind)
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(700 * time.Millisecond):
				}
				_, _ = io.WriteString(w, answerEvents)
			}))
			defer srv.Close()
			provider, err := llm.NewProvider(llm.ProviderInput{Name: "fake", Type: "openai", Model: "model", APIKey: "fixture", BaseURL: srv.URL + "/v1", ProxyURL: "none", Responses: config.ResponsesModelOptions{UseAPI: true}})
			if err != nil {
				t.Fatal(err)
			}
			sender := &outputLimitSender{}
			a, st := outputLimitAgentWith(t, provider, llmRetryMax(0), sender)
			var logs bytes.Buffer
			a.log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			ms := 500
			a.cfg.Agent.LLMFirstTokenTimeoutMS = &ms
			if stop, err := runOutputLimitTurn(a); err != nil || stop != string(acp.StopReasonEndTurn) {
				t.Fatalf("stop=%s err=%v", stop, err)
			}
			msgs := st.GetMessages()
			if msgs[len(msgs)-1].Content != "Ready" || strings.Contains(fmt.Sprint(msgs, sender.updates, logs.String()), "PRIVATE_SENTINEL") {
				t.Fatal("wrong answer or leaked private reasoning")
			}
		})
	}
}

func TestFirstTokenStepTimeoutCodexReasoningDefaults(t *testing.T) {
	a, _ := outputLimitAgent(t, nil, nil)
	for _, effort := range []string{"medium", "max"} {
		in := llm.ProviderInput{Type: "codex", ReasoningEffort: effort, CodexUltraEffort: effort}
		want := a.firstTokenStepTimeout(in)
		in.ReasoningEffort = "ultra"
		if got := a.firstTokenStepTimeout(in); got != want {
			t.Errorf("ultra mapped to %s: %v, want %v", effort, got, want)
		}
	}
	for _, tc := range []struct {
		provider, effort string
		want             time.Duration
	}{
		{"codex", "high", 5 * time.Minute},
		{"codex", "xhigh", 5 * time.Minute},
		{"codex", "max", 5 * time.Minute},
		{"codex", "persistent", 5 * time.Minute},
		{"codex", "low", 90 * time.Second},
		{"codex", "", 90 * time.Second},
		{"openai", "xhigh", 90 * time.Second},
	} {
		in := llm.ProviderInput{Type: tc.provider, ReasoningEffort: tc.effort}
		a.cfg.Agent.LLMFirstTokenTimeoutMS = nil
		if got := a.firstTokenStepTimeout(in); got != tc.want {
			t.Errorf("%s/%s: %v, want %v", tc.provider, tc.effort, got, tc.want)
		}
		for _, ms := range []int{0, 1800} {
			a.cfg.Agent.LLMFirstTokenTimeoutMS = &ms
			if got := a.firstTokenStepTimeout(in); got != time.Duration(ms)*time.Millisecond {
				t.Errorf("%s/%s: explicit %d ms became %v", tc.provider, tc.effort, ms, got)
			}
		}
	}
}

func TestFirstTokenDeadlineByAttempt(t *testing.T) {
	for _, tc := range []struct {
		primary, fallback, effort string
		want                      time.Duration
	}{
		{"codex", "", "low", 90 * time.Second},
		{"codex", "", "xhigh", 5 * time.Minute},
		{"openai", "codex", "high", 5 * time.Minute},
		{"codex", "openai", "high", 90 * time.Second},
	} {
		t.Run(tc.primary+"-"+tc.fallback+"-"+tc.effort, func(t *testing.T) {
			a, _ := outputLimitAgent(t, nil, func(c *config.Config) {
				llmRetryMax(0)(c)
				c.Providers[0].Type = tc.primary
				c.Models[0].ReasoningLevels = &[]string{tc.effort}
				c.Models[0].ReasoningDefault = tc.effort
				if tc.fallback != "" {
					c.Providers = append(c.Providers, config.ProviderConfig{Name: "second", Type: tc.fallback, APIKey: "fixture"})
					c.Models = append(c.Models, config.ModelEntry{Model: "second/backup", MaxTokens: 100})
				}
			})
			if tc.fallback != "" {
				a.subagent = &session.SubagentMeta{PromptTemplate: "Fixture instructions.", FallbackModels: []string{"second/backup"}}
			}
			a.providerFactory = func(in llm.ProviderInput) (llm.Provider, error) {
				return retryBudgetStreamFunc(func(ctx context.Context, emit func(llm.StreamChunk)) (*llm.Response, error) {
					if tc.fallback != "" && in.Model != "backup" {
						time.Sleep(30 * time.Second)
						return nil, fmt.Errorf("primary unavailable")
					}
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(6 * time.Minute):
						return answerStep("too late")(nil, nil, emit), nil
					}
				}), nil
			}
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				stop, err := runOutputLimitTurn(a)
				if elapsed := time.Since(start); elapsed != tc.want || err == nil || !strings.Contains(err.Error(), "no output within "+tc.want.String()) {
					t.Errorf("stop=%s after %s, error=%v; want timeout at %s", stop, elapsed, err, tc.want)
				}
			})
		})
	}
}
