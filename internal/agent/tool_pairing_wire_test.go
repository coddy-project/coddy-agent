package agent

// This file checks that repaired tool-call histories remain paired in the
// Codex, OpenAI-compatible, and Anthropic provider payloads.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks/hooktest"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheToolPairingProviders(t *testing.T) {
	legacy := []llm.Message{
		{Role: llm.RoleSystem, Content: "system"},
		{Role: llm.RoleUser, Content: "continue"},
		{Role: llm.RoleAssistant, Reasoning: "checking", ReasoningSignature: "sig-1", ToolCalls: []llm.ToolCall{
			{ID: "call-1", Name: "read", InputJSON: `{"path":"one"}`},
			{ID: "call-2", Name: "read", InputJSON: `{"path":"two"}`},
		}},
		{Role: llm.RoleTool, ToolCallID: "call-1", Content: "one"},
	}
	repaired, issues := session.RepairMissingToolResults(legacy)
	if len(issues) == 0 || len(repaired) != len(legacy)+1 {
		t.Fatalf("repair = %d messages, issues=%+v; want one inserted result", len(repaired), issues)
	}
	if repaired[len(repaired)-1].ToolCallID != "call-2" || repaired[len(repaired)-1].CreatedAt != "" {
		t.Fatalf("synthetic result = %+v", repaired[len(repaired)-1])
	}
	if len(legacy) != 4 || legacy[3].ToolCallID != "call-1" {
		t.Fatalf("repair mutated legacy history: %+v", legacy)
	}

	for _, tc := range []struct {
		name string
		kind string
	}{
		{name: "codex responses", kind: "codex"},
		{name: "openai chat", kind: "openai"},
		{name: "anthropic messages", kind: "anthropic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, captured := newWireCapture(t, tc.kind)

			projection := append([]llm.Message(nil), repaired...)
			if tc.kind == "codex" {
				// This persisted fixture predates route/account binding.
				projection[2].ReasoningSignature = `{"codex":true,"model":"test-model","items":[{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"checking"}],"encrypted_content":"opaque"}]}`
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			provider := newPairingWireProvider(t, tc.kind, srv.URL)
			for i := 0; i < 2; i++ {
				var err error
				if tc.kind == "codex" {
					_, err = provider.Stream(ctx, projection, nil, func(llm.StreamChunk) {})
				} else {
					_, err = provider.Complete(ctx, projection, nil)
				}
				if err != nil {
					t.Fatalf("send %d: %v", i+1, err)
				}
			}

			bodies := captured()
			if len(bodies) != 2 {
				t.Fatalf("captured %d requests, want 2", len(bodies))
			}
			if string(bodies[0]) != string(bodies[1]) {
				t.Fatalf("serialized repaired history changed between sends:\n%s\n---\n%s", bodies[0], bodies[1])
			}
			assertWirePairing(t, tc.kind, bodies[0])
		})
	}
}

