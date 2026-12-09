//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws/gitwstest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	replayWritePrompt = "Write the marker."
	replayNextPrompt  = "What did you write?"
	replayMarker      = "original marker"
	replayReplacement = "user changed the marker"
	replayCommentary  = `{"type":"message","id":"msg_commentary","role":"assistant","status":"completed","phase":"commentary","content":[{"type":"output_text","text":"I will write a marker.","annotations":[]}]}`
	replayReasoning1  = `{"type":"reasoning","id":"rs_marker_1","status":"completed","summary":[{"type":"summary_text","text":"Plan the write."}],"encrypted_content":"fixture-opaque-1"}`
	replayReasoning2  = `{"type":"reasoning","id":"rs_marker_2","status":"completed","summary":[],"encrypted_content":"fixture-opaque-2"}`
	replayWriteCall   = `{"type":"function_call","id":"fc_marker","call_id":"call_marker","name":"write","arguments":"{\"path\":\"marker.txt\",\"content\":\"original marker\"}","status":"completed"}`
)

type replayWireRequest struct {
	Instructions string            `json:"instructions"`
	Input        []json.RawMessage `json:"input"`
}

type responsesReplayStand struct {
	cfg       *config.Config
	mgr       *session.Manager
	srv       *Server
	storeRoot string
	sid       string
	worktree  string

	mu       sync.Mutex
	requests []replayWireRequest
}

func newResponsesReplayStand(t *testing.T, worktree bool) *responsesReplayStand {
	t.Helper()
	s := &responsesReplayStand{storeRoot: t.TempDir()}
	backend := httptest.NewServer(http.HandlerFunc(s.serveBackend))
	t.Cleanup(backend.Close)
	on, off, zero := true, false, 0
	const model = "fixture/gpt-5.6"
	s.cfg = &config.Config{
		Paths: config.Paths{Home: t.TempDir(), CWD: t.TempDir()},
		Providers: []config.ProviderConfig{{
			Name: "fixture", Type: "openai", APIBase: backend.URL + "/v1", APIKey: "fixture-key", Proxy: "none",
			UsageLimitsPanel: &off,
		}},
		Models: []config.ModelEntry{{
			Model: model, MaxTokens: 4096, MaxContextTokens: 128000, ReasoningDefault: "high",
			Responses: &config.ResponsesModelOptions{UseAPI: true, DynamicInstructions: &on, LosslessReplay: &on},
		}},
		Agent:      config.Agent{Model: model, MaxTurns: 4, LLMRetryMax: &zero, PromptSuggestions: &off},
		Tools:      config.Tools{PermissionMode: config.PermModeBypass},
		Compaction: config.Compaction{AutoEnabled: &off},
	}
	if worktree {
		s.cfg.Paths.CWD, s.worktree = gitwstest.ProjectWithWorktree(t)
	} else {
		// An unvalidated path outside Git must not add transient user input
		// between the prompt and the replayed provider response.
		s.cfg.Paths.CWD = filepath.Join(s.cfg.Paths.CWD, "local notes")
		if err := os.Mkdir(s.cfg.Paths.CWD, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s.open(t)
	return s
}

func (s *responsesReplayStand) open(t *testing.T) {
	t.Helper()
	log := slog.Default()
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		loop := agent.NewAgent(s.cfg, st, sender, log)
		loop.SetSubagentRuntime(s.mgr)
		loop.SetWorkspaceSwitcher(func(ctx context.Context, dir string) error {
			return s.mgr.SetSessionWorkspaceDuringTurn(ctx, st, dir)
		})
		return loop.Run(ctx, prompt)
	}
	s.mgr = session.NewManager(s.cfg, noopSender{}, runner, log, s.cfg.Paths.CWD, &session.FileStore{Root: s.storeRoot})
	t.Cleanup(s.mgr.CloseMCP)
	s.srv = New(s.cfg, s.mgr, log, s.cfg.Paths.CWD)
	srv := s.srv
	t.Cleanup(func() {
		srv.Drain()
		bgtask.Default().SetDraining(false)
	})
}

func (s *responsesReplayStand) serveBackend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
		http.Error(w, "unexpected provider request: "+r.Method+" "+r.URL.Path, http.StatusBadRequest)
		return
	}
	var req replayWireRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, req)
	step := len(s.requests)
	s.mu.Unlock()

	var output []string
	var text string
	switch step {
	case 1:
		text = "I will write a marker."
		output = []string{replayCommentary, replayReasoning1, replayReasoning2, replayWriteCall}
		if s.worktree != "" {
			args := fmt.Sprintf(`{"path":%q}`, s.worktree)
			output[3] = fmt.Sprintf(`{"type":"function_call","id":"fc_open","call_id":"call_open","name":"worktree_open","arguments":%q,"status":"completed"}`, args)
		}
	case 2, 3, 4, 5:
		text = []string{"The marker is ready.", "The background task finished.", "I wrote the original marker.", "The next task finished."}[step-2]
		output = []string{fmt.Sprintf(`{"type":"message","id":"msg_step_%d","role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":%q,"annotations":[]}]}`, step, text)}
	default:
		http.Error(w, "unexpected extra model request", http.StatusBadRequest)
		return
	}

	var events strings.Builder
	fmt.Fprintf(&events, "data: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"delta\":%q}\n\n", text)
	for i, item := range output {
		if step == 1 && i == 1 {
			events.WriteString("data: {\"type\":\"response.reasoning_summary_text.delta\",\"output_index\":1,\"item_id\":\"rs_marker_1\",\"summary_index\":0,\"delta\":\"Plan the write.\"}\n\n")
		}
		fmt.Fprintf(&events, "data: {\"type\":\"response.output_item.done\",\"output_index\":%d,\"item\":%s}\n\n", i, item)
	}
	fmt.Fprintf(&events, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[%s]}}\n\n", strings.Join(output, ","))
	w.Header().Set("Content-Type", "text/event-stream")
	// The client handles an interrupted write as a stream failure.
	_, _ = io.WriteString(w, events.String())
}

