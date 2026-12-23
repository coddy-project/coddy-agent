package agent

// Harness for features/prompt_cache_openai_responses_key.feature: what an
// OpenAI Responses model receives as prompt_cache_key on ordinary turns. The
// suite is named TestPromptCache*, so `make test-cache` runs it.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const openAIResponsesKeyCompleted = `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","id":"msg_fixture","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}]}}` + "\n\n"

type responsesKeyState struct {
	t       *testing.T
	mu      sync.Mutex
	server  *httptest.Server
	mgr     *session.Manager
	cfg     *config.Config
	cwd     string
	keys    []string
	session string
}

func (s *responsesKeyState) close() {
	if s.mgr != nil {
		s.mgr.CloseMCP()
		s.mgr = nil
	}
	if s.server != nil {
		s.server.Close()
		s.server = nil
	}
}

func (s *responsesKeyState) captured() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.keys...)
}

func (s *responsesKeyState) start() error {
	s.close()
	s.mu.Lock()
	s.keys = nil
	s.mu.Unlock()
	s.session = ""
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		var body struct {
			PromptCacheKey string `json:"prompt_cache_key"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.keys = append(s.keys, body.PromptCacheKey)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, openAIResponsesKeyCompleted)
	}))
	home, cwd := s.t.TempDir(), s.t.TempDir()
	off, zero := false, 0
	model := "fixture/fixture"
	cfg := &config.Config{
		Paths:      config.Paths{Home: home, CWD: cwd},
		Providers:  []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: s.server.URL + "/v1", APIKey: "fixture-key", Proxy: "none"}},
		Models:     []config.ModelEntry{{Model: model, MaxTokens: 1024, MaxContextTokens: 128000, Responses: &config.ResponsesModelOptions{UseAPI: true}}},
		Agent:      config.Agent{Model: model, MaxTurns: 4, LLMRetryMax: &zero},
		Tools:      config.Tools{PermissionMode: config.PermModeBypass},
		Compaction: config.Compaction{AutoEnabled: &off},
	}
	cfg.Agent.ApplyDefaults()
	cfg.Prompts.ApplyDefaults()
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		return NewAgent(cfg, st, sender, nil).Run(ctx, prompt)
	}
	s.mgr, s.cfg, s.cwd = session.NewManager(cfg, resumePermissionSender{}, runner, slog.Default(), cwd, nil), cfg, cwd
	return nil
}

func (s *responsesKeyState) newSession() (string, error) {
	created, err := s.mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: s.cwd})
	if err != nil {
		return "", err
	}
	return created.SessionID, nil
}

func (s *responsesKeyState) send(sessionID, text string) error {
	_, err := s.mgr.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: sessionID,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
	}, nil, nil)
	return err
}

func (s *responsesKeyState) initialize(sc *godog.ScenarioContext) {
	sc.Step(`^an OpenAI Responses model behind a local server$`, s.start)
	sc.Step(`^one session sends two turns$`, func() error {
		id, err := s.newSession()
		if err != nil {
			return err
		}
		s.session = id
		if err := s.send(id, "first turn"); err != nil {
			return err
		}
		return s.send(id, "second turn")
	})
	sc.Step(`^two sessions send a turn each$`, func() error {
		first, err := s.newSession()
		if err != nil {
			return err
		}
		if err := s.send(first, "first session"); err != nil {
			return err
		}
		second, err := s.newSession()
		if err != nil {
			return err
		}
		return s.send(second, "second session")
	})
	sc.Step(`^the requests carry the same prompt cache key$`, func() error {
		keys := s.captured()
		if len(keys) != 2 || keys[0] == "" || keys[1] == "" {
			return fmt.Errorf("want two non-empty prompt cache keys, got %q", keys)
		}
		if keys[0] != keys[1] {
			return fmt.Errorf("one session sent different prompt cache keys: %q vs %q", keys[0], keys[1])
		}
		return nil
	})
	sc.Step(`^the prompt cache key differs from the session id$`, func() error {
		keys := s.captured()
		if len(keys) == 0 || keys[0] == s.session {
			return fmt.Errorf("prompt cache key %q is the raw session id %q", keys, s.session)
		}
		return nil
	})
	sc.Step(`^the requests carry different prompt cache keys$`, func() error {
		keys := s.captured()
		if len(keys) != 2 || keys[0] == "" || keys[1] == "" {
			return fmt.Errorf("want two non-empty prompt cache keys, got %q", keys)
		}
		if keys[0] == keys[1] {
			return fmt.Errorf("two sessions sent the same prompt cache key %q", keys[0])
		}
		return nil
	})
}

func TestPromptCacheOpenAIResponsesKeyFeature(t *testing.T) {
	s := &responsesKeyState{t: t}
	t.Cleanup(s.close)
	suite := godog.TestSuite{
		Name:                "prompt-cache-openai-responses-key",
		ScenarioInitializer: s.initialize,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/prompt_cache_openai_responses_key.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("prompt-cache-openai-responses-key feature failed")
	}
}

func TestPromptCacheOpenAIResponsesCompactionSessionID(t *testing.T) {
	s := &pccState{}
	t.Cleanup(s.close)
	if err := s.build("", func(cfg *config.Config) {
		for i := range cfg.Models {
			cfg.Models[i].Responses = &config.ResponsesModelOptions{UseAPI: true}
		}
	}); err != nil {
		t.Fatal(err)
	}
	var builds []llm.ProviderInput
	s.ag.providerFactory = func(in llm.ProviderInput) (llm.Provider, error) {
		builds = append(builds, in)
		return s.provider, nil
	}
	if err := s.worksThroughAFewTurns(); err != nil {
		t.Fatal(err)
	}
	turn := builds[len(builds)-1]
	if turn.Type != "openai" || !turn.Responses.UseAPI || turn.SessionID != s.st.GetID() || turn.SessionID == "" {
		t.Fatalf("unexpected turn identity: type=%q use_api=%v id=%q", turn.Type, turn.Responses.UseAPI, turn.SessionID)
	}
	builds = nil
	if err := s.operatorCompacts(); err != nil {
		t.Fatal(err)
	}
	if err := s.foldRepeatsTheTurn(1); err != nil {
		t.Fatal(err)
	}
	// The flattened candidate is built first without conversation identity, and
	// the fold that repeats the turn's prefix keeps the turn's id and key.
	if len(builds) != 2 || builds[0].SessionID != "" || builds[1].SessionID != turn.SessionID {
		t.Errorf("want a standalone candidate then a cached fold using %q; got %d builds", turn.SessionID, len(builds))
		for i, in := range builds {
			t.Logf("build %d: type=%q use_api=%v id=%q", i, in.Type, in.Responses.UseAPI, in.SessionID)
		}
	}
}
