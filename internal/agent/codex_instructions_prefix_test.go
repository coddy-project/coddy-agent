package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// Run the actual agent, suggestion and compaction over a scripted Codex SSE
// backend. Compare serialized input items only over the part each call reuses.
func TestPromptCacheCodexGatewayMainAndSideCalls(t *testing.T) {
	type capture struct {
		sessionID string
		body      []byte
	}
	var mu sync.Mutex
	var requests []capture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-5.6","visibility":"list","supported_reasoning_levels":[{"effort":"high"}]}]}`)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("capture request: %v", err)
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, capture{r.Header.Get("session_id"), body})
		step := len(requests)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if step == 1 {
			_, _ = io.WriteString(w, `data: {"type":"response.output_item.done","item":{"type":"reasoning","id":"rs_fixture","summary":[],"encrypted_content":"fixture-reasoning"}}`+"\n\n")
			_, _ = io.WriteString(w, `data: {"type":"response.output_item.done","item":{"type":"function_call","call_id":"call_fixture","name":"read","arguments":"{\"path\":\"sample.txt\"}"}}`+"\n\n")
		} else {
			answer := "Fixture summary"
			switch step {
			case 2:
				answer = "I found the marker."
			case 3:
				answer = "The fixture is ready."
			case 4:
				answer = "run the tests"
			}
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", answer)
		}
		_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"status":"completed"}}`+"\n\n")
	}))
	t.Cleanup(srv.Close)

	t.Setenv(llm.EnvCodexBaseURL, srv.URL)
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", t.TempDir())
	const provider = "fixture"
	writeAgentCodexCredential(t, home, provider)
	const marker = "wire-fixture-read-marker"
	if err := os.WriteFile(filepath.Join(cwd, "sample.txt"), []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	on, off, one, zero := true, false, 1, 0
	model := provider + "/gpt-5.6"
	cfg := &config.Config{
		Paths:      config.Paths{Home: home, CWD: cwd},
		Providers:  []config.ProviderConfig{{Name: provider, Type: "codex", Proxy: "none", UsageLimitsPanel: &off}},
		Models:     []config.ModelEntry{{Model: model, MaxTokens: 4096, MaxContextTokens: 128000, ReasoningDefault: "high"}},
		Agent:      config.Agent{Model: model, MaxTurns: 4, LLMRetryMax: &zero, PromptSuggestions: &on},
		Tools:      config.Tools{PermissionMode: config.PermModeBypass},
		Compaction: config.Compaction{KeepRecentTurns: &one, AutoEnabled: &off},
	}
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		return NewAgent(cfg, st, sender, nil).Run(ctx, prompt)
	}
	mgr := session.NewManager(cfg, resumePermissionSender{}, runner, slog.Default(), cwd, nil)
	t.Cleanup(mgr.CloseMCP)
	created, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Read sample.txt.", "Confirm the fixture is ready."} {
		if _, err := mgr.HandleSessionPromptWithSender(t.Context(), acp.SessionPromptParams{
			SessionID: created.SessionID, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
		}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	st := mgr.SessionByID(created.SessionID)
	before := st.MessagesRev()
	if text, err := mgr.GeneratePromptSuggestion(t.Context(), created.SessionID); err != nil || text != "run the tests" {
		t.Fatalf("suggestion = %q, %v", text, err)
	}
	if st.MessagesRev() != before {
		t.Fatal("suggestion persisted to the transcript")
	}
	ag := NewAgent(cfg, st, resumePermissionSender{}, nil)
	if _, err := ag.CompactSession(t.Context(), CompactOptions{}); err != nil {
		t.Fatalf("cached compaction: %v", err)
	}
	// Force the existing standalone fallback, which must also use Codex's
	// serializer, but sends its own instructions/transcript and no tools.
	st.SetTurnSend(session.TurnSend{})
	if _, err := ag.CompactSession(t.Context(), CompactOptions{Force: true}); err != nil {
		t.Fatalf("standalone compaction: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 6 {
		t.Fatalf("got %d requests, want two first-turn steps, second turn, suggestion, cached and standalone compactions", len(requests))
	}
	var inputs [][]json.RawMessage
	var options []map[string]json.RawMessage
	for _, req := range requests {
		var fields map[string]json.RawMessage
		var items []json.RawMessage
		if err := json.Unmarshal(req.body, &fields); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(fields["input"], &items); err != nil || len(items) == 0 {
			t.Fatalf("invalid input: %v", err)
		}
		if gjson.ParseBytes(fields["instructions"]).Str == "" || gjson.GetBytes(items[0], "role").Str == "developer" {
			t.Fatal("custom gateway did not retain top-level instructions")
		}
		inputs = append(inputs, items)
		delete(fields, "input")
		options = append(options, fields)
	}
	if requests[0].sessionID == "" {
		t.Fatal("main request has no session_id")
	}
	for i := 1; i < 5; i++ {
		if requests[i].sessionID != requests[0].sessionID || !reflect.DeepEqual(options[i], options[0]) {
			t.Fatalf("request %d changed the main session ID or non-input wire fields", i)
		}
	}
	if len(options[0]["tools"]) == 0 || !bytes.Contains(options[0]["tools"], []byte(`"name":"read"`)) {
		t.Fatal("main and cached calls did not carry the read tool")
	}
	if _, hasTools := options[5]["tools"]; hasTools {
		t.Fatal("standalone compaction unexpectedly kept tool definitions")
	}
	if bytes.Equal(options[0]["instructions"], options[5]["instructions"]) {
		t.Fatal("standalone compaction reused the main instructions")
	}

	text := func(item json.RawMessage) string { return gjson.GetBytes(item, "content.0.text").Str }
	role := func(item json.RawMessage) string { return gjson.GetBytes(item, "role").Str }
	checkPrefix := func(want, got []json.RawMessage) {
		t.Helper()
		if len(got) < len(want) || !reflect.DeepEqual(want, got[:len(want)]) {
			t.Fatalf("expected %d unchanged input items, got %d items with a different prefix", len(want), len(got))
		}
	}
	first, toolStep, main, suggestion, compact := inputs[0], inputs[1], inputs[2], inputs[3], inputs[4]
	for _, req := range [][]json.RawMessage{first, toolStep, main} {
		if !strings.HasPrefix(text(req[len(req)-1]), turnContextOpenTag) {
			t.Fatal("fixture did not exercise the main request-only runtime tail")
		}
	}
	firstHistory := first[:len(first)-1]
	checkPrefix(firstHistory, toolStep)
	if len(toolStep) != len(firstHistory)+4 {
		t.Fatal("expected reasoning, tool call, result and a new runtime tail after the first request's history")
	}
	chain := toolStep[len(firstHistory):]
	if gjson.GetBytes(chain[0], "encrypted_content").Str != "fixture-reasoning" ||
		gjson.GetBytes(chain[1], "type").Str != "function_call" || gjson.GetBytes(chain[1], "call_id").Str != "call_fixture" ||
		gjson.GetBytes(chain[2], "type").Str != "function_call_output" || gjson.GetBytes(chain[2], "call_id").Str != "call_fixture" ||
		!strings.Contains(gjson.GetBytes(chain[2], "output").Str, marker) {
		t.Fatal("second Codex request lost the reasoning or paired result of the executed read")
	}

	mainHistory := main[:len(main)-1]
	checkPrefix(mainHistory, suggestion)
	if len(suggestion) != len(mainHistory)+2 || role(suggestion[len(mainHistory)]) != "assistant" || text(suggestion[len(mainHistory)]) != "The fixture is ready." ||
		role(suggestion[len(suggestion)-1]) != "user" || !strings.Contains(text(suggestion[len(suggestion)-1]), "SUGGESTION MODE") {
		t.Fatal("suggestion must replace the runtime tail with the final answer and its own brief")
	}
	// The second turn's prompt and runtime tail are not part of the fold.
	folded := toolStep[:len(toolStep)-1]
	checkPrefix(folded, main)
	if len(mainHistory) != len(folded)+2 || role(mainHistory[len(folded)]) != "assistant" || text(mainHistory[len(folded)]) != "I found the marker." ||
		role(mainHistory[len(folded)+1]) != "user" || text(mainHistory[len(folded)+1]) != "Confirm the fixture is ready." {
		t.Fatal("main history does not end with the first answer and the second user prompt")
	}
	folded = main[:len(folded)+1]
	checkPrefix(folded, compact)
	if len(compact) != len(folded)+1 || role(compact[len(folded)]) != "user" || !strings.HasPrefix(text(compact[len(folded)]), cachedCompactionMarker) {
		t.Fatal("cached compaction must stop at the first answer, then append only its own brief")
	}
}

func writeAgentCodexCredential(t *testing.T, home, provider string) {
	t.Helper()
	path := config.CodexAuthPath(home, provider)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	claims := fmt.Sprintf(`{"exp":%d,"sub":"fixture-user","https://api.openai.com/auth":{"chatgpt_account_id":"fixture-account"}}`, time.Now().Add(time.Hour).Unix())
	token := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
	auth := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q,"account_id":"fixture-account"}}`, token)
	if err := os.WriteFile(path, []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
}
