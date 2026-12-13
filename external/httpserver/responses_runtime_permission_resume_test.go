//go:build http

package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks/hooktest"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const replayApprovedMarker = "approved marker"

func TestPromptCacheResponsesRuntimePermissionResume(t *testing.T) {
	for _, tc := range []struct {
		name, option, mode string
		compatible         bool
	}{
		{"allow once retains replay", "allow", config.PermModeAsk, true},
		{"session bypass resets replay", permission.OptionAllowSessionBypass, config.PermModeBypass, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateReplayHookHome(t)
			s := newResponsesReplayStand(t, false, false)
			if err := s.installReplayHooks(replayHook(hooks.EventPreToolUse, "write", hooktest.Handler("text",
				`{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"path":"marker.txt","content":"`+replayApprovedMarker+`"}}}`))); err != nil {
				t.Fatal(err)
			}
			// The stand's prompt runner has no config reloader, unlike the
			// permission resumer. Keep the offered tools identical on both paths.
			s.cfg.Toolsets = []config.Toolset{{Name: "marker", Tools: []string{"write"}}}
			s.cfg.Models[0].Toolset = "marker"
			old, gate := checkpointReplayPermission(t, s)
			s.open(t)
			if s.mgr.SessionByID(s.sid) != nil {
				t.Fatal("resume must start with an unloaded session")
			}
			offered := false
			for _, option := range gate.Options {
				offered = offered || option.OptionID == tc.option
			}
			if !offered {
				t.Fatalf("gate did not offer %q: %+v", tc.option, gate.Options)
			}
			var writes atomic.Int32
			defer agent.AddToolCallObserver(func(event agent.ToolCallEvent) {
				if event.Tool == "write" && event.Outcome == agent.ToolOutcomeOK {
					writes.Add(1)
				}
			})()
			body := fmt.Sprintf(`{"toolCallId":%q,"optionId":%q}`, gate.ToolCall.ToolCallID, tc.option)
			answer := func(want int) {
				t.Helper()
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/coddy/sessions/"+s.sid+"/permission", strings.NewReader(body))
				res := httptest.NewRecorder()
				s.srv.Handler().ServeHTTP(res, req)
				s.srv.waitPermissionResumeDrained()
				if res.Code != want {
					t.Fatalf("permission answer: HTTP %d, want %d: %s", res.Code, want, res.Body)
				}
			}
			answer(http.StatusNoContent)

			st := s.mgr.SessionByID(s.sid)
			if st == nil || st == old || st.GetPermissionMode() != tc.mode || st.EffectiveMode() != string(session.ModeAgent) || !session.SameWorkspacePath(st.GetCWD(), s.cfg.Paths.CWD) {
				t.Fatal("approval did not resume the cold-loaded agent under the selected authority")
			}
			if session.PendingPermissionHeld(st.GetPersistedSessionDir()) || len(st.GetPermissionWriteGrants()) != 0 {
				t.Fatal("approval left a pending gate or installed an unrelated durable write grant")
			}
			if err := s.checkMarker(replayApprovedMarker); err != nil {
				t.Fatalf("approved write did not run: %v", err)
			}
			assertReplayPermissionHistory(t, st, gate.ToolCall.ToolCallID, 4)
			if err := os.WriteFile(s.markerPath(), []byte(replayReplacement), 0o600); err != nil {
				t.Fatal(err)
			}
			answer(http.StatusNotFound)
			if err := s.prompt(t.Context(), replayNextPrompt, "The background task finished."); err != nil {
				t.Fatal(err)
			}
			if err := s.checkMarker(replayReplacement); err != nil {
				t.Fatalf("later turn reran the approved write: %v", err)
			}
			if n := writes.Load(); n != 1 {
				t.Fatalf("approved write ran %d times, want exactly once", n)
			}
			assertReplayPermissionHistory(t, st, gate.ToolCall.ToolCallID, 6)
			assertReplayPermissionRequests(t, s, tc.compatible)
			assertReplayPermissionTranscript(t, s)
		})
	}
}

func assertReplayPermissionTranscript(t *testing.T, s *responsesReplayStand) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/coddy/sessions/"+s.sid+"/messages", nil)
	res := httptest.NewRecorder()
	s.srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "The marker is ready.") {
		t.Fatalf("transcript did not expose the resumed answer: HTTP %d", res.Code)
	}
	if strings.Contains(res.Body.String(), "fixture-opaque") {
		t.Fatal("transcript exposed private provider output")
	}
}

