//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestToolCallListReturnsTodoPlanSnapshot(t *testing.T) {
	cfg := &config.Config{}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), store)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())

	created, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	st := mgr.SessionByID(created.SessionID)
	if st == nil {
		t.Fatal("session missing")
	}
	st.AddMessage(llm.Message{
		Role: llm.RoleAssistant,
		ToolCalls: []llm.ToolCall{{
			ID:        "todo-update-1",
			Name:      "coddy_todo_item_update",
			InputJSON: `{"index":1,"status":"completed"}`,
		}},
	})
	if err := session.MarkToolCallFinished(st.GetPersistedSessionDir(), "todo-update-1", "coddy_todo_item_update", "todo", "completed"); err != nil {
		t.Fatal(err)
	}
	want := []acp.PlanEntry{
		{Content: "Inspect cards", Status: "completed"},
		{Content: "Render preview", Status: "completed"},
	}
	if err := session.WriteToolCallPlanSnapshot(st.GetPersistedSessionDir(), "todo-update-1", want); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+created.SessionID+"/tool-calls", nil)
	req.SetPathValue("id", created.SessionID)
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		ToolCalls []struct {
			ToolCallID   string          `json:"toolCallId"`
			PlanSnapshot []acp.PlanEntry `json:"planSnapshot"`
		} `json:"toolCalls"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.ToolCalls) != 1 || body.ToolCalls[0].ToolCallID != "todo-update-1" {
		t.Fatalf("tool calls = %+v", body.ToolCalls)
	}
	if len(body.ToolCalls[0].PlanSnapshot) != len(want) || body.ToolCalls[0].PlanSnapshot[1].Content != "Render preview" {
		t.Fatalf("planSnapshot = %+v, want %+v", body.ToolCalls[0].PlanSnapshot, want)
	}
}

// The toolCallId of GET /coddy/sessions/{id}/tool-calls/{toolCallId} is whatever
// the caller puts in the path, percent-encoded separators included, and it is
// resolved inside the session bundle. A traversal must not read the tool call of
// another session.
func TestToolCallGetCannotReachAnotherSessionsBundle(t *testing.T) {
	cfg := &config.Config{}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), store)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())

	victim, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	victimState := mgr.SessionByID(victim.SessionID)
	if victimState == nil {
		t.Fatal("victim session missing")
	}
	const secret = "SECRET_OF_ANOTHER_SESSION"
	if err := session.MarkToolCallStarted(victimState.GetPersistedSessionDir(), "call_secret", "read", "tool", "in_progress"); err != nil {
		t.Fatal(err)
	}
	if err := session.WriteToolCallResult(victimState.GetPersistedSessionDir(), "call_secret", secret); err != nil {
		t.Fatal(err)
	}

	caller, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	// tool_calls/ is one segment deep inside the bundle, so two levels up land on
	// the sessions root and the next name is another bundle. The separators are
	// percent-encoded, which is how a traversal survives the mux: the pattern
	// matches one segment and the handler is handed the decoded value.
	traversal := "..%2F..%2F" + victim.SessionID + "%2Ftool_calls%2Fcall_secret"
	req := httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+caller.SessionID+"/tool-calls/"+traversal, nil)
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("a traversal id read another session's tool call: %s", rec.Body.String())
	}
}

// pagedSession starts a server over a session holding turns prompts, each
// answered by one tool step and a closing answer, with a notice logged at the
// end of every turn.
func pagedSession(t *testing.T, turns int) (*Server, string) {
	t.Helper()
	return pagedSessionOf(t, turns, nil)
}

// pagedSessionOf is pagedSession with the turns custom chooses to write
// itself: it adds the messages of turn i and reports true, or reports false and
// leaves the turn as pagedSession writes it (a prompt, a tool step, an answer).
func pagedSessionOf(t *testing.T, turns int, custom func(st *session.State, i int) bool) (*Server, string) {
	t.Helper()
	cfg := &config.Config{}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), t.TempDir(), store)
	srv := New(cfg, mgr, slog.Default(), t.TempDir())
	created, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	st := mgr.SessionByID(created.SessionID)
	if st == nil {
		t.Fatal("session missing")
	}
	for i := 1; i <= turns; i++ {
		if custom == nil || !custom(st, i) {
			id := fmt.Sprintf("call_%d", i)
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: fmt.Sprintf("prompt %d", i)})
			st.AddMessage(llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: id, Name: "read_file", InputJSON: `{"path":"a.go"}`}}})
			st.AddMessage(llm.Message{Role: llm.RoleTool, ToolCallID: id, Content: fmt.Sprintf("result %d", i)})
			st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: fmt.Sprintf("answer %d", i)})
		}
		st.AppendUILogNotice(i, fmt.Sprintf("notice %d", i))
	}
	return srv, created.SessionID
}

type pagedMessagesBody struct {
	Messages []struct {
		Role       string `json:"role"`
		Content    string `json:"content"`
		ToolCallID string `json:"tool_call_id"`
	} `json:"messages"`
	Window struct {
		Offset         int `json:"offset"`
		Total          int `json:"total"`
		TurnsBefore    int `json:"turnsBefore"`
		UserRowsBefore int `json:"userRowsBefore"`
	} `json:"window"`
	UILog []struct {
		Message string `json:"message"`
	} `json:"uiLog"`
}

func getPaged(t *testing.T, srv *Server, path string) (*httptest.ResponseRecorder, pagedMessagesBody) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, req)
	var body pagedMessagesBody
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
	}
	return rec, body
}

func TestSessionMessagesReadsAPage(t *testing.T) {
	srv, sid := pagedSession(t, 5)
	base := "/coddy/sessions/" + sid + "/messages"

	// The whole history, as before, now with the window it covers.
	rec, full := getPaged(t, srv, base)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(full.Messages) != 20 || full.Window.Offset != 0 || full.Window.Total != 20 {
		t.Fatalf("full read: %d messages, window %+v", len(full.Messages), full.Window)
	}
	if len(full.UILog) != 5 {
		t.Fatalf("full read uiLog = %+v", full.UILog)
	}

	// The newest page opens with the prompt of the last turn.
	rec, tail := getPaged(t, srv, base+"?limit=4")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(tail.Messages) != 4 || tail.Messages[0].Content != "prompt 5" {
		t.Fatalf("tail page = %+v", tail.Messages)
	}
	if tail.Window.Offset != 16 || tail.Window.Total != 20 || tail.Window.TurnsBefore != 4 || tail.Window.UserRowsBefore != 4 {
		t.Fatalf("tail window = %+v", tail.Window)
	}
	// Notice 4 ended the turn before the page, right above its first prompt.
	if len(tail.UILog) != 2 || tail.UILog[0].Message != "notice 4" || tail.UILog[1].Message != "notice 5" {
		t.Fatalf("tail uiLog = %+v", tail.UILog)
	}

	// The page before it ends where it starts and leaves notice 4 to it.
	rec, older := getPaged(t, srv, base+"?limit=4&before=16")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if older.Window.Offset != 12 || len(older.Messages) != 4 || older.Messages[0].Content != "prompt 4" {
		t.Fatalf("older page = %+v, window %+v", older.Messages, older.Window)
	}
	if len(older.UILog) != 1 || older.UILog[0].Message != "notice 3" {
		t.Fatalf("older uiLog = %+v", older.UILog)
	}

	// The same window again, from its start to the end.
	rec, again := getPaged(t, srv, base+"?from=12")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if again.Window.Offset != 12 || len(again.Messages) != 8 || again.Window.TurnsBefore != 3 {
		t.Fatalf("from read: %d messages, window %+v", len(again.Messages), again.Window)
	}
}

func TestSessionMessagesRejectsABadWindow(t *testing.T) {
	srv, sid := pagedSession(t, 2)
	base := "/coddy/sessions/" + sid + "/messages"
	for _, q := range []string{
		"?limit=0",
		"?limit=-3",
		"?limit=abc",
		"?limit=1001",
		"?before=-1&limit=2",
		"?before=x&limit=2",
		"?from=-1",
		"?from=1.5",
		"?from=2&limit=4",
		"?before=4",
	} {
		rec, _ := getPaged(t, srv, base+q)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", q, rec.Code, rec.Body.String())
		}
	}
	// A window between two messages; both ends fall on a tool result and move
	// back to its call: [1,5), the first tool step and the second prompt.
	rec, between := getPaged(t, srv, base+"?from=2&before=6")
	if rec.Code != http.StatusOK || between.Window.Offset != 1 || len(between.Messages) != 4 || between.Messages[3].Content != "prompt 2" {
		t.Fatalf("from with before: status %d, %d messages, window %+v", rec.Code, len(between.Messages), between.Window)
	}
	// Positions past the history are clamped, not refused.
	rec, page := getPaged(t, srv, base+"?limit=3&before=999")
	if rec.Code != http.StatusOK || page.Window.Total != 8 || page.Window.Offset != 4 {
		t.Fatalf("clamped read: status %d, window %+v", rec.Code, page.Window)
	}
}

func TestToolCallListReadsTheCallsOfAPage(t *testing.T) {
	srv, sid := pagedSession(t, 4)
	get := func(q string) []string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+sid+"/tool-calls"+q, nil)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", q, rec.Code, rec.Body.String())
		}
		var body struct {
			ToolCalls []struct {
				ToolCallID string `json:"toolCallId"`
				Status     string `json:"status"`
			} `json:"toolCalls"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range body.ToolCalls {
			ids = append(ids, c.ToolCallID+":"+c.Status)
		}
		return ids
	}
	if got := strings.Join(get(""), " "); got != "call_1:completed call_2:completed call_3:completed call_4:completed" {
		t.Fatalf("every call = %q", got)
	}
	if got := strings.Join(get("?from=8&to=16"), " "); got != "call_3:completed call_4:completed" {
		t.Fatalf("calls of [8,16) = %q", got)
	}
	if got := strings.Join(get("?from=12"), " "); got != "call_4:completed" {
		t.Fatalf("calls from 12 = %q", got)
	}
	for _, q := range []string{"?from=-1", "?to=x", "?from=a", "?from=9&to=4"} {
		req := httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+sid+"/tool-calls"+q, nil)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, rec.Code)
		}
	}
}

