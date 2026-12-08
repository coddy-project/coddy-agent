//go:build http

package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/external/browser"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// surfacePromptStand is a server whose runner records the surface block each
// turn ran with, the way the agent reads it into the system prompt.
type surfacePromptStand struct {
	ts      *httptest.Server
	srv     *Server
	mu      sync.Mutex
	turns   []surfacePromptObservation
	lastSid string
	mgr     *session.Manager
}

type surfacePromptObservation struct {
	block, context, lang, permission string
	tab                              int
	imageGeneration                  bool
}

func newSurfacePromptStand(t *testing.T) *surfacePromptStand {
	t.Helper()
	stand := &surfacePromptStand{}
	runner := func(ctx context.Context, st *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		stand.mu.Lock()
		stand.turns = append(stand.turns, surfacePromptObservation{
			block: st.GetSurfaceSystemPrompt(), context: st.GetSurfaceTurnContext(),
			lang: st.GetTurnLang(), permission: st.EffectivePermissionMode(),
			tab:             browser.PanelTabForTurn(ctx, st.GetPersistedSessionDir(), "browser-wake-test"),
			imageGeneration: st.GetTurnImageGeneration(),
		})
		stand.lastSid = st.ID
		stand.mu.Unlock()
		st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "stub"})
		return string(acp.StopReasonEndTurn), nil
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: t.TempDir(), CWD: t.TempDir()},
		Models:    []config.ModelEntry{{Model: "openai/gpt-4o", MaxTokens: 100, Temperature: 0.2, ImageGeneration: true}},
		Agent:     config.Agent{Model: "openai/gpt-4o"},
		Browser:   config.BrowserConfig{Enable: true, Token: "test-browser-key"},
		Tools:     config.Tools{PermissionMode: config.PermModeAsk},
		Providers: []config.ProviderConfig{{Name: "openai", Type: "openai", UsageLimitsPanel: new(bool)}},
	}
	stand.mgr = session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), &session.FileStore{Root: t.TempDir()})
	stand.srv = New(cfg, stand.mgr, slog.Default(), cfg.Paths.CWD)
	t.Cleanup(func() {
		stand.srv.Drain()
		bgtask.Default().SetDraining(false)
	})
	stand.ts = httptest.NewServer(stand.srv.Handler())
	t.Cleanup(stand.ts.Close)
	return stand
}

func (s *surfacePromptStand) post(path, body string) error {
	return s.postForSession("", path, body)
}

func (s *surfacePromptStand) postForSession(sid, path, body string) error {
	return s.requestForSession(sid, http.MethodPost, path, body)
}

func (s *surfacePromptStand) requestForSession(sid, method, path, body string) error {
	req, err := http.NewRequest(method, s.ts.URL+path, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if sid != "" {
		req.Header.Set("X-Coddy-Session-ID", sid)
	}
	res, err := s.ts.Client().Do(req)
	if err != nil {
		return err
	}
	b, err := ioReadAllClose(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d %s", path, res.StatusCode, b)
	}
	return nil
}

func (s *surfacePromptStand) lastBlock() string { return s.lastTurn().block }

func (s *surfacePromptStand) lastTurn() surfacePromptObservation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.turns) == 0 {
		return surfacePromptObservation{block: "\x00no turn ran"}
	}
	return s.turns[len(s.turns)-1]
}

