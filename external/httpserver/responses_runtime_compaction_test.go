//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestPromptCacheResponsesRuntimeCompaction(t *testing.T) {
	const (
		historyTurns = 8
		model        = "fixture/gpt-5.6"
		summary      = "The original marker was written. Preserve the user edit."
		foldHint     = "Keep the marker's latest state."
		postPrompt   = "Continue after the fold."
		postAnswer   = "The edited marker stays untouched."
		nextPrompt   = "Confirm the new context."
		postReason   = `{"type":"reasoning","id":"rs_after_fold","status":"completed","summary":[],"encrypted_content":"fixture-opaque-after-fold"}`
	)
	finalItem := func(id, text string) string {
		return fmt.Sprintf(`{"type":"message","id":%q,"role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":%q,"annotations":[]}]}`, id, text)
	}
	historyPrompt := func(i int) string { return fmt.Sprintf("Record historical update %02d.", i) }
	historyAnswer := func(i int) string { return fmt.Sprintf("Historical update %02d recorded.", i) }
	postFinal := finalItem("msg_after_fold", postAnswer)

	s := &responsesReplayStand{storeRoot: t.TempDir()}
	var options []map[string]json.RawMessage
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			http.Error(w, "unexpected fixture route", http.StatusBadRequest)
			return
		}
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var req replayWireRequest
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal(raw, &fields); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		stream := string(fields["stream"]) == "true"
		delete(fields, "stream") // Delivery framing differs on the blocking fold.
		delete(fields, "input")
		s.mu.Lock()
		s.requests = append(s.requests, req)
		options = append(options, fields)
		step := len(s.requests)
		s.mu.Unlock()

		var text string
		var output []string
		switch {
		case step == 1:
			text = "I will write a marker."
			output = []string{replayCommentary, replayReasoning1, replayReasoning2, replayWriteCall}
		case step <= historyTurns+1:
			text = historyAnswer(step - 2)
		case step == historyTurns+2:
			text = summary
		case step == historyTurns+3:
			text = postAnswer
			output = []string{postReason, postFinal}
		case step == historyTurns+4:
			text = "The new context is intact."
		default:
			http.Error(w, "unexpected extra model request", http.StatusBadRequest)
			return
		}
		if len(output) == 0 {
			output = []string{finalItem(fmt.Sprintf("msg_compact_fixture_%d", step), text)}
		}
		terminal := fmt.Sprintf(`{"status":"completed","output":[%s]}`, strings.Join(output, ","))
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, terminal)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		var events strings.Builder
		textIndex := len(output) - 1
		if step == 1 {
			textIndex = 0
		}
		fmt.Fprintf(&events, "data: {\"type\":\"response.output_text.delta\",\"output_index\":%d,\"delta\":%q}\n\n", textIndex, text)
		for i, item := range output {
			fmt.Fprintf(&events, "data: {\"type\":\"response.output_item.done\",\"output_index\":%d,\"item\":%s}\n\n", i, item)
		}
		fmt.Fprintf(&events, "data: {\"type\":\"response.completed\",\"response\":%s}\n\n", terminal)
		_, _ = io.WriteString(w, events.String())
	}))
	t.Cleanup(backend.Close)
	on, off, zero, keep := true, false, 0, 1
	s.cfg = &config.Config{
		Paths: config.Paths{Home: t.TempDir(), CWD: t.TempDir()},
		Providers: []config.ProviderConfig{{
			Name: "fixture", Type: "openai", APIBase: backend.URL + "/v1", APIKey: "fixture-key", Proxy: "none", UsageLimitsPanel: &off,
		}},
		Models: []config.ModelEntry{{
			Model: model, MaxTokens: 4096, MaxContextTokens: 128000, ReasoningDefault: "high",
			Responses: &config.ResponsesModelOptions{UseAPI: true, DynamicInstructions: &off, LosslessReplay: &on},
		}},
		Agent:      config.Agent{Model: model, MaxTurns: 4, LLMRetryMax: &zero, PromptSuggestions: &off},
		Tools:      config.Tools{PermissionMode: config.PermModeBypass},
		Compaction: config.Compaction{AutoEnabled: &off, KeepRecentTurns: &keep},
	}
	s.open(t)
	if err := s.activateRuntime(t); err != nil {
		t.Fatal(err)
	}
	st := s.mgr.SessionByID(s.sid)
	var revisions []string
	for i := range historyTurns {
		prompt := historyPrompt(i)
		if i == 0 {
			prompt = replayWritePrompt
		}
		st.SetPlan([]acp.PlanEntry{{Content: fmt.Sprintf("Private checklist item %d", i), Status: "pending"}})
		_, revision := st.RuntimePlanSnapshot()
		revisions = append(revisions, revision)
		if err := s.prompt(t.Context(), prompt, historyAnswer(i)); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := s.checkMarker(replayMarker); err != nil {
				t.Fatal(err)
			}
			// Rerunning the historical call would overwrite this edit.
			if err := os.WriteFile(s.markerPath(), []byte(replayReplacement), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := s.finishTaskAndChecklist(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, currentRevision := st.RuntimePlanSnapshot()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	compact := httptest.NewRequestWithContext(ctx, http.MethodPost, "/coddy/sessions/"+s.sid+"/compact", strings.NewReader(fmt.Sprintf(`{"instructions":%q}`, foldHint)))
	compact.Header.Set("Content-Type", "application/json")
	result := httptest.NewRecorder()
	s.srv.Handler().ServeHTTP(result, compact)
	var outcome struct {
		Compacted bool   `json:"compacted"`
		Summary   string `json:"summary"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &outcome); err != nil || result.Code != http.StatusOK || !outcome.Compacted || outcome.Summary != summary {
		t.Fatalf("compaction HTTP %d: %s (decode: %v)", result.Code, result.Body, err)
	}
	if err := s.prompt(t.Context(), postPrompt, postAnswer); err != nil {
		t.Fatal(err)
	}
	if err := s.prompt(t.Context(), nextPrompt, "The new context is intact."); err != nil {
		t.Fatal(err)
	}
	if err := s.checkMarker(replayReplacement); err != nil {
		t.Fatal(err)
	}

	requests, err := s.captured(historyTurns + 4)
	if err != nil {
		t.Fatal(err)
	}
	before, fold, fresh, next := requests[historyTurns], requests[historyTurns+1], requests[historyTurns+2], requests[historyTurns+3]
	// The retained turn starts just after the previous turn's terminal output.
	preceding := requests[historyTurns-1].Input
	cut := len(preceding) + 1
	if len(before.Input) != cut+2 || !bytes.Contains(before.Input[cut], []byte(historyPrompt(historyTurns-1))) ||
		!bytes.Contains(before.Input[cut+1], []byte(revisions[historyTurns-1])) {
		t.Fatalf("last historical request does not end at the retained turn's prompt and runtime: %s", before.Input)
	}
	s.mu.Lock()
	sameOptions := maps.EqualFunc(options[historyTurns], options[historyTurns+1], func(a, b json.RawMessage) bool { return bytes.Equal(a, b) })
	s.mu.Unlock()
	if !sameOptions {
		t.Fatal("cached fold changed provider options other than delivery framing")
	}
	if len(fold.Input) != cut+1 || !bytes.Contains(fold.Input[cut], []byte("Summarize the conversation above.")) ||
		!bytes.Contains(fold.Input[cut], []byte(foldHint)) {
		t.Fatalf("fold should send %d historical items and one request-only instruction; got %d items", cut, len(fold.Input))
	}
	if err := checkReplayInputPrefix(before.Input[:cut], fold.Input); err != nil {
		t.Fatalf("fold did not preserve the accepted prefix: %v", err)
	}
	writeStart := len(requests[0].Input)
	writeItems := []json.RawMessage{json.RawMessage(replayCommentary), json.RawMessage(replayReasoning1), json.RawMessage(replayReasoning2), json.RawMessage(replayWriteCall)}
	if err := checkReplayInputPrefix(writeItems, fold.Input[writeStart:]); err != nil {
		t.Fatalf("fold did not replay the original provider call: %v", err)
	}
	writeResult := fold.Input[writeStart+len(writeItems)]
	if !bytes.Contains(writeResult, []byte(`"type":"function_call_output"`)) ||
		!bytes.Contains(writeResult, []byte(`"call_id":"call_marker"`)) ||
		!bytes.Contains(writeResult, []byte("wrote 15 bytes to ")) {
		t.Fatalf("fold did not carry the original write result: %s", writeResult)
	}
	updates, err := readReplayRuntime(fold.Input)
	if err != nil || len(updates) != historyTurns-1 {
		t.Fatalf("fold did not replay the historical runtime updates: got %d, want %d (%v)", len(updates), historyTurns-1, err)
	}
	for i, update := range updates {
		if update.Todo == nil || update.Todo.Pending != 1 || update.Todo.Revision != revisions[i] {
			t.Fatalf("runtime update %d did not carry its historical checklist revision: %+v", i, update.Todo)
		}
	}
	if tasks := updates[0].Background; tasks == nil || len(*tasks) != 1 || (*tasks)[0].ID != s.activeTask || (*tasks)[0].Status != "running" {
		t.Fatalf("fold did not retain the historical running task: %+v", tasks)
	}

	if len(fresh.Input) != 5 || !bytes.Contains(fresh.Input[0], []byte(summary)) ||
		!bytes.Contains(fresh.Input[1], []byte(historyPrompt(historyTurns-1))) ||
		!bytes.Contains(fresh.Input[2], []byte(historyAnswer(historyTurns-1))) ||
		!bytes.Contains(fresh.Input[3], []byte(postPrompt)) {
		t.Fatalf("new prefix does not contain only the summary, retained exchange, new prompt and a checkpoint: %s", fresh.Input)
	}
	updates, err = readReplayRuntime(fresh.Input[4:])
	if err != nil || len(updates) != 1 || updates[0].Workspace == nil || updates[0].Background == nil ||
		len(*updates[0].Background) != 0 || updates[0].Todo == nil || updates[0].Todo.Pending != 0 ||
		updates[0].Todo.Completed != 1 || updates[0].Todo.Revision != currentRevision {
		t.Fatalf("post-fold request did not begin with a fresh runtime checkpoint: %s (%v)", fresh.Input[4], err)
	}
	if err := checkReplayInputPrefix(fresh.Input, next.Input); err != nil {
		t.Fatalf("next request did not extend the new prefix: %v", err)
	}
	tail := next.Input[len(fresh.Input):]
	if err := checkReplayInputPrefix([]json.RawMessage{json.RawMessage(postReason), json.RawMessage(postFinal)}, tail); err != nil {
		t.Fatalf("new prefix did not replay the post-fold provider output: %v", err)
	}
	if len(tail) < 3 || len(tail) > 4 || !bytes.Contains(tail[2], []byte(nextPrompt)) {
		t.Fatalf("new prefix did not append the next user prompt: %s", tail)
	}
	if len(tail) == 4 {
		updates, err := readReplayRuntime(tail[3:])
		if err != nil || len(updates) != 1 || updates[0].Workspace == nil || updates[0].Todo != nil || updates[0].Background != nil {
			t.Fatalf("the only optional update is a clock change, not a second checkpoint: %s (%v)", tail[3], err)
		}
	}
}
