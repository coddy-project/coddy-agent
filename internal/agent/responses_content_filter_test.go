package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestResponsesContentFilterFinalizesAnnouncedToolCall(t *testing.T) {
	const (
		visible  = "I can still answer."
		message  = `{"type":"message","id":"msg_answer","role":"assistant","status":"completed","content":[{"type":"output_text","text":"` + visible + `","annotations":[]}]}`
		filtered = `"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"content_filter"}`
	)
	for _, tc := range []struct {
		name, callID, terminal, status string
		requests                       int32
		contradictory                  bool
	}{
		{"filtered", "call_notes", filtered, "failed", 1, false},
		{"filtered padded ID", " call_notes ", filtered, "failed", 1, false},
		{"contradictory filter terminal", "call_notes", filtered, "failed", 1, true},
		{"completed", "call_notes", `"type":"response.completed","response":{"status":"completed"`, "completed", 2, false},
		{"completed padded ID", " call_notes ", `"type":"response.completed","response":{"status":"completed"`, "completed", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callID := tc.callID
			call := `{"type":"function_call","id":"fc_notes","call_id":"` + callID + `","name":"read"`
			done := call + `,"status":"completed","arguments":"{\"path\":\"notes.txt\",\"offset\":2,\"limit\":1}"}`
			terminalMessage := message
			if tc.contradictory {
				terminalMessage = strings.Replace(message, visible, "Different text.", 1)
			}
			var requests atomic.Int32
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				var events []string
				switch requests.Add(1) {
				case 1:
					events = []string{
						`{"type":"response.output_item.added","output_index":0,"item":` + call + `,"status":"in_progress","arguments":""}}`,
						`{"type":"response.output_item.done","output_index":0,"item":` + done + `}`,
						`{"type":"response.output_text.delta","output_index":1,"item_id":"msg_answer","content_index":0,"delta":"` + visible + `"}`,
						`{` + tc.terminal + `,"output":[` + done + `,` + terminalMessage + `]}}`,
					}
				case 2:
					events = []string{`{"type":"response.completed","response":{"status":"completed","output":[` + message + `]}}`}
				default:
					t.Error("unexpected extra Responses request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				for _, event := range events {
					if _, err := fmt.Fprintf(w, "data: %s\n\n", event); err != nil {
						t.Error(err)
						return
					}
				}
			}))
			t.Cleanup(backend.Close)

			provider, err := llm.NewProvider(llm.ProviderInput{
				Name: "fake", Type: "openai", APIKey: "fixture", Model: "model", BaseURL: backend.URL + "/v1", ProxyURL: "none",
				Responses: config.ResponsesModelOptions{UseAPI: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			ag, st, sender := cutCallAgent(t, provider, llmRetryMax(0))
			store := &session.FileStore{Root: t.TempDir()}
			st.SessionDir, err = store.EnsureLayout(st.ID)
			if err != nil {
				t.Fatal(err)
			}
			stop, err := ag.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Read the notes."}})
			if tc.contradictory {
				if !llm.IsResponsesProtocolError(err) || stop != string(acp.StopReasonRefused) {
					t.Fatalf("stop=%q, err=%v; want refused with a Responses protocol error", stop, err)
				}
			} else if err != nil || stop != string(acp.StopReasonEndTurn) {
				t.Fatalf("stop=%q, err=%v; want end_turn", stop, err)
			}
			if requests.Load() != tc.requests {
				t.Fatalf("requests=%d; want %d", requests.Load(), tc.requests)
			}
			sender.mu.Lock()
			var pending bool
			var text strings.Builder
			for _, update := range sender.updates {
				switch u := update.(type) {
				case acp.ToolCallUpdate:
					pending = pending || u.ToolCallID == callID && u.Status == "pending"
				case acp.MessageChunkUpdate:
					if u.SessionUpdate == acp.UpdateTypeAgentMessageChunk {
						text.WriteString(u.Content.Text)
					}
				}
			}
			sender.mu.Unlock()
			if !pending || !strings.Contains(text.String(), visible) {
				t.Errorf("pending announcement=%t, visible text=%q", pending, text.String())
			}
			statuses := sender.toolStatuses(callID)
			if len(statuses) == 0 || statuses[len(statuses)-1] != tc.status || strings.Count(strings.Join(statuses, ","), tc.status) != 1 {
				t.Errorf("tool updates=%v; want one final %q", statuses, tc.status)
			}

			if err := store.Save(st); err != nil {
				t.Fatal(err)
			}
			reopened, err := (&session.FileStore{Root: store.Root}).ReadSnapshot(st.ID)
			if err != nil {
				t.Fatal(err)
			}
			meta, err := session.ReadToolCallMeta(reopened.Dir, callID)
			if err != nil || meta.Status != tc.status || meta.ToolCallID != callID {
				t.Errorf("reopened tool metadata=%+v, err=%v; want %q for ID %q", meta, err, tc.status, callID)
			}
			if !slices.Contains(assistantTexts(reopened.Messages), visible) {
				t.Errorf("reopened session lost visible reply: %v", assistantTexts(reopened.Messages))
			}
			ids, results := callIDs(reopened.Messages), toolResults(reopened.Messages)
			if tc.status == "failed" {
				if len(ids) != 0 || len(results) != 0 || sender.permissionRequests() != 0 {
					t.Errorf("filtered call entered execution: calls=%v, results=%v, permission prompts=%d", ids, results, sender.permissionRequests())
				}
			} else if !slices.Equal(ids, []string{callID}) || len(results) != 1 || !strings.Contains(results[callID], "line 2") {
				t.Errorf("completed call did not execute normally: calls=%v, results=%v", ids, results)
			}
		})
	}
}