func TestCutoffToolCallRestoresFromDisk(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_cut","type":"function","function":{"name":"write","arguments":"{"}}]},"finish_reason":"length"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	cwd, home := t.TempDir(), t.TempDir()
	noRetries := 0
	cfg := &config.Config{
		Paths:     config.Paths{Home: home, CWD: cwd},
		Providers: []config.ProviderConfig{{Name: "stand", Type: "openai", APIBase: upstream.URL, APIKey: "test-key"}},
		Models:    []config.ModelEntry{{Model: "stand/model", MaxTokens: 4096}},
		Agent:     config.Agent{Model: "stand/model", LLMRetryMax: &noRetries},
	}
	store := &session.FileStore{Root: filepath.Join(home, "sessions")}
	newManager := func() *session.Manager {
		return session.NewManager(cfg, noopSender{}, func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
			return agent.NewAgent(cfg, st, sender, slog.Default()).Run(ctx, prompt)
		}, slog.Default(), cwd, store)
	}
	mgr := newManager()
	created, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	id := created.SessionID
	res, err := mgr.HandleSessionPrompt(t.Context(), acp.SessionPromptParams{SessionID: id, Prompt: []acp.ContentBlock{{Type: "text", Text: "Write the module"}}})
	if err != nil || res == nil || res.StopReason != acp.StopReasonMaxTokens {
		t.Fatalf("prompt = %+v, %v; want max_tokens", res, err)
	}

	reloaded := newManager()
	srv := New(cfg, reloaded, slog.Default(), cwd)
	get := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+id+path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	var transcript struct {
		Messages []struct {
			Role       string              `json:"role"`
			AgentTools []llm.AgentToolCall `json:"agent_tools"`
			ToolCalls  []json.RawMessage   `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(get("/messages?from=1&to=2")), &transcript); err != nil {
		t.Fatal(err)
	}
	msgs := transcript.Messages
	if len(msgs) != 1 || msgs[0].Role != "assistant" || len(msgs[0].ToolCalls) != 0 || len(msgs[0].AgentTools) != 1 || msgs[0].AgentTools[0].ID != "call_cut" || msgs[0].AgentTools[0].Status != "failed" {
		t.Fatalf("reloaded display messages = %+v", msgs)
	}
	var rows struct {
		ToolCalls []coddyToolCallRow `json:"toolCalls"`
	}
	if err := json.Unmarshal([]byte(get("/tool-calls?from=1&to=2")), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows.ToolCalls) != 1 {
		t.Fatalf("reloaded rows = %+v", rows.ToolCalls)
	}
	row := rows.ToolCalls[0]
	if row.ToolCallID != "call_cut" || row.Status != "failed" || string(row.Data) != `{"kind":"max_tokens_tool_cutoff","max_tokens":4096}` || !strings.HasPrefix(row.ResultPreview, "Tool not run: the model hit its max_tokens output limit (4096)") {
		t.Errorf("reloaded row = %+v", row)
	}
	if page := get("/tool-calls?from=0&to=1"); strings.Contains(page, "call_cut") {
		t.Errorf("row leaked outside its transcript page: %s", page)
	}
}