// TestPromptCacheCallObserverLeavesRequestsAlone: the call observer runs after
// an attempt, on a copy of names and numbers, so what a provider sends must be
// the same whether anybody watches or not. Devin regenerates identifiers and a
// timestamp on every request, so it has no byte comparison; the structural test
// TestCallEventHoldsNoRequestReference (internal/llm) covers it.
func TestPromptCacheCallObserverLeavesRequestsAlone(t *testing.T) {
	history := []llm.Message{
		{Role: llm.RoleSystem, Content: "system"},
		{Role: llm.RoleUser, Content: "continue"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "read", InputJSON: `{"path":"one"}`}}},
		{Role: llm.RoleTool, ToolCallID: "call-1", Content: "one"},
		{Role: llm.RoleUser, Content: "go on"},
	}
	for _, kind := range []string{"openai", "neuraldeep", "anthropic", "codex"} {
		t.Run(kind, func(t *testing.T) {
			srv, captured := newWireCapture(t, kind)
			provider := newPairingWireProvider(t, kind, srv.URL)
			send := func() {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				var err error
				if kind == "codex" {
					_, err = provider.Stream(ctx, history, nil, func(llm.StreamChunk) {})
				} else {
					_, err = provider.Complete(ctx, history, nil)
				}
				if err != nil {
					t.Fatalf("send: %v", err)
				}
			}
			var heard atomic.Int32
			remove := llm.AddCallObserver(func(ev llm.CallEvent) {
				if ev.Provider == kind {
					heard.Add(1)
				}
			})
			defer remove()
			send()
			remove()
			send()
			if heard.Load() != 1 {
				t.Fatalf("the observer heard %d attempts, want only the first", heard.Load())
			}
			bodies := captured()
			if len(bodies) != 2 || !bytes.Equal(bodies[0], bodies[1]) {
				t.Fatalf("the request changed with the observer detached (%d captured):\n%s\n---\n%s", len(bodies), bodies[0], bodies[len(bodies)-1])
			}
		})
	}

	t.Run("an agent turn", func(t *testing.T) {
		cwd, sessionDir := t.TempDir(), t.TempDir()
		turn := func(observed bool) []string {
			f := newRetryBudgetFixture(t, nil, 10, "tool", "answer")
			// One workspace for both runs: the system prompt names it.
			f.st.CWD, f.st.SessionDir = cwd, sessionDir
			// Each run is a new session on the same bundle path. The record the
			// first run left under tool_calls/ would hold its call id, and the
			// second run's call would be renamed (tool_call_ids.go).
			if err := os.RemoveAll(filepath.Join(sessionDir, "tool_calls")); err != nil {
				t.Fatal(err)
			}
			f.st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "Earlier question."})
			f.st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "Earlier answer."})
			var ticks atomic.Int64
			f.ag.clock = func() time.Time {
				return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(ticks.Add(1)) * 2 * time.Second)
			}
			var heard atomic.Int32
			if observed {
				remove := llm.AddCallObserver(func(ev llm.CallEvent) {
					if ev.Provider == "fixture" {
						heard.Add(1)
					}
				})
				defer remove()
			}
			f.run()
			if f.err != nil || f.stop != string(acp.StopReasonEndTurn) {
				t.Fatalf("stop=%s err=%v", f.stop, f.err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if want := int32(len(f.requests)); observed && heard.Load() != want {
				t.Fatalf("the observer heard %d attempts for %d requests", heard.Load(), want)
			}
			return slices.Clone(f.requests)
		}
		watched, unwatched := turn(true), turn(false)
		if len(watched) != 2 || len(unwatched) != len(watched) {
			t.Fatalf("requests: %d watched, %d unwatched, want 2 each", len(watched), len(unwatched))
		}
		for i := range watched {
			// The trailing turn context block carries a clock and is left out.
			watchedParams, watchedMessages := retryCacheRequest(t, watched[i])
			unwatchedParams, unwatchedMessages := retryCacheRequest(t, unwatched[i])
			if !reflect.DeepEqual(watchedParams, unwatchedParams) {
				t.Fatalf("request %d changed its system, tools or parameters with the observer detached", i+1)
			}
			if len(watchedMessages) != len(unwatchedMessages) {
				t.Fatalf("request %d has %d history messages watched, %d unwatched", i+1, len(watchedMessages), len(unwatchedMessages))
			}
			for j := range watchedMessages {
				if !bytes.Equal(watchedMessages[j], unwatchedMessages[j]) {
					t.Fatalf("request %d message %d changed with the observer detached:\n%s\n---\n%s", i+1, j, watchedMessages[j], unwatchedMessages[j])
				}
			}
		}
	})
}

// TestPromptCacheGoalRowFieldsStayOffTheWire: Goal and RiskAcknowledged are
// bookkeeping on a stored row (which goal was active, whether a person lifted
// the risk stop), never part of the conversation. A request for a history whose
// every row carries them must be byte-identical to the one for the same history
// without them, or a goal run would not share a prompt cache with the session
// before it. Devin regenerates identifiers on every request, so it has no byte
// comparison here; TestPromptCacheDevinIgnoresGoalRowFields (internal/llm) compares
// its system prompt and encoded prompts instead.
func TestPromptCacheGoalRowFieldsStayOffTheWire(t *testing.T) {
	const goalID = "goal_0f3a9c71d2e4"
	plain := []llm.Message{
		{Role: llm.RoleSystem, Content: "system"},
		{Role: llm.RoleUser, Content: "continue"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "read", InputJSON: `{"path":"one"}`}}},
		{Role: llm.RoleTool, ToolCallID: "call-1", Content: "one"},
		{Role: llm.RoleAssistant, Content: "done"},
	}
	stamped := slices.Clone(plain)
	for i := range stamped {
		stamped[i].Goal = goalID
		stamped[i].RiskAcknowledged = true
	}
	for _, kind := range []string{"codex", "openai", "neuraldeep", "anthropic"} {
		t.Run(kind, func(t *testing.T) {
			srv, captured := newWireCapture(t, kind)
			provider := newPairingWireProvider(t, kind, srv.URL)
			for _, history := range [][]llm.Message{plain, stamped} {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				var err error
				if kind == "codex" {
					_, err = provider.Stream(ctx, history, nil, func(llm.StreamChunk) {})
				} else {
					_, err = provider.Complete(ctx, history, nil)
				}
				cancel()
				if err != nil {
					t.Fatalf("send: %v", err)
				}
			}
			bodies := captured()
			if len(bodies) != 2 {
				t.Fatalf("captured %d requests, want 2", len(bodies))
			}
			if !bytes.Equal(bodies[0], bodies[1]) {
				t.Fatalf("the goal fields changed the request:\n%s\n---\n%s", bodies[0], bodies[1])
			}
			for _, leak := range []string{goalID, "risk_acknowledged", "RiskAcknowledged"} {
				if bytes.Contains(bodies[1], []byte(leak)) {
					t.Fatalf("the request carries %q:\n%s", leak, bodies[1])
				}
			}
		})
	}
}

