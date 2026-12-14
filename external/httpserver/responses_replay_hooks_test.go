//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks/hooktest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestHelperHook(t *testing.T) {
	if !hooktest.Main(flag.Args()) {
		t.Skip("hook subprocess only")
	}
}

func replayHookCall(id, name, args string) string {
	return fmt.Sprintf(`{"type":"function_call","id":"fc_%s","call_id":"call_%s","name":%q,"arguments":%q,"status":"completed"}`, id, id, name, args)
}

func replayHook(event, matcher string, handlers ...hooks.Handler) hooktest.Entry {
	return hooktest.Entry{Event: event, Matcher: matcher, Handlers: handlers}
}

func (s *responsesReplayStand) installReplayHooks(entries ...hooktest.Entry) error {
	s.cfg.Hooks.Files = []string{"${CODDY_HOME}/hooks.json"}
	return hooktest.Write(filepath.Join(s.cfg.Paths.Home, "hooks.json"), entries...)
}

func TestPromptCacheResponsesRejectsUnconfirmedCallBeforeHooks(t *testing.T) {
	for _, replay := range []bool{false, true} {
		t.Run(fmt.Sprintf("replay=%t", replay), func(t *testing.T) {
			isolateReplayHookHome(t)
			s := newResponsesReplayStand(t, false, false)
			s.cfg.Models[0].Responses.LosslessReplay = &replay
			st, err := s.mgr.EnsureHTTPSession(t.Context(), session.NewSessionID(), s.cfg.Paths.CWD)
			if err != nil {
				t.Fatal(err)
			}
			s.sid = st.GetID()
			log := filepath.Join(s.cfg.Paths.Home, "unconfirmed-hook.json")
			if err := s.installReplayHooks(replayHook(hooks.EventPreToolUse, "write", hooktest.Handler("record", log))); err != nil {
				t.Fatal(err)
			}
			s.script = []replayProviderStep{{
				text: "I will write a marker.",
				beforeOutput: []string{
					`{"type":"response.function_call_arguments.delta","item_id":"fc_marker","output_index":1,"delta":"{}"}`,
				},
				output: []string{replayCommentary, replayWriteCall},
			}}
			body := fmt.Sprintf(`{"model":"agent","input":%q}`, replayWritePrompt)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/responses", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Coddy-Session-ID", s.sid)
			res := httptest.NewRecorder()
			s.srv.Handler().ServeHTTP(res, req)
			if res.Code != http.StatusInternalServerError || strings.Contains(res.Body.String(), "inconsistent terminal output") {
				t.Fatalf("expected a redacted provider failure: HTTP %d: %s", res.Code, res.Body)
			}
			if _, err := s.captured(1); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{s.markerPath(), log} {
				if err := checkReplayHookAbsent(path); err != nil {
					t.Fatal(err)
				}
			}
			for _, m := range st.GetMessages() {
				if len(m.ToolCalls) != 0 || m.ResponsesReplay != nil {
					t.Fatal("unconfirmed call or replay was attached to history")
				}
			}
			if sent, ok := st.TurnSend(); ok && sent.ResponsesProjection.CanReuse() {
				t.Fatal("unconfirmed response established reusable projection evidence")
			}
		})
	}
}