func (s *responsesReplayStand) prompt(ctx context.Context, text, answer string) error {
	metadata := ""
	if s.worktree != "" {
		metadata = fmt.Sprintf(`,"metadata":{"surface":"webui","worktree":%t}`, s.sid == "")
	}
	return s.promptWithMetadata(ctx, text, answer, metadata)
}

func (s *responsesReplayStand) promptWithMetadata(ctx context.Context, text, answer, metadata string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body := fmt.Sprintf(`{"model":"agent","input":%q%s}`, text, metadata)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if s.sid != "" {
		req.Header.Set("X-Coddy-Session-ID", s.sid)
	}
	// Synchronous dispatch waits for the handler to release the turn lock.
	res := httptest.NewRecorder()
	s.srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), answer) {
		return fmt.Errorf("prompt %q: HTTP %d: %s", text, res.Code, res.Body)
	}
	if s.sid == "" {
		s.sid = res.Header().Get("X-Coddy-Session-ID")
		if s.sid == "" {
			return fmt.Errorf("HTTP response did not identify a session")
		}
	}
	return nil
}

func (s *responsesReplayStand) captured(want int) ([]replayWireRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) != want {
		return nil, fmt.Errorf("got %d provider requests, want %d", len(s.requests), want)
	}
	return append([]replayWireRequest(nil), s.requests...), nil
}

func (s *responsesReplayStand) markerPath() string {
	return filepath.Join(s.cfg.Paths.CWD, "marker.txt")
}

func (s *responsesReplayStand) checkMarker(want string) error {
	got, err := os.ReadFile(s.markerPath())
	if err != nil {
		return err
	}
	if string(got) != want {
		return fmt.Errorf("marker = %q, want %q", got, want)
	}
	return nil
}