func TestWebUISurfacePromptFeature(t *testing.T) {
	if !gitws.GitAvailable() {
		t.Skip("git binary is required for the worktree scenario")
	}
	var stand *surfacePromptStand
	suite := godog.TestSuite{
		Name: "web-ui-surface-prompt",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			ctx.Step(`^a Coddy HTTP server with a recording agent$`, func() { stand = newSurfacePromptStand(t) })
			ctx.Step(`^the web UI sends "([^"]+)" to /v1/responses$`, func(text string) error {
				return stand.post("/v1/responses", fmt.Sprintf(`{"model":"agent","input":%q,"stream":false,"metadata":{"surface":"webui"}}`, text))
			})
			ctx.Step(`^the session runs in a Git repository$`, func() error { return bddGit(stand.srv.defaultCWD, "init", "-b", "main") })
			ctx.Step(`^the web UI sends "([^"]+)" with worktree enabled to /v1/responses$`, func(text string) error {
				return stand.post("/v1/responses", fmt.Sprintf(`{"model":"agent","input":%q,"stream":false,"metadata":{"surface":"webui","worktree":true}}`, text))
			})
			ctx.Step(`^the turn's system prompt includes "([^"]+)"$`, func(want string) error {
				if !strings.Contains(stand.lastBlock(), want) {
					return fmt.Errorf("surface block %q lacks %q", stand.lastBlock(), want)
				}
				return nil
			})
			ctx.Step(`^the block names mermaid fences and LaTeX formulas$`, func() error {
				b := stand.lastBlock()
				for _, want := range []string{"`mermaid`", "`svg`", "LaTeX", "`$...$`"} {
					if !strings.Contains(b, want) {
						return fmt.Errorf("surface block lacks %s", want)
					}
				}
				return nil
			})
			ctx.Step(`^the rendered block is cleared after the turn$`, func() error {
				st := stand.mgr.SessionByID(stand.lastSid)
				if st == nil {
					return fmt.Errorf("session %s not found", stand.lastSid)
				}
				if got := st.GetSurfaceSystemPrompt(); got != "" {
					return fmt.Errorf("the block outlived the turn: %q", got)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/web_ui_surface_prompt.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("web UI surface prompt scenarios failed")
	}
}

// Only the web UI asks for the block: an API client, the remote console and a
// metadata value nobody knows keep the plain prompt, on both chat routes.
func TestSurfacePromptOnlyForTheWebUI(t *testing.T) {
	stand := newSurfacePromptStand(t)
	cases := []struct {
		name, path, body string
		want             bool
	}{
		{"responses without metadata", "/v1/responses", `{"model":"agent","input":"hi","stream":false}`, false},
		{"responses with another surface", "/v1/responses", `{"model":"agent","input":"hi","stream":false,"metadata":{"surface":"console"}}`, false},
		{"responses with a non-string surface", "/v1/responses", `{"model":"agent","input":"hi","stream":false,"metadata":{"surface":1}}`, false},
		{"responses from the web UI, any case", "/v1/responses", `{"model":"agent","input":"hi","stream":false,"metadata":{"surface":"WebUI"}}`, true},
		{"chat completions without metadata", "/v1/chat/completions", `{"model":"agent","messages":[{"role":"user","content":"hi"}]}`, false},
		{"chat completions from the web UI", "/v1/chat/completions", `{"model":"agent","messages":[{"role":"user","content":"hi"}],"metadata":{"surface":"webui"}}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := stand.post(c.path, c.body); err != nil {
				t.Fatal(err)
			}
			got := stand.lastBlock() == webUISurfacePrompt
			if got != c.want {
				t.Fatalf("surface block = %q, want web UI block: %v", stand.lastBlock(), c.want)
			}
		})
	}
}

func (s *surfacePromptStand) checkWake(t *testing.T, sid, want string) surfacePromptObservation {
	t.Helper()
	s.mu.Lock()
	before := len(s.turns)
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var handled bool
	var err error
	for {
		handled, err = s.srv.RunBackgroundWake(ctx, agent.Wake{SessionID: sid})
		if !errors.Is(err, session.ErrSessionTurnBusy) || ctx.Err() != nil {
			break
		}
		// The remote console can read [DONE] before the handler unlocks.
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Millisecond):
		}
	}
	if !handled || err != nil {
		t.Fatalf("wake for %s: handled %t, error %v", sid, handled, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.turns) != before+1 {
		t.Fatalf("wake ran %d turns, want 1", len(s.turns)-before)
	}
	got := s.turns[before]
	if got.block != want {
		t.Fatalf("wake surface block = %q, want %q", got.block, want)
	}
	return got
}

func TestHTTPWakeProfileFollowsTheLastAgentClient(t *testing.T) {
	s := newSurfacePromptStand(t)
	sid := session.NewSessionID()
	post := func(path, body string) {
		t.Helper()
		if err := s.postForSession(sid, path, body); err != nil {
			t.Fatal(err)
		}
	}
	const responses = "/v1/responses"
	const completions = "/v1/chat/completions"
	post(responses, `{"model":"agent","input":"web turn","metadata":{"surface":"webui"}}`)
	s.checkWake(t, sid, webUISurfacePrompt)
	s.checkWake(t, sid, webUISurfacePrompt)

	// A settings-only request and a rejected profile request did not run.
	post(responses, `{"model":"agent","input":"/agent"}`)
	if err := s.postForSession(sid, responses, `{"model":"agent","input":"rejected","metadata":{"model":"no-such-model"}}`); err == nil {
		t.Fatal("request with an unknown model succeeded")
	}
	s.checkWake(t, sid, webUISurfacePrompt)
	post(completions, `{"model":"agent","messages":[{"role":"user","content":"API turn"}]}`)
	s.checkWake(t, sid, "")
	post(completions, `{"model":"agent","messages":[{"role":"user","content":"web turn"}],"metadata":{"surface":"webui"}}`)
	s.checkWake(t, sid, webUISurfacePrompt)

	client, err := remote.NewHandler(remote.Options{BaseURL: s.ts.URL, HTTPClient: s.ts.Client()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	if _, err := client.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: sid, Prompt: []acp.ContentBlock{{Type: "text", Text: "remote console turn"}},
	}, noopSender{}, &session.PromptRunOpts{Lang: "ru"}); err != nil {
		t.Fatal(err)
	}
	s.checkWake(t, sid, "")
	post(responses, `{"model":"agent","input":"back in the web UI","metadata":{"surface":"webui"}}`)
	s.checkWake(t, sid, webUISurfacePrompt)
}

func TestHTTPWakeProfileIgnoresGoalNoticesAndLocalTurns(t *testing.T) {
	s := newSurfacePromptStand(t)
	sid := session.NewSessionID()
	const path = "/v1/responses"
	if err := s.postForSession(sid, path, `{"model":"agent","input":"web turn","metadata":{"surface":"webui"}}`); err != nil {
		t.Fatal(err)
	}
	if err := s.postForSession(sid, path, `{"model":"agent","input":"/goal"}`); err != nil {
		t.Fatal(err)
	}
	s.checkWake(t, sid, webUISurfacePrompt)
	if _, err := s.mgr.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: sid, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "local turn"}},
	}, noopSender{}, &session.PromptRunOpts{SurfaceSystemPrompt: "local surface only"}); err != nil {
		t.Fatal(err)
	}
	if got := s.lastBlock(); got != "local surface only" {
		t.Fatalf("local surface block = %q", got)
	}
	s.checkWake(t, sid, webUISurfacePrompt)
}

func TestHTTPWakeProfileAfterDirectRunPlan(t *testing.T) {
	s := newSurfacePromptStand(t)
	sid := session.NewSessionID()
	if err := s.postForSession(sid, "/v1/responses", `{"model":"agent","input":"web turn","metadata":{"surface":"webui"}}`); err != nil {
		t.Fatal(err)
	}
	planPath := "/coddy/sessions/" + sid + "/plans/run-me"
	runPlan := func() error { return s.requestForSession(sid, http.MethodPatch, planPath, `{"runPlan":true}`) }
	if err := runPlan(); err == nil {
		t.Fatal("running a missing plan succeeded")
	}
	s.checkWake(t, sid, webUISurfacePrompt)
	dir := s.mgr.SessionByID(sid).GetPersistedSessionDir()
	if _, err := plans.Write(dir, "run-me", plans.DefaultContent("run-me", "Run me")); err != nil {
		t.Fatal(err)
	}
	if err := runPlan(); err != nil {
		t.Fatal(err)
	}
	if got := s.lastBlock(); got != "" {
		t.Fatalf("direct plan run block = %q, want neutral", got)
	}
	s.checkWake(t, sid, "")
}

func TestHTTPWorktreeProfileRecognizesLinkedCheckoutWithoutGitBinary(t *testing.T) {
	if !gitws.GitAvailable() {
		t.Skip("git binary is required to build the fixture")
	}
	main, linked := t.TempDir(), filepath.Join(t.TempDir(), "linked")
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Coddy", "-c", "user.email=coddy@test", "commit", "--allow-empty", "-m", "initial"}, {"worktree", "add", "-b", "feature", linked}} {
		if err := bddGit(main, args...); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	profile := session.HTTPWakeProfile{WebUI: true, Worktree: true}
	if got := httpSurfacePrompt(profile, linked); !strings.Contains(got, webUIWorktreePrompt) {
		t.Fatal("existing linked checkout lost Worktree instructions without the Git binary")
	}
	if got := httpSurfacePrompt(profile, main); got != webUISurfacePrompt {
		t.Fatal("main checkout got Worktree instructions without a way to open one")
	}
}

func TestHTTPWakeProfileRestoredWithoutTurnOptions(t *testing.T) {
	s := newSurfacePromptStand(t)
	sid := session.NewSessionID()
	const response = `{"model":"agent","input":"/permissions bypass --once\ndraw this","metadata":{"surface":"webui","lang":"ru","image_generation":true,"browser":{"browser_id":"browser-wake-test","tab_id":41,"url":"https://example.test/one-turn","title":"only-this-turn"}}}`
	if err := s.postForSession(sid, "/v1/responses", response); err != nil {
		t.Fatal(err)
	}
	if got := s.lastTurn(); !strings.Contains(got.block, "## Coddy for Browser") || !strings.Contains(got.context, "only-this-turn") || !got.imageGeneration || got.lang != "ru" || got.tab != 41 || got.permission != config.PermModeBypass {
		t.Fatalf("user turn lost its panel or turn options: %+v", got)
	}
	st := s.mgr.SessionByID(sid)
	extraRoot := t.TempDir()
	st.SetAdditionalDirectories([]string{extraRoot})
	dir := st.GetPersistedSessionDir()
	meta, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"only-this-turn", "browser-wake-test", "one-turn", "Answering in the Coddy web UI", "image_generation"} {
		if strings.Contains(string(meta), forbidden) {
			t.Fatalf("session metadata retained %q", forbidden)
		}
	}
	// Simulate an interrupted panel turn that left its tab sidecar on disk.
	if _, err := browser.PreparePanelTurn(dir, browser.PanelTab{BrowserID: "browser-wake-test", TabID: 41}); err != nil {
		t.Fatal(err)
	}
	s.mgr.ForgetLiveSession(sid)
	got := s.checkWake(t, sid, webUISurfacePrompt)
	if got.context != "" || got.lang == "ru" || got.imageGeneration || got.tab != 0 || got.permission != config.PermModeAsk {
		t.Fatalf("restored wake used turn-only options or changed permissions: %+v", got)
	}

	if tab := browser.PanelTabOf(dir, "browser-wake-test"); tab != 41 {
		t.Fatalf("wake removed the sidecar: tab = %d, want 41", tab)
	}

	if roots := s.mgr.SessionByID(sid).GetAdditionalDirectories(); len(roots) != 1 || !session.SameWorkspacePath(roots[0], extraRoot) {
		t.Fatalf("restored wake changed extra workspace roots: %v", roots)
	}

	// An older bundle has an origin and a transcript but no profile. Neither
	// is evidence that the Web UI was the last HTTP client to run a turn.
	legacy, err := s.mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: s.srv.defaultCWD})
	if err != nil {
		t.Fatal(err)
	}
	st = s.mgr.SessionByID(legacy.SessionID)
	st.SetOrigin("webui")
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "legacy turn"})
	s.mgr.ForgetLiveSession(legacy.SessionID)
	s.checkWake(t, legacy.SessionID, "")
}

func TestHTTPWakeWorktreeProfileUsesCurrentWorkspace(t *testing.T) {
	if !gitws.GitAvailable() {
		t.Skip("git binary is required for the worktree test")
	}
	s := newSurfacePromptStand(t)
	cwd := s.srv.defaultCWD
	if err := bddGit(cwd, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	sid := session.NewSessionID()
	webTurn := func(worktree bool) {
		t.Helper()
		body := fmt.Sprintf(`{"model":"agent","input":"web turn","metadata":{"surface":"webui","worktree":%t}}`, worktree)
		if err := s.postForSession(sid, "/v1/responses", body); err != nil {
			t.Fatal(err)
		}
	}
	const withWorktree = webUISurfacePrompt + "\n\n" + webUIWorktreePrompt
	webTurn(true)
	s.mgr.ForgetLiveSession(sid)
	s.checkWake(t, sid, withWorktree)
	if err := s.mgr.SetSessionWorkspace(context.Background(), s.mgr.SessionByID(sid), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s.checkWake(t, sid, webUISurfacePrompt)
	if err := s.mgr.SetSessionWorkspace(context.Background(), s.mgr.SessionByID(sid), cwd); err != nil {
		t.Fatal(err)
	}
	s.checkWake(t, sid, withWorktree)
	webTurn(false)
	s.checkWake(t, sid, webUISurfacePrompt)
}