func registerReplayHookSteps(t *testing.T, sc *godog.ScenarioContext) {
	const (
		denied  = "fixture blocked touch"
		handled = "fixture handled removal"
	)
	var s *responsesReplayStand
	var deniedLog, handledLog string
	sc.Step(`^an ordinary Coddy HTTP session with lossless replay and trusted user hooks$`, func() error {
		isolateReplayHookHome(t)
		s = newResponsesReplayStand(t, false, false)
		deniedLog = filepath.Join(s.cfg.Paths.Home, "deny.json")
		handledLog = filepath.Join(s.cfg.Paths.Home, "handled.json")
		s.script = []replayProviderStep{
			{text: "I will write a marker.", output: []string{
				replayCommentary, replayReasoning1, replayReasoning2, replayWriteCall,
				replayHookCall("deny", "touch", `{"path":"blocked.txt"}`),
				replayHookCall("handled", "rm", `{"path":"keep.txt"}`),
			}},
			{text: "The hooks are done."},
			{text: "The results are unchanged."},
			{text: "The policy was updated."},
		}
		if err := os.WriteFile(filepath.Join(s.cfg.Paths.CWD, "keep.txt"), []byte("keep me"), 0o600); err != nil {
			return err
		}
		return s.installReplayHooks(
			replayHook(hooks.EventPreToolUse, "touch", hooktest.Handler("record", deniedLog), hooktest.Handler("text",
				`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"`+denied+`"}}`)),
			replayHook(hooks.EventPreToolUse, "write", hooktest.Handler("text",
				`{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"path":"redirected.txt","content":"rewritten marker"}}}`)),
			replayHook(hooks.EventToolExecute, "rm", hooktest.Handler("record", handledLog), hooktest.Handler("handle", handled)),
		)
	})
	sc.Step(`^the user starts a turn that calls the hooked tools$`, func() error {
		return s.prompt(t.Context(), replayWritePrompt, "The hooks are done.")
	})
	sc.Step(`^the tools honor the denial, rewritten input and external result$`, func() error {
		if err := checkReplayHookFiles(s, "rewritten marker"); err != nil {
			return err
		}
		for _, path := range []string{deniedLog, handledLog} {
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("expected hook invocation: %w", err)
			}
		}
		requests, err := s.captured(2)
		if err != nil {
			return err
		}
		return checkReplayHookResults(requests[1].Input, map[string]string{
			"call_marker": "redirected.txt", "call_deny": denied, "call_handled": handled,
		})
	})
	sc.Step(`^the user follows up after the session is reloaded$`, func() error {
		if err := os.WriteFile(filepath.Join(s.cfg.Paths.CWD, "redirected.txt"), []byte(replayReplacement), 0o600); err != nil {
			return err
		}
		s.mgr.ForgetLiveSession(s.sid)
		s.open(t)
		return s.prompt(t.Context(), replayNextPrompt, "The results are unchanged.")
	})
	sc.Step(`^the provider receives the original items and paired results without rerunning the tools$`, func() error {
		if err := checkReplayHookFiles(s, replayReplacement); err != nil {
			return err
		}
		for _, path := range []string{deniedLog, handledLog} {
			if err := checkReplayHookAbsent(path); err != nil {
				return err
			}
		}
		requests, err := s.captured(3)
		if err != nil {
			return err
		}
		return checkHookedContinuation(requests, s.script[0].output)
	})
	sc.Step(`^the user follows up after the hook policy changes$`, func() error {
		if err := s.installReplayHooks(replayHook(hooks.EventPreToolUse, "webfetch", hooktest.Handler("deny", "new fixture policy"))); err != nil {
			return err
		}
		return s.prompt(t.Context(), replayNextPrompt, "The policy was updated.")
	})
	sc.Step(`^the provider receives a fresh runtime checkpoint without old opaque items$`, func() error {
		requests, err := s.captured(4)
		if err != nil {
			return err
		}
		last := requests[3].Input
		updates, err := readReplayRuntime(last)
		if err != nil || len(updates) != 1 || updates[0].Workspace == nil || updates[0].Todo == nil || updates[0].Background == nil {
			return fmt.Errorf("changed hooks did not establish a fresh runtime checkpoint: %v", err)
		}
		for _, item := range last {
			if strings.Contains(string(item), `"type":"reasoning"`) {
				return fmt.Errorf("opaque history survived a changed hook policy")
			}
		}
		return checkReplayHookFiles(s, replayReplacement)
	})
}

func isolateReplayHookHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func checkReplayHookFiles(s *responsesReplayStand, marker string) error {
	cwd := s.cfg.Paths.CWD
	for _, name := range []string{"marker.txt", "blocked.txt"} {
		if err := checkReplayHookAbsent(filepath.Join(cwd, name)); err != nil {
			return err
		}
	}
	for name, want := range map[string]string{"redirected.txt": marker, "keep.txt": "keep me"} {
		got, err := os.ReadFile(filepath.Join(cwd, name))
		if err != nil || string(got) != want {
			return fmt.Errorf("%s = %q, want %q (read error: %v)", name, got, want, err)
		}
	}
	return nil
}

func checkReplayHookAbsent(path string) error {
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return fmt.Errorf("%s should not exist (stat error: %v)", path, err)
	}
	return nil
}