func checkReplayInputPrefix(want, got []json.RawMessage) error {
	if len(got) < len(want) {
		return fmt.Errorf("input length = %d, shorter than prefix of %d", len(got), len(want))
	}
	for i := range want {
		if !bytes.Equal(want[i], got[i]) {
			return fmt.Errorf("input[%d] changed:\nwant %s\n got %s", i, want[i], got[i])
		}
	}
	return nil
}

func (s *responsesReplayStand) checkContinuation() error {
	if err := s.checkMarker(replayMarker); err != nil {
		return fmt.Errorf("tool did not write the marker: %w", err)
	}
	requests, err := s.captured(2)
	if err != nil {
		return err
	}
	first, next := requests[0], requests[1]
	if len(first.Input) != 2 || !bytes.Contains(first.Input[0], []byte(`"role":"developer"`)) || !bytes.Contains(first.Input[1], []byte(replayWritePrompt)) {
		return fmt.Errorf("first request did not put standing guidance and user text in input (%d items)", len(first.Input))
	}
	for i, req := range requests {
		if !strings.Contains(req.Instructions, "Current UTC time") ||
			!strings.Contains(req.Instructions, "Use `print_tree` with no path") ||
			strings.Contains(req.Instructions, "local notes") {
			return fmt.Errorf("request %d did not put runtime guidance in instructions", i+1)
		}
	}
	if err := checkReplayInputPrefix(first.Input, next.Input); err != nil {
		return err
	}
	tail := next.Input[len(first.Input):]
	if len(tail) != 5 {
		return fmt.Errorf("continuation needs four provider output items and one tool result, got %d: %s", len(tail), tail)
	}
	original := []json.RawMessage{json.RawMessage(replayCommentary), json.RawMessage(replayReasoning1), json.RawMessage(replayReasoning2), json.RawMessage(replayWriteCall)}
	if err := checkReplayInputPrefix(original, tail); err != nil {
		return fmt.Errorf("provider output items were not replayed verbatim: %w", err)
	}
	var result struct {
		Type   string `json:"type"`
		CallID string `json:"call_id"`
		Output string `json:"output"`
	}
	if err := json.Unmarshal(tail[4], &result); err != nil {
		return err
	}
	if result.Type != "function_call_output" || result.CallID != "call_marker" || !strings.Contains(result.Output, "wrote 15 bytes to ") || !strings.Contains(result.Output, "marker.txt") {
		return fmt.Errorf("provider did not receive the real write result: %s", tail[4])
	}
	// A second execution would overwrite this edit with the old marker.
	return os.WriteFile(s.markerPath(), []byte(replayReplacement), 0o600)
}

func (s *responsesReplayStand) wakeAfterReload(t *testing.T) error {
	old := s.mgr.SessionByID(s.sid)
	if old == nil || old.GetPersistedSessionDir() == "" {
		return fmt.Errorf("original session was not persisted")
	}
	s.mgr.ForgetLiveSession(s.sid)
	// A new manager and store avoid reusing live session state or store caches.
	s.open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	handled, err := s.srv.RunBackgroundWake(ctx, agent.Wake{SessionID: s.sid, Tasks: []bgtask.Snapshot{{
		ID: "fixture-task", SessionID: s.sid, Kind: bgtask.KindCommand, Status: bgtask.StatusSucceeded, Label: "fixture task",
	}}})
	if err != nil || !handled {
		return fmt.Errorf("wake after reload: handled=%t, error=%v", handled, err)
	}
	if st := s.mgr.SessionByID(s.sid); st == nil || st == old {
		return fmt.Errorf("wake did not restore the session from disk")
	}
	if s.worktree != "" {
		if got := s.mgr.SessionByID(s.sid).GetCWD(); !session.SameWorkspacePath(got, s.worktree) {
			return fmt.Errorf("restored workspace = %q, want %q", got, s.worktree)
		}
		return nil
	}
	return s.checkMarker(replayReplacement)
}

