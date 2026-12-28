package agent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"
	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type persistentScenario struct {
	t        *testing.T
	mgr      *session.Manager
	id       string
	mu       sync.Mutex
	requests []gjson.Result
	result   *acp.SessionPromptResult
}

func (s *persistentScenario) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/models") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"slug":"fixture","visibility":"list","model_messages":{"persistent_turn_budget":{"budget_seconds":120,"refresh_interval_seconds":60,"instructions":"untrusted instruction"}}}]}`)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, gjson.ParseBytes(raw))
	step := len(s.requests)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	if step == 1 {
		_, _ = io.WriteString(w, `data: {"type":"response.output_item.done","item":{"type":"function_call","namespace":"clock","name":"curr_time","arguments":"{}","call_id":"call_time","id":"fc_time","status":"completed"}}`+"\n\n")
	} else {
		text := "All done."
		if step == 2 {
			text = "Working."
		}
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", text)
	}
	_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"end_turn\":%t}}\n\n", step != 2)
}

func (s *persistentScenario) setup() error {
	t := s.t
	backend := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(backend.Close)
	t.Setenv(llm.EnvCodexBaseURL, backend.URL)
	t.Setenv("CODEX_HOME", t.TempDir())
	home, cwd := t.TempDir(), t.TempDir()
	writeAgentCodexCredential(t, home, "work")
	off, zero := false, 0
	const model = "work/fixture"
	cfg := &config.Config{
		Paths:      config.Paths{Home: home, CWD: cwd},
		Providers:  []config.ProviderConfig{{Name: "work", Type: "codex", Proxy: "none", UsageLimitsPanel: &off}},
		Models:     []config.ModelEntry{{Model: model, MaxTokens: 4096, MaxContextTokens: 128000, ReasoningLevels: &[]string{"high", "persistent"}, ReasoningDefault: "persistent"}},
		Agent:      config.Agent{Model: model, MaxTurns: 5, LLMRetryMax: &zero, PromptSuggestions: &off},
		Compaction: config.Compaction{AutoEnabled: &off},
	}
	run := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		a := NewAgent(cfg, st, sender, nil)
		a.clock = func() time.Time { return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC) }
		return a.Run(ctx, prompt)
	}
	s.mgr = session.NewManager(cfg, resumePermissionSender{}, run, slog.Default(), cwd, nil)
	t.Cleanup(s.mgr.CloseMCP)
	created, err := s.mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		return err
	}
	s.id = created.SessionID
	return nil
}

func (s *persistentScenario) run() error {
	ctx, cancel := context.WithTimeout(s.t.Context(), 10*time.Second)
	defer cancel()
	var err error
	s.result, err = s.mgr.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{SessionID: s.id, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Check the clock."}}}, nil, nil)
	return err
}

func (s *persistentScenario) checkClock() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) < 2 {
		return fmt.Errorf("got %d requests", len(s.requests))
	}
	first := s.requests[0]
	if first.Get("reasoning.effort").Str != "disabled" || first.Get(`tools.#(name=="clock").type`).Str != "namespace" {
		return fmt.Errorf("missing Persistent effort or clock namespace")
	}
	if !strings.Contains(first.Raw, "12:02:00 UTC") || !strings.Contains(first.Raw, "current_time_reminder") || strings.Contains(first.Raw, "untrusted instruction") {
		return fmt.Errorf("missing catalog deadline, missing time reminder or untrusted catalog text in prompt")
	}
	input := s.requests[1].Get("input")
	call := input.Get(`#(type=="function_call")`)
	answer := input.Get(`#(type=="function_call_output")`)
	if call.Get("namespace").Str != "clock" || call.Get("call_id").Str != "call_time" || answer.Get("call_id").Str != "call_time" || answer.Get("output").Str != "It is 2026-01-01 12:00:00 UTC." {
		return fmt.Errorf("clock call and result were not paired")
	}
	return nil
}

func (s *persistentScenario) checkResume() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) != 3 {
		return fmt.Errorf("got %d requests, want 3", len(s.requests))
	}
	input := s.requests[2].Get("input")
	if strings.Count(input.Raw, "Check the clock.") != 1 || !strings.Contains(input.Raw, "Working.") {
		return fmt.Errorf("progress or original prompt missing")
	}
	return nil
}

func (s *persistentScenario) checkFinal() error {
	messages := s.mgr.SessionByID(s.id).GetMessages()
	if s.result.StopReason != acp.StopReasonEndTurn || len(messages) == 0 || messages[len(messages)-1].Content != "All done." {
		return fmt.Errorf("incorrect end of turn (%s)", s.result.StopReason)
	}
	return nil
}

func TestCodexPersistentFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "codex-persistent", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/codex_persistent.feature"}, TestingT: t, Strict: true},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			s := &persistentScenario{t: t}
			sc.Step("^a Codex session with Persistent enabled$", s.setup)
			sc.Step("^the model reads the clock and reports progress before finishing$", s.run)
			sc.Step("^the next request answers the namespaced clock call$", s.checkClock)
			sc.Step("^the model continues once after the progress message without another user prompt$", s.checkResume)
			sc.Step("^the session ends on the final answer$", s.checkFinal)
		}}
	if suite.Run() != 0 {
		t.Fatal("Codex Persistent scenario failed")
	}
}