// newWireCapture starts a stand-in backend of the given provider type that
// records every request body and answers it with a finished reply.
func newWireCapture(t *testing.T, kind string) (*httptest.Server, func() [][]byte) {
	t.Helper()
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			return
		}
		mu.Lock()
		bodies = append(bodies, append([]byte(nil), body...))
		mu.Unlock()
		if kind == "codex" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"done\"}\n\n")
			_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		if kind == "anthropic" {
			// Complete reads the Messages API from a stream.
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, anthropicAnswerSSE("done"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done"}}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() [][]byte {
		mu.Lock()
		defer mu.Unlock()
		return append([][]byte(nil), bodies...)
	}
}

func newPairingWireProvider(t *testing.T, kind, baseURL string) llm.Provider {
	t.Helper()
	input := llm.ProviderInput{Name: kind, Type: kind, Model: "test-model", APIKey: "test-key", BaseURL: baseURL, RetryDisabled: true}
	if kind == "neuraldeep" {
		// The hub's address is pinned; the process override is the way a stand answers it.
		t.Setenv(llm.EnvNeuralDeepBaseURL, baseURL)
	}
	if kind == "anthropic" {
		input.ReasoningEffort = "medium"
	}
	if kind == "codex" {
		home := t.TempDir()
		authPath := filepath.Join(home, "auth.json")
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10) + `}`))
		auth := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":"eyJhbGciOiJub25lIn0.%s.sig","refresh_token":"refresh","account_id":"account"}}`, payload)
		if err := os.WriteFile(authPath, []byte(auth), 0o600); err != nil {
			t.Fatal(err)
		}
		input.AuthPath = authPath
		input.NoCLILogin = true
		t.Setenv(llm.EnvCodexBaseURL, baseURL)
	}
	provider, err := llm.NewProvider(input)
	if err != nil {
		t.Fatalf("NewProvider(%s): %v", kind, err)
	}
	return provider
}

func assertWirePairing(t *testing.T, kind string, body []byte) {
	t.Helper()
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		t.Fatalf("wire body is not JSON: %v", err)
	}
	encoded, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	wire := string(encoded)
	var request struct {
		Input []struct {
			Type   string `json:"type"`
			CallID string `json:"call_id"`
			Output string `json:"output"`
		} `json:"input"`
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatal(err)
	}
	calls, results := map[string]int{}, map[string]int{}
	outputs := map[string]string{}
	answer := func(id, output string) {
		if calls[id] != 1 {
			t.Errorf("result for %q without exactly one preceding call", id)
		}
		results[id]++
		outputs[id] = output
	}
	for _, item := range request.Input {
		switch item.Type {
		case "function_call":
			calls[item.CallID]++
		case "function_call_output":
			answer(item.CallID, item.Output)
		}
	}
	for _, message := range request.Messages {
		if kind == "openai" {
			for _, call := range message.ToolCalls {
				calls[call.ID]++
			}
			if message.Role == "tool" {
				var output string
				if err := json.Unmarshal(message.Content, &output); err != nil {
					t.Fatal(err)
				}
				answer(message.ToolCallID, output)
			}
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(message.Content, &blocks); err != nil {
			t.Fatal(err)
		}
		for _, block := range blocks {
			switch block.Type {
			case "tool_use":
				calls[block.ID]++
			case "tool_result":
				var content string
				if err := json.Unmarshal(block.Content, &content); err != nil {
					var parts []struct {
						Text string `json:"text"`
					}
					if err := json.Unmarshal(block.Content, &parts); err != nil {
						t.Fatal(err)
					}
					for _, part := range parts {
						content += part.Text
					}
				}
				answer(block.ToolUseID, content)
			}
		}
	}
	if len(calls) != 2 || len(results) != 2 {
		t.Fatalf("calls=%v results=%v", calls, results)
	}
	for _, id := range []string{"call-1", "call-2"} {
		if calls[id] != 1 || results[id] != 1 {
			t.Errorf("%s: calls=%v results=%v", kind, calls, results)
		}
	}
	if outputs["call-1"] != "one" || !strings.Contains(outputs["call-2"], "may or may not have run") {
		t.Errorf("%s result contents changed: %v", kind, outputs)
	}
	if kind == "codex" && (strings.Contains(wire, `"type":"reasoning"`) || strings.Contains(wire, "opaque")) {
		t.Error("Codex forwarded an unbound legacy reasoning item")
	}
	if kind != "codex" && !strings.Contains(wire, "checking") {
		t.Errorf("%s wire lost assistant reasoning: %s", kind, wire)
	}
	if !strings.Contains(wire, "no result was recorded") {
		t.Errorf("%s wire lost repaired result: %s", kind, wire)
	}
}