func (s *responsesReplayStand) checkLaterTurns() error {
	requests, err := s.captured(4)
	if err != nil {
		return err
	}
	for i, want := range []string{"A background task you started has finished.", replayNextPrompt} {
		before, after := requests[i+1].Input, requests[i+2].Input
		if err := checkReplayInputPrefix(before, after); err != nil {
			return fmt.Errorf("request %d: %w", i+3, err)
		}
		added := after[len(before):]
		if len(added) != 2 || !bytes.Contains(added[0], []byte(`"phase":"final_answer"`)) ||
			!bytes.Contains(added[1], []byte(`"role":"user"`)) || !bytes.Contains(added[1], []byte(want)) {
			return fmt.Errorf("request %d did not extend the prefix with the preceding answer and new prompt: %s", i+3, added)
		}
	}
	if s.worktree != "" {
		return nil
	}
	return s.checkMarker(replayReplacement)
}

func (s *responsesReplayStand) checkWorktreeReplay() error {
	requests, err := s.captured(4)
	if err != nil {
		return err
	}
	first, next := requests[0], requests[1]
	if err := checkReplayInputPrefix(first.Input, next.Input); err != nil {
		return err
	}
	if len(first.Input) != 2 || len(next.Input) != 7 {
		return fmt.Errorf("unexpected input lengths before and after worktree_open: %d, %d", len(first.Input), len(next.Input))
	}
	if err := checkReplayInputPrefix([]json.RawMessage{json.RawMessage(replayCommentary), json.RawMessage(replayReasoning1), json.RawMessage(replayReasoning2)}, next.Input[2:]); err != nil {
		return err
	}
	if !bytes.Contains(next.Input[5], []byte(`"name":"worktree_open"`)) || !bytes.Contains(next.Input[6], []byte(`"type":"function_call_output"`)) {
		return fmt.Errorf("missing ordered worktree call and result: %s", next.Input[5:])
	}
	for i, req := range requests {
		cwd := s.worktree
		if i == 0 {
			cwd = s.cfg.Paths.CWD
		}
		cwdJSON, err := json.Marshal(cwd)
		if err != nil {
			return err
		}
		if !strings.Contains(req.Instructions, `"current_directory":`+string(cwdJSON)) ||
			strings.Contains(req.Instructions, "## Working in a git worktree") != (i < 3) ||
			strings.Contains(req.Instructions, "This session is in a linked git worktree") != (i > 0) {
			return fmt.Errorf("request %d lost live worktree context: %q", i+1, req.Instructions)
		}
		if bytes.Contains(req.Input[0], []byte("Working directory:")) || bytes.Contains(req.Input[0], []byte("## Working in a git worktree")) {
			return fmt.Errorf("request %d put mutable workspace guidance in the leading developer message", i+1)
		}
	}
	return s.checkLaterTurns()
}