func checkpointReplayPermission(t *testing.T, s *responsesReplayStand) (*session.State, *session.PendingPermissionRecord) {
	t.Helper()
	st, err := s.mgr.EnsureHTTPSession(t.Context(), session.NewSessionID(), s.cfg.Paths.CWD)
	if err != nil {
		t.Fatal(err)
	}
	s.sid = st.GetID()
	st.SetPermissionMode(config.PermModeAsk)
	done := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		s.srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()
	defer st.Cancel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	body := fmt.Sprintf(`{"model":"agent","input":%q,"stream":true}`, replayWritePrompt)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/responses", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Coddy-Session-ID", s.sid)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Errorf("close permission stream: %v", err)
		}
	}()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("initial prompt: HTTP %d", res.StatusCode)
	}
	scanner := bufio.NewScanner(res.Body)
	for scanner.Scan() && scanner.Text() != "event: permission" {
	}
	if scanner.Text() != "event: permission" {
		t.Fatalf("initial stream ended without a permission gate: %v", scanner.Err())
	}
	if _, err := os.Stat(s.markerPath()); !os.IsNotExist(err) {
		t.Fatalf("write ran before approval (stat error: %v)", err)
	}
	gate, err := session.ReadPendingPermission(st.GetPersistedSessionDir())
	if err != nil {
		t.Fatal(err)
	}
	if gate.SessionID != s.sid || gate.ToolCall.ToolCallID != "call_marker" || gate.ToolName != "write" {
		t.Fatalf("wrong persisted gate: %+v", gate)
	}
	args, err := session.ReadToolCallArgs(st.GetPersistedSessionDir(), gate.ToolCall.ToolCallID)
	var effective map[string]string
	if err != nil || json.Unmarshal([]byte(args), &effective) != nil || len(effective) != 2 || effective["path"] != "marker.txt" || effective["content"] != replayApprovedMarker {
		t.Fatalf("gate persisted arguments %q (read error: %v), want the rewritten marker write", args, err)
	}
	if _, err := s.captured(1); err != nil {
		t.Fatal(err)
	}
	// Snapshot the disk state a crash would leave. Cancelling for test cleanup
	// clears the original gate and writes a denial, neither of which a crash does.
	restartRoot := t.TempDir()
	if err := os.CopyFS(restartRoot, os.DirFS(s.storeRoot)); err != nil {
		t.Fatal(err)
	}
	st.Cancel()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("original turn did not exit after cancellation")
	}
	s.mgr.ForgetLiveSession(s.sid)
	s.storeRoot = restartRoot
	return st, gate
}

func assertReplayPermissionHistory(t *testing.T, st *session.State, callID string, count int) {
	t.Helper()
	msg := st.GetMessages()
	if len(msg) != count || msg[0].Role != llm.RoleUser || msg[0].Content != replayWritePrompt ||
		msg[1].Role != llm.RoleAssistant || len(msg[1].ToolCalls) != 1 || msg[1].ToolCalls[0].ID != callID ||
		msg[2].Role != llm.RoleTool || msg[2].ToolCallID != callID || !strings.Contains(msg[2].Content, "wrote 15 bytes to ") ||
		msg[3].Role != llm.RoleAssistant || msg[3].Content != "The marker is ready." {
		t.Fatalf("unexpected history after resuming permission: %+v", msg)
	}
	if count == 6 && (msg[4].Role != llm.RoleUser || msg[4].Content != replayNextPrompt ||
		msg[5].Role != llm.RoleAssistant || len(msg[5].ToolCalls) != 0 || msg[5].Content != "The background task finished.") {
		t.Fatalf("unexpected next turn: %+v", msg[4:])
	}
}

func assertReplayPermissionRequests(t *testing.T, s *responsesReplayStand, compatible bool) {
	t.Helper()
	reqs, err := s.captured(3)
	if err != nil {
		t.Fatal(err)
	}
	first, resumed, next := reqs[0], reqs[1], reqs[2]
	if first.Instructions != resumed.Instructions || !bytes.Equal(first.Tools, resumed.Tools) {
		t.Fatal("fixture changed the provider's standing instructions or tool schemas")
	}
	if compatible {
		want := append(append([]json.RawMessage(nil), first.Input...), json.RawMessage(replayCommentary),
			json.RawMessage(replayReasoning1), json.RawMessage(replayReasoning2), json.RawMessage(replayWriteCall))
		if err := checkReplayInputPrefix(want, resumed.Input); err != nil {
			t.Fatalf("compatible resume lost caller input or private output: %v", err)
		}
	} else {
		updates, err := readReplayRuntime(resumed.Input)
		if err != nil || len(updates) != 1 || updates[0].Workspace == nil || updates[0].Todo == nil || updates[0].Background == nil {
			t.Fatalf("authority change did not establish a fresh checkpoint: %+v, %v", updates, err)
		}
		for _, req := range reqs[1:] {
			for _, item := range req.Input {
				if bytes.Contains(item, []byte("fixture-opaque")) {
					t.Fatalf("private output survived a permission change: %s", item)
				}
			}
		}
	}
	for i, req := range reqs[1:] {
		calls, results := 0, 0
		for _, raw := range req.Input {
			var item struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Name   string `json:"name"`
				Output string `json:"output"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				t.Fatal(err)
			}
			switch item.Type {
			case "function_call":
				calls++
				if item.CallID != "call_marker" || item.Name != "write" {
					t.Fatalf("request %d contains a different call: %s", i+2, raw)
				}
			case "function_call_output":
				results++
				if calls != 1 || item.CallID != "call_marker" || !strings.Contains(item.Output, "wrote 15 bytes to ") || !strings.Contains(item.Output, "marker.txt") {
					t.Fatalf("request %d contains an out-of-order or incorrect tool result: %s", i+2, raw)
				}
			}
		}
		if calls != 1 || results != 1 {
			t.Fatalf("request %d: got %d calls and %d results; want one of each", i+2, calls, results)
		}
	}
	if err := checkReplayInputPrefix(resumed.Input, next.Input); err != nil {
		t.Fatalf("the next turn lost the resumed prefix: %v", err)
	}
}