func TestResponsesContentFilterDiscardDoesNotInheritToolDisplay(t *testing.T) {
	const display = `{"kind":"fixture"}`
	const data = `{"value":"from the prior call"}`
	prior := notesRead("prior", 1)
	filtered := notesRead("filtered", 2)
	p := &outputLimitProvider{steps: []outputLimitStep{
		{calls: []llm.ToolCall{prior}},
		{text: "Still visible.", stop: "content_filter", chunks: []llm.StreamChunk{{ToolCallNamed: &filtered}}},
	}}
	ag, st, sender := cutCallAgent(t, p, llmRetryMax(0))
	ag.registry.Register(&tooling.Tool{
		Definition: llm.ToolDefinition{Name: "read"},
		Execute: func(_ context.Context, _ string, env *tooling.Env) (string, error) {
			if env.ToolCallID != prior.ID {
				t.Errorf("unexpected tool execution with ID %q", env.ToolCallID)
			}
			return "Read the notes.", env.AttachResultDisplay(json.RawMessage(display), json.RawMessage(data))
		},
	})
	if stop, err := runOutputLimitTurn(ag); err != nil || stop != string(acp.StopReasonEndTurn) {
		t.Fatalf("stop=%q, err=%v; want end_turn", stop, err)
	}
	matchesJSON := func(raw json.RawMessage, want string) bool {
		if want == "" {
			return len(raw) == 0
		}
		var compact bytes.Buffer
		return json.Compact(&compact, raw) == nil && compact.String() == want
	}
	for _, tc := range []struct{ id, status, display, data string }{
		{prior.ID, "completed", display, data},
		{filtered.ID, "failed", "", ""},
	} {
		meta, err := session.ReadToolCallMeta(st.SessionDir, tc.id)
		if err != nil || meta.Status != tc.status || !matchesJSON(meta.Display, tc.display) || !matchesJSON(meta.Data, tc.data) {
			t.Errorf("metadata for %q = %+v, %v; want %q, display=%q, data=%q", tc.id, meta, err, tc.status, tc.display, tc.data)
		}
		sender.mu.Lock()
		found := false
		for _, update := range sender.updates {
			if u, ok := update.(acp.ToolCallStatusUpdate); ok && u.ToolCallID == tc.id && u.Status == tc.status {
				found = true
				coddy, _ := u.Meta["coddy"].(map[string]interface{})
				gotDisplay, _ := coddy["display"].(json.RawMessage)
				gotData, _ := coddy["data"].(json.RawMessage)
				if string(gotDisplay) != tc.display || string(gotData) != tc.data {
					t.Errorf("update for %q carried display=%q, data=%q; want %q, %q", tc.id, gotDisplay, gotData, tc.display, tc.data)
				}
			}
		}
		sender.mu.Unlock()
		if !found {
			t.Errorf("missing %q update for %q", tc.status, tc.id)
		}
	}
}

func TestResponsesContentFilterRetainsAcceptedAndReservesDiscardedIDs(t *testing.T) {
	accepted := notesRead(" accepted ", 1)
	discarded := notesRead(" discarded ", 2)
	replacement := notesRead("discarded", 2)
	const replacementID = "discarded_2"
	p := &outputLimitProvider{steps: []outputLimitStep{
		{stop: "content_filter", calls: []llm.ToolCall{accepted}, chunks: []llm.StreamChunk{{ToolCallNamed: &accepted}, {ToolCallNamed: &discarded}}},
		{calls: []llm.ToolCall{replacement}},
		answered,
	}}
	ag, st, sender := cutCallAgent(t, p, llmRetryMax(0))
	st.SessionDir = "" // Reserve the discarded ID even without a bundle on disk.
	if stop, err := runOutputLimitTurn(ag); err != nil || stop != string(acp.StopReasonEndTurn) || p.calls != 3 {
		t.Fatalf("stop=%q, err=%v, requests=%d; want end_turn after 3 requests", stop, err, p.calls)
	}
	for _, tc := range []struct {
		id       string
		statuses []string
	}{
		{accepted.ID, []string{"in_progress", "completed"}},
		{discarded.ID, []string{"failed"}},
		{replacementID, []string{"in_progress", "completed"}},
	} {
		if got := sender.toolStatuses(tc.id); !slices.Equal(got, tc.statuses) {
			t.Errorf("updates for %q = %v; want %v", tc.id, got, tc.statuses)
		}
		if trimmed := strings.TrimSpace(tc.id); trimmed != tc.id {
			if got := sender.toolStatuses(trimmed); len(got) != 0 {
				t.Errorf("updates sent to a different row for %q: %v", tc.id, got)
			}
		}
	}
	if got := callIDs(st.GetMessages()); !slices.Equal(got, []string{accepted.ID, replacementID}) {
		t.Errorf("executable history has calls %q", got)
	}
}