// Use the real listing decoder and serializer without contacting a backend.
func TestPromptCacheReadGrepEvictionWire(t *testing.T) {
	at, below := 0, 1
	for _, tc := range []struct {
		name, metadata                 string
		explicit, force, disabled, age bool
		boundary                       *int
	}{
		{name: "explicit below", explicit: true},
		{name: "catalog window is not an age budget", metadata: `"context_window": 32768, "context_length": 1`, age: true},
		{name: "configured just below threshold", boundary: &below},
		{name: "configured at threshold", boundary: &at, age: true},
		{name: "ceiling only", metadata: `"max_context_tokens": 32768, "max_context_window": 872000`, age: true},
		{name: "ceiling field only", metadata: `"max_context_window": 872000`, age: true},
		{name: "different listed model", age: true},
		{name: "forced overflow below configured gate", explicit: true, force: true, age: true},
		{name: "disabled even on overflow", explicit: true, force: true, disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, bodies := newWireCapture(t, "codex")
			var response atomic.Value
			models := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, response.Load().(string))
			}))
			defer models.Close()
			keep, minBytes, start, enabled := 2, 10, 50, !tc.disabled
			cfg := &config.Config{
				Providers: []config.ProviderConfig{{Name: "local", Type: "openai", APIBase: models.URL, APIKey: "fixture"}},
				Models:    []config.ModelEntry{{Model: "local/test-model"}},
				Agent:     config.Agent{Model: "local/test-model"},
				Compaction: config.Compaction{ResultEviction: config.ResultEviction{
					Enabled: &enabled, KeepRecent: &keep, MinResultBytes: &minBytes, StartPercent: &start,
				}},
			}
			if tc.explicit {
				cfg.Models[0].MaxContextTokens = 32768
			}
			mgr := session.NewManager(cfg, nil, nil, slog.New(slog.DiscardHandler), testCWD, nil)
			st := mgr.NewEphemeralState()
			st.CWD = testCWD
			ag := NewAgent(cfg, st, nil, nil)
			ag.evictionForced = tc.force
			provider := newPairingWireProvider(t, "codex", wire.URL)
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "Inspect the sources."})
			for i := range keep + resultEvictionBatch {
				id, path := fmt.Sprintf("r%d", i), fmt.Sprintf("pkg%d/parse.go", i)
				var result llm.Message
				if i%2 == 0 {
					st.AddMessage(asstRead(id, path, 0, 0, false))
					result = toolResult(id, bigBody(id))
				} else {
					st.AddMessage(asstGrep(id, "parser", path, false))
					result = toolResult(id, grepBody("parser", path))
				}
				result.FileObservationPaths = &[]string{absPath(path, testCWD)}
				st.AddMessage(result)
			}
			st.AddMessage(asstWrite("failed", "write", "pkg0/parse.go"))
			st.AddMessage(toolResult("failed", "permission denied by user"))
			st.AddMessage(asstWrite("write", "write", "pkg4/parse.go"))
			write := toolResult("write", "Wrote pkg4/parse.go")
			readPaths := []string{absPath("pkg4/parse.go", testCWD)}
			write.FileMutationPaths = &readPaths
			st.AddMessage(write)
			st.AddMessage(asstWrite("edit", "write", "pkg5/parse.go"))
			edit := toolResult("edit", "Wrote pkg5/parse.go")
			grepPaths := []string{absPath("pkg5/parse.go", testCWD)}
			edit.FileMutationPaths = &grepPaths
			st.AddMessage(edit)

			history, rev := st.GetMessages(), st.MessagesRev()
			system := "Read the project files before making changes."
			req := ag.buildMessages(system)
			conv := conversationTokens(req[1:], false)
			overhead := session.EstimateContextTokens(system)
			st.SetLastContextBreakdown(&session.ContextBreakdown{Conversation: conv, EstimatedTotal: conv + overhead})
			metadata := tc.metadata
			if tc.boundary != nil {
				cfg.Models[0].MaxContextTokens = 2*(conv+overhead) + *tc.boundary
			}
			if metadata == "" {
				response.Store(`{"data":[{"id":"other","context_window":32768}]}`)
			} else {
				response.Store(fmt.Sprintf(`{"data":[{"id":"test-model",%s}]}`, metadata))
			}
			st.AwaitContextWindow(t.Context(), cfg, cfg.Agent.Model)
			if _, err := provider.Complete(t.Context(), ag.prunedForLLM(req), nil); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(st.GetMessages(), history) || st.MessagesRev() != rev {
				t.Fatal("projection changed stored history")
			}
			var sent struct {
				Input []struct {
					Type   string
					CallID string `json:"call_id"`
					Output string
				}
			}
			if err := json.Unmarshal(bodies()[0], &sent); err != nil {
				t.Fatal(err)
			}
			if len(sent.Input) != len(history) {
				t.Fatalf("wire entries = %d, want %d", len(sent.Input), len(history))
			}
			for i := 1; i < len(history); i += 2 {
				call, out := sent.Input[i], sent.Input[i+1]
				result := history[i+1]
				if call.Type != "function_call" || out.Type != "function_call_output" || call.CallID != result.ToolCallID || out.CallID != result.ToolCallID {
					t.Fatalf("missing or unpaired call/result for %s", result.ToolCallID)
				}
				switch {
				case !tc.disabled && (out.CallID == "r4" || out.CallID == "r5"):
					if !evicted(out.Output) || !strings.Contains(out.Output, "was modified") {
						t.Errorf("%s: wanted a stale placeholder, got %.100q", out.CallID, out.Output)
					}
				case tc.age && i < 1+2*resultEvictionBatch:
					if !evicted(out.Output) || !strings.Contains(out.Output, "not marked as useful") {
						t.Errorf("%s: wanted age eviction, got %.100q", out.CallID, out.Output)
					}
				default:
					if out.Output != result.Content {
						t.Errorf("%s changed: %.100q", out.CallID, out.Output)
					}
				}
			}
		})
	}
}