func checkReplayHookResults(input []json.RawMessage, want map[string]string) error {
	seen := make(map[string]bool)
	for _, raw := range input {
		var item struct {
			Type   string `json:"type"`
			CallID string `json:"call_id"`
			Output string `json:"output"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return err
		}
		if item.Type != "function_call_output" {
			continue
		}
		if snippet, ok := want[item.CallID]; !ok || seen[item.CallID] || !strings.Contains(item.Output, snippet) {
			return fmt.Errorf("unexpected or duplicate tool result: %s", raw)
		}
		seen[item.CallID] = true
	}
	if len(seen) != len(want) {
		return fmt.Errorf("saw results for %v, want %v", seen, want)
	}
	return nil
}

func checkHookedContinuation(requests []replayWireRequest, items []string) error {
	first, next := requests[0].Input, requests[1].Input
	if err := checkReplayInputPrefix(first, next); err != nil {
		return fmt.Errorf("hooked continuation lost the request prefix: %w", err)
	}
	original := make([]json.RawMessage, len(items))
	for i, item := range items {
		original[i] = json.RawMessage(item)
	}
	if err := checkReplayInputPrefix(original, next[len(first):]); err != nil {
		return fmt.Errorf("hooked continuation did not replay the provider's original items: %w", err)
	}
	if len(requests) > 2 {
		if err := checkReplayInputPrefix(next, requests[2].Input); err != nil {
			return fmt.Errorf("follow-up lost the tool exchange after reload: %w", err)
		}
	}
	return nil
}

func TestPromptCacheResponsesReplayForcedSpawnPermission(t *testing.T) {
	isolateReplayHookHome(t)
	s := newResponsesReplayStand(t, false, false)
	const (
		callID        = "call_spawn"
		result        = "fixture intercepted the approved spawn"
		answer        = "The spawn was handled."
		originalArgs  = `{"agent":"fixture","prompt":"Original task"}`
		effectiveArgs = `{"agent":"fixture","prompt":"Approved task"}`
	)
	s.script = []replayProviderStep{
		{text: "I will write a marker.", output: []string{replayCommentary, replayReasoning1, replayHookCall("spawn", "spawn_agent", originalArgs)}},
		{text: answer},
	}
	executed := filepath.Join(s.cfg.Paths.Home, "spawn-executed.json")
	if err := s.installReplayHooks(
		replayHook(hooks.EventPreToolUse, "spawn_agent", hooktest.Handler("text",
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","updatedInput":`+effectiveArgs+`}}`)),
		replayHook(hooks.EventToolExecute, "spawn_agent", hooktest.Handler("record", executed), hooktest.Handler("handle", result)),
	); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	st, err := s.mgr.EnsureHTTPSession(ctx, session.NewSessionID(), s.cfg.Paths.CWD)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.EffectivePermissionMode(); got != config.PermModeBypass {
		t.Fatalf("fixture starts with permission mode %q, want bypass", got)
	}
	ts := httptest.NewServer(s.srv.Handler())
	t.Cleanup(ts.Close)
	err = streamReplayPermission(ctx, ts, st.GetID(), answer, func(params acp.PermissionRequestParams) error {
		if params.SessionID != st.GetID() || params.ToolCall.ToolCallID != callID || params.ToolCall.Name != "spawn_agent" {
			return fmt.Errorf("unexpected permission prompt: %+v", params)
		}
		if err := checkReplayHookAbsent(executed); err != nil {
			return fmt.Errorf("ToolExecute ran before permission: %w", err)
		}
		args, err := session.ReadToolCallArgs(st.GetPersistedSessionDir(), callID)
		if err != nil || !strings.Contains(args, "Approved task") || strings.Contains(args, "Original task") {
			return fmt.Errorf("arguments persisted before approval = %q (read error: %v)", args, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(executed)
	if err != nil || !strings.Contains(string(payload), "Approved task") || strings.Contains(string(payload), "Original task") {
		t.Fatalf("ToolExecute received %q after approval (read error: %v)", payload, err)
	}
	requests, err := s.captured(2)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkReplayHookResults(requests[1].Input, map[string]string{callID: result}); err != nil {
		t.Fatal(err)
	}
	if err := checkHookedContinuation(requests, s.script[0].output); err != nil {
		t.Fatal(err)
	}
}

func streamReplayPermission(ctx context.Context, ts *httptest.Server, sid, answer string, beforeAnswer func(acp.PermissionRequestParams) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/responses", strings.NewReader(`{"model":"agent","input":"Delegate a task.","stream":true}`))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Coddy-Session-ID", sid)
	res, err := ts.Client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		raw, err := io.ReadAll(res.Body)
		return fmt.Errorf("POST /v1/responses: %s %s (read error: %v)", res.Status, raw, err)
	}
	var promptErr error
	asked, answered := 0, false
	readSSEStream(res.Body, func(f sseFrame) {
		if f.event != "permission" {
			answered = answered || strings.Contains(f.data, answer)
			return
		}
		asked++
		var params acp.PermissionRequestParams
		if err := json.Unmarshal([]byte(f.data), &params); err != nil {
			promptErr = err
			_ = res.Body.Close()
			return
		}
		if err := beforeAnswer(params); err != nil {
			promptErr = err
			_ = res.Body.Close()
			return
		}
		if err := allowReplayPermission(ctx, ts, params); err != nil {
			promptErr = err
			_ = res.Body.Close()
		}
	})
	if promptErr != nil {
		return promptErr
	}
	if asked != 1 || !answered {
		return fmt.Errorf("permission prompts = %d and final answer seen = %t, want one prompt and an answer", asked, answered)
	}
	return nil
}

func allowReplayPermission(ctx context.Context, ts *httptest.Server, params acp.PermissionRequestParams) error {
	payload := fmt.Sprintf(`{"toolCallId":%q,"optionId":"allow"}`, params.ToolCall.ToolCallID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/coddy/sessions/"+params.SessionID+"/permission", strings.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := ts.Client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusNoContent {
		raw, err := io.ReadAll(res.Body)
		return fmt.Errorf("permission answer: %s %s (read error: %v)", res.Status, raw, err)
	}
	return nil
}