func (s *responsesReplayStand) installWakeCommands() error {
	wasm, err := os.ReadFile(filepath.Join("..", "..", "internal", "extensions", "testdata", "echo.wasm"))
	if err != nil {
		return err
	}
	const original = `{"content":"hello from wasm","data":{"ok":true}}`
	if !bytes.Contains(wasm, []byte(original)) {
		return fmt.Errorf("command fixture response not found")
	}
	store := extensions.NewStore(s.cfg.Paths.Home)
	for _, cmd := range []struct{ name, response string }{
		{"wake-notice", `{"message":"Extension notice"}`},
		{"wake-prompt", `{"prompt":"Prompt from extension"}`},
	} {
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		manifest := fmt.Sprintf(`{"api":2,"id":%q,"name":%q,"version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"commands":[{"name":%q}]}}`, cmd.name, cmd.name, cmd.name+"-run")
		for name, data := range map[string][]byte{
			"manifest.json": []byte(manifest),
			"backend.wasm":  bytes.Replace(wasm, []byte(original), []byte(cmd.response+strings.Repeat(" ", len(original)-len(cmd.response))), 1),
		} {
			file, err := writer.Create(name)
			if err != nil {
				return err
			}
			if _, err := file.Write(data); err != nil {
				return err
			}
		}
		if err := writer.Close(); err != nil {
			return err
		}
		entry, err := store.Install(archive.Bytes())
		if err != nil {
			return err
		}
		if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *responsesReplayStand) checkWakeCommandProfile(req replayWireRequest, webUI bool) error {
	cwdJSON, err := json.Marshal(s.worktree)
	if err != nil {
		return err
	}
	if len(req.Input) == 0 || bytes.Contains(req.Input[0], []byte("## Answering in the Coddy web UI")) != webUI {
		return fmt.Errorf("leading provider input did not use the expected Web UI profile (%t)", webUI)
	}
	if !strings.Contains(req.Instructions, `"current_directory":`+string(cwdJSON)) ||
		!strings.Contains(req.Instructions, "This session is in a linked git worktree") ||
		strings.Contains(req.Instructions, "## Working in a git worktree") != webUI ||
		bytes.Contains(req.Input[0], []byte("## Working in a git worktree")) {
		return fmt.Errorf("unexpected provider instructions for Web UI profile %t: %q", webUI, req.Instructions)
	}
	return nil
}

func TestHTTPWakeProfileSurvivesExtensionPromptBeforeDispatch(t *testing.T) {
	for _, failure := range []string{"missing credentials", "TLS handshake"} {
		t.Run(failure, func(t *testing.T) {
			s := newResponsesReplayStand(t, false)
			provider := config.ProviderConfig{Name: "before-dispatch", Proxy: "none", UsageLimitsPanel: new(bool)}
			switch failure {
			case "missing credentials":
				t.Setenv("CODEX_HOME", t.TempDir())
				t.Setenv("CODDY_CODEX_BASE_URL", s.cfg.Providers[0].APIBase)
				provider.Type = "codex"
			case "TLS handshake":
				backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					t.Error("an HTTP request passed verification for the untrusted test certificate")
					http.Error(w, "unexpected model request", http.StatusBadRequest)
				}))
				t.Cleanup(backend.Close)
				provider.Type = "openai"
				provider.APIBase = backend.URL + "/v1"
				provider.APIKey = "fixture-key"
			}
			s.cfg.Providers = append(s.cfg.Providers, provider)
			s.cfg.Models = append(s.cfg.Models, config.ModelEntry{Model: "before-dispatch/gpt-5.6", MaxTokens: 4096, MaxContextTokens: 128000})
			if err := s.installWakeCommands(); err != nil {
				t.Fatal(err)
			}
			if err := s.promptWithMetadata(t.Context(), replayWritePrompt, "The marker is ready.", `,"metadata":{"surface":"webui","worktree":true}`); err != nil {
				t.Fatal(err)
			}
			err := s.promptWithMetadata(t.Context(), "/wake-prompt-run", "unused", `,"metadata":{"model":"before-dispatch/gpt-5.6"}`)
			if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
				t.Fatalf("extension should fail before dispatch, got %v", err)
			}
			if _, err := s.captured(2); err != nil {
				t.Fatal(err)
			}
			model := s.cfg.Agent.Model
			if _, err := s.mgr.ApplySessionSettings(t.Context(), s.sid, session.SettingsChange{Model: &model}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.markerPath(), []byte(replayReplacement), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := s.wakeAfterReload(t); err != nil {
				t.Fatal(err)
			}
			want := session.HTTPWakeProfile{WebUI: true, Worktree: true}
			if got := s.mgr.SessionByID(s.sid).HTTPWakeProfile(); got != want {
				t.Fatalf("HTTP wake profile after pre-dispatch failure = %+v, want %+v", got, want)
			}
			requests, err := s.captured(3)
			if err != nil {
				t.Fatal(err)
			}
			if len(requests[2].Input) == 0 || !bytes.Contains(requests[2].Input[0], []byte("## Answering in the Coddy web UI")) {
				t.Fatal("background wake lost the Web UI rendering guidance")
			}
		})
	}
}