func TestPromptCacheObservedMutationWire(t *testing.T) {
	s := &hooksFeatureState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for _, h := range []struct{ event, matcher, output string }{
		{hooks.EventPreToolUse, "write", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"path":"actual.txt","content":"changed"}}}`},
		{hooks.EventPreToolUse, "touch", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"fixture"}}`},
		{hooks.EventToolExecute, "rm", `{"hookSpecificOutput":{"hookEventName":"ToolExecute","handled":true,"toolResult":"removed fixture"}}`},
	} {
		if err := s.addHook(h.event, h.matcher, hooktest.Handler("text", h.output)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.agentSession(); err != nil {
		t.Fatal(err)
	}
	s.cfg.Models[0].MaxContextTokens = 1000000
	minBytes := 0
	s.cfg.Compaction.ResultEviction.MinResultBytes = &minBytes
	for _, path := range []string{"original.txt", "actual.txt", "move-src.txt", "move-dst.txt", "blocked.txt", "external.txt", "missing.txt", "legacy.txt", "partial-src.txt", "partial-dst.txt"} {
		if err := os.WriteFile(filepath.Join(s.cwd, path), []byte("before\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		s.sess.AddMessage(asstRead("read-"+path, path, 0, 0, true))
		observation := toolResult("read-"+path, "original contents of "+path)
		observation.FileObservationPaths = &[]string{filepath.Join(s.cwd, path)}
		s.sess.AddMessage(observation)
	}
	s.sess.AddMessage(asstGrep("grep", "before", "actual.txt", true))
	grep := toolResult("grep", filepath.Join(s.cwd, "actual.txt")+":1:before")
	grep.FileObservationPaths = &[]string{filepath.Join(s.cwd, "actual.txt")}
	s.sess.AddMessage(grep)
	// The hook changes the path of write; patch then changes that same file.
	patch, err := json.Marshal(map[string]string{"path": "actual.txt", "patch": "@@ -1 +1 @@\n-changed\n+patched\n"})
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []llm.Message{
		{ToolCalls: []llm.ToolCall{{ID: "redirect", Name: "write", InputJSON: `{"path":"original.txt","content":"wrong"}`}}},
		{ToolCalls: []llm.ToolCall{{ID: "patch", Name: "apply_patch", InputJSON: string(patch)}}},
		asstMove("move", "move-src.txt", "move-dst.txt"), asstWrite("blocked", "touch", "blocked.txt"), asstWrite("handled", "rm", "external.txt"),
	} {
		if err := s.runTurn(call.ToolCalls[0]); err != nil {
			t.Fatal(err)
		}
	}
	s.sess.AddMessage(asstWrite("legacy", "write", "legacy.txt"))
	s.sess.AddMessage(toolResult("legacy", "written without execution evidence"))
	snapshot, err := s.store.ReadSnapshot(s.sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Resolve the workspace, not the files: move has removed move-src.txt.
	resolvedCWD, err := filepath.EvalSymlinks(s.cwd)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][]string{
		"redirect": {"actual.txt"}, "patch": {"actual.txt"},
		"move": {"move-src.txt", "move-dst.txt"}, "blocked": {}, "handled": {},
	} {
		var paths *[]string
		for _, msg := range snapshot.Messages {
			if msg.ToolCallID == id {
				paths = msg.FileMutationPaths
				break
			}
		}
		if paths == nil {
			t.Errorf("%s: missing mutation evidence after disk reload", id)
			continue
		}
		if len(want) == 0 {
			if !reflect.DeepEqual(*paths, want) {
				t.Errorf("%s: mutation evidence = %#v, want explicit empty slice", id, *paths)
			}
			continue
		}
		allowed := make(map[string]string, 2*len(want))
		for _, name := range want {
			allowed[filepath.Join(s.cwd, name)] = name
			allowed[filepath.Join(resolvedCWD, name)] = name
		}
		seen := make(map[string]bool, len(want))
		for _, path := range *paths {
			name, ok := allowed[path]
			if !ok {
				t.Errorf("%s: unexpected or duplicate mutation path %q", id, path)
				continue
			}
			delete(allowed, path)
			seen[name] = true
		}
		for _, name := range want {
			if !seen[name] {
				t.Errorf("%s: no mutation evidence for %q after disk reload: %q", id, name, *paths)
			}
		}
	}
	read, err := os.ReadFile(filepath.Join(s.cwd, "actual.txt"))
	if err != nil || strings.TrimSpace(string(read)) != "patched" {
		t.Fatalf("built-in tools did not modify the effective path: %q, %v", read, err)
	}
	replay := &session.State{CWD: s.cwd}
	for _, msg := range snapshot.Messages {
		replay.AddMessage(msg)
	}
	ag := NewAgent(s.cfg, replay, s.client, nil)
	// The fs tests inject unlink failure after the copy; exercise the
	// resulting partial evidence and error at the serialization boundary.
	partial := asstMove("partial", "partial-src.txt", "partial-dst.txt")
	replay.AddMessage(partial)
	ag.callMutationPaths = []string{filepath.Join(s.cwd, "partial-dst.txt")}
	replay.AddMessage(ag.callResultMessage(partial.ToolCalls[0], "", errors.New("fixture unlink failure"), ""))
	// An interrupted write is repaired for the provider, not treated as proof.
	replay.AddMessage(asstWrite("missing", "write", "missing.txt"))
	wire, bodies := newWireCapture(t, "codex")
	provider := newPairingWireProvider(t, "codex", wire.URL)
	if _, err := provider.Complete(t.Context(), withToolRules(ag.prunedForLLM(ag.buildMessages("fixture"))), nil); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Input []struct {
			Type   string
			CallID string `json:"call_id"`
			Output string
		}
	}
	raw := bodies()[0]
	if err := json.Unmarshal(raw, &sent); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("file_mutation_paths")) {
		t.Fatal("local mutation evidence leaked to provider")
	}
	outputs := map[string]string{}
	for _, item := range sent.Input {
		if item.Type == "function_call_output" {
			outputs[item.CallID] = item.Output
		}
	}
	if outputs["partial"] != "error: fixture unlink failure" {
		t.Fatal("partial move error was lost on the wire")
	}
	if !strings.Contains(outputs["missing"], "no result was recorded") {
		t.Fatal("missing result was not repaired on the wire")
	}
	for _, id := range []string{"read-actual.txt", "read-move-src.txt", "read-move-dst.txt", "read-partial-dst.txt", "grep"} {
		if got := outputs[id]; !evicted(got) || !strings.Contains(got, "was modified") {
			t.Errorf("%s should be stale: %q", id, got)
		}
	}
	for _, path := range []string{"original.txt", "blocked.txt", "external.txt", "missing.txt", "legacy.txt", "partial-src.txt"} {
		if got := outputs["read-"+path]; got != "original contents of "+path {
			t.Errorf("%s should survive: %q", path, got)
		}
	}
}

func TestPromptCacheAgeEvictionDoesNotTrustPrimaryOnFallback(t *testing.T) {
	base := "http://unused.invalid"
	cfg := &config.Config{
		Agent:     config.Agent{Model: "fixture/primary"},
		Providers: []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: base, APIKey: "fixture"}},
		Models:    []config.ModelEntry{{Model: "fixture/primary"}, {Model: "fixture/fallback", MaxContextTokens: 512}},
	}
	mgr := session.NewManager(cfg, nil, nil, slog.New(slog.DiscardHandler), testCWD, nil)
	mgr.SetContextWindowLister(func(_ context.Context, _ llm.ProviderInput) ([]llm.ModelEntry, error) {
		return []llm.ModelEntry{{ID: "primary", ContextWindow: 128000}}, nil
	}, nil)
	st := mgr.NewEphemeralState()
	st.CWD = testCWD
	st.AwaitContextWindow(t.Context(), cfg, cfg.Agent.Model)
	ag := NewAgent(cfg, st, nil, nil)
	primary, fallback := &scriptedProvider{}, &scriptedProvider{}
	ag.SetProviderFactory(func(in llm.ProviderInput) (llm.Provider, error) {
		if in.Model == "fallback" {
			return fallback, nil
		}
		return primary, nil
	})
	hist := listingGateHistory()
	for _, explicit := range []bool{false, true} {
		if explicit {
			cfg.Models[0].MaxContextTokens = 128000
		}
		for _, fallbacks := range [][]string{nil, {"fixture/unknown"}, {"fixture/fallback"}} {
			ag.subagent = &session.SubagentMeta{FallbackModels: fallbacks}
			tr, err := ag.getProvider(string(session.ModeAgent))
			if err != nil {
				t.Fatal(err)
			}
			ag.evictionTransport = &tr
			want := !explicit || slices.Contains(fallbacks, "fixture/fallback")
			projected := ag.prunedForLLM(hist)
			if got := evicted(contentByID(projected, "r0")); got != want {
				t.Errorf("explicit=%t, fallbacks=%v: age eviction=%t, want %t", explicit, fallbacks, got, want)
			}
			if slices.Contains(fallbacks, "fixture/fallback") {
				primary.fail = func(int) (string, error) { return "", errors.New("fixture primary unavailable") }
				if _, err := tr.provider.Stream(t.Context(), projected, nil, nil); err != nil {
					t.Fatal(err)
				}
				if n := len(fallback.requests); n == 0 || !evicted(contentByID(fallback.requests[n-1], "r0")) {
					t.Fatal("fallback received the primary's optimistic projection")
				}
			}
			if evicted(contentByID(projected, "g0")) {
				t.Error("fallback guard changed listing gate")
			}
		}
	}
}

func TestPromptCacheObservationAliasesSurviveReplay(t *testing.T) {
	for _, tool := range []string{"read", "grep"} {
		for _, tc := range []struct {
			name, observe, write             string
			retarget, missing, unlink, stale bool
		}{
			{name: "observe alias, write target", observe: "alias.txt", write: "real.txt", stale: true},
			{name: "observe target, write alias", observe: "real.txt", write: "alias.txt", stale: true},
			{name: "old target after retarget", observe: "alias.txt", write: "real.txt", retarget: true, stale: true},
			{name: "new target after retarget", observe: "alias.txt", write: "other.txt", retarget: true},
			{name: "replace alias entry", observe: "alias.txt", write: "alias.txt", unlink: true, stale: true},
			{name: "drop alias without touching target", observe: "real.txt", write: "alias.txt", unlink: true},
			{name: "missing observation", observe: "absent.txt", write: "absent.txt", missing: true},
		} {
			t.Run(tool+"/"+tc.name, func(t *testing.T) {
				s := &hooksFeatureState{}
				if err := s.reset(); err != nil {
					t.Fatal(err)
				}
				defer s.close()
				if err := s.agentSession(); err != nil {
					t.Fatal(err)
				}
				s.cfg.Models[0].MaxContextTokens = 1000000
				minBytes := 0
				s.cfg.Compaction.ResultEviction.MinResultBytes = &minBytes
				for _, name := range []string{"real.txt", "other.txt"} {
					if err := os.WriteFile(filepath.Join(s.cwd, name), []byte("fixture observation\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				alias := filepath.Join(s.cwd, "alias.txt")
				if err := os.Symlink("real.txt", alias); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
				observation := asstRead("observe", tc.observe, 0, 0, true)
				if tool == "grep" {
					observation = asstGrep("observe", "fixture", tc.observe, true)
				}
				if err := s.runTurn(observation.ToolCalls[0]); err != nil {
					t.Fatal(err)
				}
				original := s.lastResult
				if tc.missing == strings.Contains(original, "fixture observation") {
					t.Fatalf("unexpected observation: %q", original)
				}
				if tc.retarget {
					if err := os.Remove(alias); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink("other.txt", alias); err != nil {
						t.Fatal(err)
					}
				}
				mutation := asstWrite("mutate", "rm", tc.write)
				if !tc.unlink {
					args, err := json.Marshal(map[string]string{"path": tc.write, "content": "updated\n"})
					if err != nil {
						t.Fatal(err)
					}
					mutation.ToolCalls[0] = llm.ToolCall{ID: "mutate", Name: "write", InputJSON: string(args)}
				}
				if err := s.runTurn(mutation.ToolCalls[0]); err != nil {
					t.Fatal(err)
				}
				snapshot, err := s.store.ReadSnapshot(s.sess.ID)
				if err != nil {
					t.Fatal(err)
				}
				replay := &session.State{CWD: s.cwd}
				for _, msg := range snapshot.Messages {
					replay.AddMessage(msg)
				}
				ag := NewAgent(s.cfg, replay, s.client, nil)
				projected := withToolRules(ag.prunedForLLM(ag.buildMessages("fixture")))
				if issues := session.ValidateToolPairing(projected); len(issues) != 0 {
					t.Fatalf("projection broke tool pairing: %v", issues)
				}
				for _, msg := range projected {
					if msg.FileObservationPaths != nil {
						t.Fatal("local observation evidence escaped the send boundary")
					}
				}
				got := contentByID(projected, "observe")
				if tc.stale {
					if !evicted(got) || !strings.Contains(got, "was modified") {
						t.Fatalf("expected stale, got %q", got)
					}
				} else if got != original {
					t.Fatalf("untouched result changed: %q, want %q", got, original)
				}
			})
		}
	}
}

func TestPromptCacheMkdirTouchInvalidateCanonicalObservations(t *testing.T) {
	for _, tc := range []struct {
		name, tool, path          string
		terminal, existing, stale bool
	}{
		{name: "mkdir direct", tool: "mkdir", path: "real/new", stale: true},
		{name: "mkdir aliased parent", tool: "mkdir", path: "alias/new/nested", stale: true},
		{name: "mkdir existing terminal alias", tool: "mkdir", path: "alias"},
		{name: "touch direct", tool: "touch", path: "real/new", stale: true},
		{name: "touch aliased parent", tool: "touch", path: "alias/new", stale: true},
		{name: "touch terminal alias", tool: "touch", path: "leaf", terminal: true, existing: true, stale: true},
		{name: "touch dangling terminal alias", tool: "touch", path: "leaf", terminal: true, stale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &hooksFeatureState{}
			if err := s.reset(); err != nil {
				t.Fatal(err)
			}
			defer s.close()
			if err := s.agentSession(); err != nil {
				t.Fatal(err)
			}
			s.cfg.Models[0].MaxContextTokens = 1000000
			minBytes := 0
			s.cfg.Compaction.ResultEviction.MinResultBytes = &minBytes
			real := filepath.Join(s.cwd, "real")
			if err := os.Mkdir(real, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(real, "fixture.txt"), []byte("fixture observation\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, filepath.Join(s.cwd, "alias")); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			if tc.terminal {
				target := filepath.Join(real, "new")
				if tc.existing {
					target = filepath.Join(real, "fixture.txt")
				}
				if err := os.Symlink(target, filepath.Join(s.cwd, "leaf")); err != nil {
					t.Fatal(err)
				}
			}
			for _, observation := range []llm.Message{asstRead("observe-read", "real", 0, 0, false), asstGrep("observe-grep", "fixture", "real", false)} {
				if err := s.runTurn(observation.ToolCalls[0]); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(s.lastResult, "fixture") {
					t.Fatalf("observation failed: %q", s.lastResult)
				}
			}
			if err := s.runTurn(asstWrite("mutate", tc.tool, tc.path).ToolCalls[0]); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(s.lastResult, "error:") {
				t.Fatalf("mutation failed: %q", s.lastResult)
			}
			ag := NewAgent(s.cfg, s.sess, s.client, nil)
			history := ag.buildMessages("fixture")
			if ag.evictionDue(history) {
				t.Fatal("fixture must remain below threshold")
			}
			projected := withToolRules(ag.prunedForLLM(history))
			for _, id := range []string{"observe-read", "observe-grep"} {
				got := contentByID(projected, id)
				if staled := evicted(got) && strings.Contains(got, "was modified"); staled != tc.stale || got == "" {
					t.Errorf("%s: stale=%t, want %t; got %q", id, staled, tc.stale, got)
				}
			}
			for _, m := range projected {
				if m.FileMutationPaths != nil || m.FileObservationPaths != nil {
					t.Fatal("local filesystem evidence escaped the send boundary")
				}
			}
		})
	}
}