// Exact replay in this scenario needs a plain fixture path so the existing
// Git metadata routing does not append an untrusted, request-only input item.
var plainReplayFixturePath = regexp.MustCompile(`^(?:[A-Za-z]:)?[A-Za-z0-9._/-]+$`)

func TestPromptCacheResponsesReplayFeature(t *testing.T) {
	var s *responsesReplayStand
	suite := godog.TestSuite{
		Name: "prompt-cache-responses-replay",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			ctx.Step(`^a Coddy HTTP session backed by a scripted OpenAI Responses model$`, func() { s = newResponsesReplayStand(t, false) })
			ctx.Step(`^a Coddy HTTP session in a repository with an existing worktree$`, func() error {
				if !gitws.GitAvailable() {
					t.Log("worktree replay scenario needs Git")
					return godog.ErrSkip
				}
				s = newResponsesReplayStand(t, true)
				if !plainReplayFixturePath.MatchString(filepath.ToSlash(s.worktree)) || len(s.worktree) > 4096 {
					t.Log("worktree replay scenario needs a plain fixture path; use an alphanumeric TMPDIR")
					return godog.ErrSkip
				}
				return nil
			})
			ctx.Step(`^the user enables Worktree and the agent opens the linked checkout$`, func() error { return s.prompt(t.Context(), "Open the worktree.", "The marker is ready.") })
			ctx.Step(`^the workspace changes without changing the provider input prefix or losing ordered replay$`, func() error { return s.checkWorktreeReplay() })
			ctx.Step(`^the user asks the agent to write a marker$`, func() error { return s.prompt(t.Context(), replayWritePrompt, "The marker is ready.") })
			ctx.Step(`^the tool runs and its continuation replays the original commentary, reasoning and call$`, func() error { return s.checkContinuation() })
			ctx.Step(`^the session is unloaded and a completed background task wakes it$`, func() error { return s.wakeAfterReload(t) })
			ctx.Step(`^the user sends a follow-up$`, func() error { return s.prompt(t.Context(), replayNextPrompt, "I wrote the original marker.") })
			ctx.Step(`^both turns preserve the same provider input prefix without running the tool again$`, func() error { return s.checkLaterTurns() })
			ctx.Step(`^installed extension commands that return a notice and a prompt$`, func() error { return s.installWakeCommands() })
			ctx.Step(`^the neutral HTTP client runs the notice command$`, func() error {
				if err := s.promptWithMetadata(t.Context(), "/wake-notice-run", "Extension notice", ""); err != nil {
					return err
				}
				_, err := s.captured(2)
				return err
			})
			ctx.Step(`^the wake keeps the Web UI profile and Worktree preference$`, func() error {
				requests, err := s.captured(3)
				if err != nil {
					return err
				}
				return s.checkWakeCommandProfile(requests[2], true)
			})
			ctx.Step(`^the neutral HTTP client runs the prompt command$`, func() error {
				return s.promptWithMetadata(t.Context(), "/wake-prompt-run", "I wrote the original marker.", "")
			})
			ctx.Step(`^the prompt command and wake use the neutral profile while staying in the linked checkout$`, func() error {
				requests, err := s.captured(5)
				if err != nil {
					return err
				}
				input := requests[3].Input
				if len(input) == 0 || !bytes.Contains(input[len(input)-1], []byte("Prompt from extension")) {
					return fmt.Errorf("the extension prompt did not reach the provider")
				}
				for _, req := range requests[3:] {
					if err := s.checkWakeCommandProfile(req, false); err != nil {
						return err
					}
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/prompt_cache_responses_replay.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("Responses replay scenario failed")
	}
}
