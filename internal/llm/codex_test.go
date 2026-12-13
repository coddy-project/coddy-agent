package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// sse writes one Server-Sent Event with the given type and JSON data payload.
func sse(w io.Writer, eventType string, data map[string]any) {
	data["type"] = eventType
	b, _ := json.Marshal(data)
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, b)
}

// sseCompleted ends a scripted Codex response the way the backend does, with
// the terminal event a stream needs to count as a whole answer.
func sseCompleted(w io.Writer) {
	sse(w, "response.completed", map[string]any{"response": map[string]any{"status": "completed"}})
}

// newCodexTestProvider wires a codex provider at a fake backend with a valid
// on-disk credential so no token refresh is attempted.
func newCodexTestProvider(t *testing.T, baseURL string) *codexProvider {
	t.Helper()
	dir := t.TempDir()
	path := writeCodexAuth(t, dir, codexAuthFile{
		AuthMode: codexAuthModeChatGPT,
		Tokens: codexTokens{
			AccessToken:  makeJWT(time.Now().Add(time.Hour)),
			RefreshToken: "rt",
			AccountID:    "acct-1",
		},
	})
	// A non-zero generic max token limit must still be omitted from the Codex
	// request because its Responses endpoint rejects max_output_tokens.
	hc, err := HTTPClientForProviderProxy("none")
	if err != nil {
		t.Fatal(err)
	}
	p := newCodexProvider("gpt-5.6", path, true, baseURL, hc, 4096, "")
	return p
}

func TestPromptCacheCodexSessionIDWire(t *testing.T) {
	jwt := func(user, account string, lifetime time.Duration) string {
		claims := fmt.Sprintf(`"exp":%d,"sub":%q`, time.Now().Add(lifetime).Unix(), user)
		if account != "" {
			claims += fmt.Sprintf(`,"https://api.openai.com/auth":{"chatgpt_account_id":%q}`, account)
		}
		claims = "{" + claims + "}"
		return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
	}
	ids := make(chan string, 1)
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("session_id")
		if !uuid.MatchString(id) || r.Header.Get("session-id") != "" {
			t.Errorf("unexpected session header: session_id=%q, session-id=%q", id, r.Header.Get("session-id"))
		}
		ids <- id
		w.Header().Set("Content-Type", "text/event-stream")
		sseCompleted(w)
	})
	backend := httptest.NewServer(handler)
	t.Cleanup(backend.Close)
	t.Setenv(EnvCodexBaseURL, backend.URL)

	dir := t.TempDir()
	auth := codexAuthFile{AuthMode: codexAuthModeChatGPT, Tokens: codexTokens{
		AccessToken: jwt("user-1", "acct-1", time.Hour), RefreshToken: "old-refresh", AccountID: "acct-1",
	}}
	in := ProviderInput{
		Type: "codex", Name: "work", Model: "gpt-5.6", SessionID: "sess_test",
		AuthPath: writeCodexAuth(t, dir, auth), ProxyURL: "none", NoCLILogin: true, RetryDisabled: true,
	}
	build := func(in ProviderInput) Provider {
		t.Helper()
		p, err := NewProvider(in)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	send := func(p Provider) string {
		t.Helper()
		if _, err := p.Complete(t.Context(), []Message{{Role: RoleUser, Content: "hello"}}, nil); err != nil {
			t.Fatal(err)
		}
		return <-ids
	}
	first := build(in)
	want := send(first)
	if got := send(build(in)); got != want {
		t.Errorf("reconstructed provider sent %q, want %q", got, want)
	}
	// Simulate token rotation without a refresh call.
	auth.Tokens.AccessToken = jwt("user-1", " acct-1 ", 2*time.Hour)
	writeCodexAuth(t, dir, auth)
	if got := send(build(in)); got != want {
		t.Errorf("after token rotation got %q, want %q", got, want)
	}
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *ProviderInput)
	}{
		{"conversation", func(t *testing.T, p *ProviderInput) { p.SessionID = "sess_other" }},
		{"profile", func(t *testing.T, p *ProviderInput) { p.Name = "other" }},
		{"credential file", func(t *testing.T, p *ProviderInput) { p.AuthPath = writeCodexAuth(t, t.TempDir(), auth) }},
		{"endpoint", func(t *testing.T, _ *ProviderInput) { t.Setenv(EnvCodexBaseURL, backend.URL+"/other") }},
		{"proxy", func(t *testing.T, p *ProviderInput) { p.ProxyURL = backend.URL }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := in
			tc.change(t, &other)
			if got := send(build(other)); got == want {
				t.Errorf("distinct %s reused %q", tc.name, got)
			}
		})
	}
	t.Run("user in same workspace", func(t *testing.T) {
		other := auth
		other.Tokens.AccessToken = jwt("user-2", "acct-1", time.Hour)
		writeCodexAuth(t, dir, other)
		defer writeCodexAuth(t, dir, auth)
		if got := send(first); got == want || got != send(build(in)) {
			t.Error("switching users within one workspace must change the stable ID")
		}
	})
	t.Run("CLI fallback", func(t *testing.T) {
		cliDir := t.TempDir()
		t.Setenv("CODEX_HOME", cliDir)
		cliPath := writeCodexAuth(t, cliDir, auth)
		other := in
		other.AuthPath = filepath.Join(t.TempDir(), "auth.json")
		other.NoCLILogin = false
		viaCLI := build(other)
		direct := other
		direct.AuthPath = cliPath
		id := send(viaCLI)
		if id != send(build(direct)) {
			t.Error("fallback must bind to the actual CLI credential file")
		}
		writeCodexAuth(t, filepath.Dir(other.AuthPath), auth)
		if got := send(viaCLI); got == id || got != send(build(other)) {
			t.Error("switch to the managed file must yield its own stable ID")
		}
	})
	t.Run("inherited proxy", func(t *testing.T) {
		other := in
		other.ProxyURL = "inherit"
		proxy := httptest.NewServer(handler)
		defer proxy.Close()
		a, err := url.Parse(backend.URL)
		if err != nil {
			t.Fatal(err)
		}
		b, err := url.Parse(proxy.URL)
		if err != nil {
			t.Fatal(err)
		}
		standInEnvironmentProxy(t, func(*http.Request) (*url.URL, error) { return a, nil })
		id := send(build(other))
		if send(build(other)) != id {
			t.Error("same inherited route must keep its ID")
		}
		explicit := other
		explicit.ProxyURL = backend.URL
		if send(build(explicit)) != id {
			t.Error("the same proxy route should match an explicitly configured proxy")
		}
		standInEnvironmentProxy(t, func(*http.Request) (*url.URL, error) { return b, nil })
		if send(build(other)) == id {
			t.Error("distinct effective inherited proxies reused an ID")
		}
	})
	for _, tc := range []struct{ name, claim string }{
		{"bearer workspace changed", "acct-2"},
		{"bearer workspace missing", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := auth
			// The credential file still has acct-1; only its bearer changed.
			other.Tokens.AccessToken = jwt("user-1", tc.claim, time.Hour)
			writeCodexAuth(t, dir, other)
			defer writeCodexAuth(t, dir, auth)
			id := send(first)
			if id == want || id == send(build(in)) || id != send(first) {
				t.Error("unconfirmed workspace must use an instance-local ID")
			}
			other.Tokens.AccessToken = jwt("user-1", tc.claim, 3*time.Hour)
			writeCodexAuth(t, dir, other)
			if send(first) == id {
				t.Error("instance-local ID was reused after the bearer changed")
			}
		})
	}
	auth.Tokens.AccountID = "acct-2"
	auth.Tokens.AccessToken = jwt("user-1", "acct-2", time.Hour)
	writeCodexAuth(t, dir, auth)
	if got := send(first); got == want || got != send(build(in)) {
		t.Errorf("account change did not yield its own stable ID: %q, previous %q", got, want)
	}

	assertRandomFallback := func(in ProviderInput) {
		t.Helper()
		p := build(in)
		id := send(p)
		if id == want || send(p) != id || send(build(in)) == id {
			t.Error("expected a random ID stable only on the same instance")
		}
	}
	withoutID := in
	withoutID.SessionID = ""
	assertRandomFallback(withoutID)
	auth.Tokens.AccountID = ""
	writeCodexAuth(t, dir, auth)
	assertRandomFallback(in)
	auth.Tokens.AccountID = "acct-2"
	auth.Tokens.AccessToken = makeJWT(time.Now().Add(time.Hour))
	// A leftover ID token must not lend its subject to an unidentified bearer.
	auth.Tokens.IDToken = jwt("user-1", "acct-1", time.Hour)
	writeCodexAuth(t, dir, auth)
	assertRandomFallback(in)
	unknown := build(in)
	id := send(unknown)
	auth.Tokens.AccessToken = makeJWT(time.Now().Add(2 * time.Hour))
	writeCodexAuth(t, dir, auth)
	if send(unknown) == id {
		t.Error("unidentified credential switched without changing its ID")
	}
}

func TestCodexProviderStreamsTextAndToolCalls(t *testing.T) {
	var gotAuth, gotAccount, gotOriginator string
	var reqBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		gotAccount = r.Header.Get("chatgpt-account-id")
		gotOriginator = r.Header.Get("originator")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &reqBody)

		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.output_text.delta", map[string]any{"delta": "Hello "})
		sse(w, "response.output_text.delta", map[string]any{"delta": "world"})
		sse(w, "response.output_item.done", map[string]any{
			"item": map[string]any{
				"type":      "function_call",
				"call_id":   "call_1",
				"name":      "get_weather",
				"arguments": `{"city":"Paris"}`,
			},
		})
		sse(w, "response.completed", map[string]any{
			"response": map[string]any{
				"usage": map[string]any{"input_tokens": 11, "output_tokens": 5},
			},
		})
	}))
	defer srv.Close()

	p := newCodexTestProvider(t, srv.URL)

	var streamedText strings.Builder
	var streamedCalls []ToolCall
	resp, err := p.Stream(context.Background(),
		[]Message{
			{Role: RoleSystem, Content: "be brief"},
			{Role: RoleUser, Content: "first"},
			{Role: RoleAssistant, Content: "first answer"},
			{Role: RoleUser, Content: "second"},
		},
		[]ToolDefinition{{
			Name:        "get_weather",
			Description: "Get weather",
			InputSchema: map[string]any{"type": "object"},
		}},
		func(c StreamChunk) {
			streamedText.WriteString(c.TextDelta)
			if c.ToolCall != nil {
				streamedCalls = append(streamedCalls, *c.ToolCall)
			}
		})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if resp.Content != "Hello world" {
		t.Errorf("Content = %q, want %q", resp.Content, "Hello world")
	}
	if streamedText.String() != "Hello world" {
		t.Errorf("streamed text = %q", streamedText.String())
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "get_weather" || resp.ToolCalls[0].ID != "call_1" {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
	if resp.ToolCalls[0].InputJSON != `{"city":"Paris"}` {
		t.Errorf("tool args = %q", resp.ToolCalls[0].InputJSON)
	}
	if resp.StopReason != "tool_use" {
		t.Errorf("StopReason = %q, want tool_use", resp.StopReason)
	}
	if resp.InputTokens != 11 || resp.OutputTokens != 5 {
		t.Errorf("tokens = %d/%d, want 11/5", resp.InputTokens, resp.OutputTokens)
	}

	// Auth + Codex headers must be present.
	if !strings.HasPrefix(gotAuth, "Bearer ") {
		t.Errorf("Authorization = %q, want Bearer prefix", gotAuth)
	}
	if gotAccount != "acct-1" {
		t.Errorf("chatgpt-account-id = %q, want acct-1", gotAccount)
	}
	if gotOriginator != "codex_cli_rs" {
		t.Errorf("originator = %q, want codex_cli_rs", gotOriginator)
	}

	// The request must use the Responses schema: system -> instructions, and store=false.
	if instr, _ := reqBody["instructions"].(string); instr != "be brief" {
		t.Errorf("instructions = %v, want 'be brief'", reqBody["instructions"])
	}
	if store, ok := reqBody["store"].(bool); !ok || store {
		t.Errorf("store = %v, want false", reqBody["store"])
	}
	if _, ok := reqBody["input"]; !ok {
		t.Error("request missing input")
	}
	input, ok := reqBody["input"].([]any)
	if !ok || len(input) != 3 {
		t.Fatalf("input = %#v, want three conversation messages", reqBody["input"])
	}
	assistant, ok := input[1].(map[string]any)
	if !ok || assistant["role"] != "assistant" {
		t.Fatalf("assistant history item = %#v", input[1])
	}
	content, ok := assistant["content"].([]any)
	if !ok || len(content) != 1 {
		t.Fatalf("assistant content = %#v", assistant["content"])
	}
	part, ok := content[0].(map[string]any)
	if !ok || part["type"] != "output_text" {
		t.Fatalf("assistant content part = %#v, want type=output_text", content[0])
	}
	if _, ok := reqBody["max_output_tokens"]; ok {
		t.Errorf("request contains max_output_tokens, which the Codex backend rejects: %v", reqBody["max_output_tokens"])
	}
}

func TestCodexProviderSurfacesStreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "error", map[string]any{"message": "rate limit exceeded"})
	}))
	defer srv.Close()

	p := newCodexTestProvider(t, srv.URL)
	_, err := p.Stream(context.Background(),
		[]Message{{Role: RoleUser, Content: "hi"}}, nil, func(StreamChunk) {})
	if err == nil || !strings.Contains(err.Error(), "rate limit exceeded") {
		t.Fatalf("expected stream error surfaced, got %v", err)
	}
}

// TestCodexProviderReasoningRequest pins the reasoning contract of the Codex
// backend: it rejects the coddy level "minimal" (its models accept only
// none/low/medium/high/xhigh) and streams reasoning summaries only when the
// request asks for them.
func TestCodexProviderReasoningRequest(t *testing.T) {
	cases := []struct {
		level      string
		wantEffort string
	}{
		{"minimal", "none"},
		{"low", "low"},
		{"high", "high"},
	}
	for _, tc := range cases {
		t.Run(tc.level, func(t *testing.T) {
			var reqBody map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &reqBody)
				w.Header().Set("Content-Type", "text/event-stream")
				sse(w, "response.reasoning_summary_text.delta", map[string]any{"delta": "**Checking**"})
				sse(w, "response.output_text.delta", map[string]any{"delta": "done"})
				sseCompleted(w)
			}))
			defer srv.Close()

			p := newCodexTestProvider(t, srv.URL)
			p.reasoningEffort = tc.level

			var reasoning strings.Builder
			resp, err := p.Stream(context.Background(),
				[]Message{{Role: RoleUser, Content: "hi"}}, nil,
				func(c StreamChunk) { reasoning.WriteString(c.ReasoningDelta) })
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}

			reasoningParam, ok := reqBody["reasoning"].(map[string]any)
			if !ok {
				t.Fatalf("request has no reasoning object: %#v", reqBody["reasoning"])
			}
			if reasoningParam["effort"] != tc.wantEffort {
				t.Errorf("reasoning.effort = %v, want %q", reasoningParam["effort"], tc.wantEffort)
			}
			if reasoningParam["summary"] != "auto" {
				t.Errorf("reasoning.summary = %v, want auto (no summary, no thinking in the UI)", reasoningParam["summary"])
			}
			if reasoning.String() != "**Checking**" || resp.Reasoning != "**Checking**" {
				t.Errorf("reasoning delta = %q / response reasoning = %q", reasoning.String(), resp.Reasoning)
			}
		})
	}
}

// TestCodexProviderReplaysEncryptedReasoning follows the Codex CLI flow: ask
// for encrypted reasoning, keep the returned reasoning items with the assistant
// turn, and hand them back verbatim on the next request so the model resumes
// its own chain of thought across tool calls.
func TestCodexProviderReplaysEncryptedReasoning(t *testing.T) {
	const encrypted = "gAAAAAB-test-encrypted-content"
	var reqBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &reqBody)
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.reasoning_summary_text.delta", map[string]any{"delta": "**Planning**"})
		sse(w, "response.output_item.done", map[string]any{
			"item": map[string]any{
				"type":              "reasoning",
				"id":                "rs_1",
				"summary":           []map[string]any{{"type": "summary_text", "text": "**Planning**"}},
				"content":           []any{},
				"encrypted_content": encrypted,
			},
		})
		sse(w, "response.output_item.done", map[string]any{
			"item": map[string]any{
				"type": "function_call", "call_id": "call_1", "name": "get_weather", "arguments": `{}`,
			},
		})
		sseCompleted(w)
	}))
	defer srv.Close()

	p := newCodexTestProvider(t, srv.URL)
	p.reasoningEffort = "medium"
	tools := []ToolDefinition{{Name: "get_weather", Description: "Get weather", InputSchema: map[string]any{"type": "object"}}}

	resp, err := p.Stream(context.Background(),
		[]Message{{Role: RoleUser, Content: "weather?"}}, tools, func(StreamChunk) {})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	include, _ := reqBody["include"].([]any)
	if len(include) != 1 || include[0] != "reasoning.encrypted_content" {
		t.Fatalf("include = %v, want [reasoning.encrypted_content]", reqBody["include"])
	}
	if resp.ReasoningSignature == "" {
		t.Fatal("response carries no reasoning signature, so the items cannot be replayed")
	}

	// Second turn: the stored signature travels with the assistant message.
	_, err = p.Stream(context.Background(), []Message{
		{Role: RoleUser, Content: "weather?"},
		{
			Role:               RoleAssistant,
			Reasoning:          resp.Reasoning,
			ReasoningSignature: resp.ReasoningSignature,
			ToolCalls:          resp.ToolCalls,
		},
		{Role: RoleTool, ToolCallID: "call_1", Content: "sunny"},
	}, tools, func(StreamChunk) {})
	if err != nil {
		t.Fatalf("Stream (second turn): %v", err)
	}
	input, _ := reqBody["input"].([]any)
	reasoningIdx, callIdx := -1, -1
	for i, raw := range input {
		item, _ := raw.(map[string]any)
		switch item["type"] {
		case "reasoning":
			reasoningIdx = i
			if item["encrypted_content"] != encrypted {
				t.Errorf("replayed reasoning lost its encrypted content: %v", item["encrypted_content"])
			}
			if item["id"] != "rs_1" {
				t.Errorf("replayed reasoning id = %v, want rs_1", item["id"])
			}
		case "function_call":
			callIdx = i
		}
	}
	if reasoningIdx < 0 {
		t.Fatalf("no reasoning item replayed; input = %#v", input)
	}
	if callIdx >= 0 && reasoningIdx > callIdx {
		t.Errorf("reasoning item must precede the function call it produced (got %d > %d)", reasoningIdx, callIdx)
	}

	// A different model must not receive another model's encrypted reasoning.
	other := newCodexTestProvider(t, srv.URL)
	other.model = "gpt-5.4"
	other.reasoningEffort = "medium"
	if _, err := other.Stream(context.Background(), []Message{
		{Role: RoleUser, Content: "weather?"},
		{Role: RoleAssistant, ReasoningSignature: resp.ReasoningSignature, ToolCalls: resp.ToolCalls},
		{Role: RoleTool, ToolCallID: "call_1", Content: "sunny"},
	}, tools, func(StreamChunk) {}); err != nil {
		t.Fatalf("Stream (other model): %v", err)
	}
	for _, raw := range reqBody["input"].([]any) {
		if item, _ := raw.(map[string]any); item["type"] == "reasoning" {
			t.Fatalf("reasoning from another model was replayed: %#v", item)
		}
	}
	other.model = p.model
	for _, signature := range []string{resp.ReasoningSignature, `{"codex":true,"model":"` + p.model + `","items":[{"type":"reasoning","id":"unscoped"}]}`} {
		if _, err := other.Stream(t.Context(), []Message{{Role: RoleUser, Content: "weather?"},
			{Role: RoleAssistant, ReasoningSignature: signature, ToolCalls: resp.ToolCalls},
			{Role: RoleTool, ToolCallID: "call_1", Content: "sunny"}}, tools, nil); err != nil {
			t.Fatal(err)
		}
		for _, raw := range reqBody["input"].([]any) {
			if item, _ := raw.(map[string]any); item["type"] == "reasoning" {
				t.Fatal("replayed reasoning from another or unknown deployment")
			}
		}
	}
}

func TestPromptCacheCodexLegacyReplayRefusesRedirect(t *testing.T) {
	arrived := make(chan string, 2)
	locations := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- r.URL.Path
		if r.URL.Path == "/different-route" {
			sseCompleted(w)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(body), "opaque-fixture") {
			w.Header().Set("Location", <-locations)
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.output_item.done", map[string]any{"item": map[string]any{"type": "reasoning", "id": "rs_original", "encrypted_content": "opaque-fixture"}})
		sseCompleted(w)
	}))
	defer srv.Close()
	p := newCodexTestProvider(t, srv.URL)
	p.reasoningEffort = "medium"
	msgs := []Message{{Role: RoleUser, Content: "question"}}
	first, err := p.Complete(t.Context(), msgs, nil)
	if err != nil || first.ReasoningSignature == "" {
		t.Fatalf("no legacy reasoning: %v", err)
	}
	<-arrived
	msgs = append(msgs, Message{Role: RoleAssistant, ReasoningSignature: first.ReasoningSignature})
	for _, location := range []string{"/different-route?value=private-location", "/%zz?value=private-location"} {
		locations <- location
		_, err = p.Complete(t.Context(), msgs, nil)
		if !errors.Is(err, errResponsesRedirect) || strings.Contains(err.Error(), "private-location") {
			t.Fatalf("expected refused redirect, got %v", err)
		}
		if got := <-arrived; got != "/responses" || len(arrived) != 0 {
			t.Fatalf("opaque request left its route: first=%q, other=%d", got, len(arrived))
		}
	}
}

// TestCodexProviderOmitsReasoningWhenUnset keeps non-reasoning turns clean.
func TestCodexProviderOmitsReasoningWhenUnset(t *testing.T) {
	var reqBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &reqBody)
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.output_text.delta", map[string]any{"delta": "ok"})
		sseCompleted(w)
	}))
	defer srv.Close()

	p := newCodexTestProvider(t, srv.URL)
	if _, err := p.Stream(context.Background(),
		[]Message{{Role: RoleUser, Content: "hi"}}, nil, func(StreamChunk) {}); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if _, ok := reqBody["reasoning"]; ok {
		t.Errorf("request carries reasoning without a configured level: %v", reqBody["reasoning"])
	}
}

// TestCodexProviderSurfacesHTTPErrorDetail covers the Codex error envelope:
// it reports failures as {"detail": ...}, which the OpenAI SDK error message
// drops (it only reads "error"), leaving a bare "400 Bad Request".
func TestCodexProviderSurfacesHTTPErrorDetail(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "detail envelope",
			body: `{"detail":"The 'gpt-5.1-codex' model is not supported when using Codex with a ChatGPT account."}`,
			want: "not supported when using Codex with a ChatGPT account",
		},
		{
			name: "error envelope",
			body: `{"error":{"message":"Unsupported value: 'minimal' is not supported","param":"reasoning.effort"}}`,
			want: "Unsupported value: 'minimal' is not supported",
		},
		{
			name: "plain text body",
			body: `upstream rejected the request`,
			want: "upstream rejected the request",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			p := newCodexTestProvider(t, srv.URL)
			_, err := p.Stream(context.Background(),
				[]Message{{Role: RoleUser, Content: "hi"}}, nil, func(StreamChunk) {})
			if err == nil {
				t.Fatal("expected an error for HTTP 400")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not explain the failure (want %q)", err.Error(), tc.want)
			}
		})
	}
}

func TestCodexProviderDefaultsBaseURL(t *testing.T) {
	p := newCodexProvider("gpt-5.6", filepath.Join(t.TempDir(), "auth.json"), true, "", nil, 0, "")
	if p.baseURL != codexDefaultBaseURL {
		t.Errorf("baseURL = %q, want %q", p.baseURL, codexDefaultBaseURL)
	}
}

// TestCodexReasoningSummaryPartsKeepTheirBoundary pins the separator between
// reasoning summary parts. The Responses API sends one part per headed block and
// each part opens with its own bold title, so concatenating the deltas raw runs
// the titles into a single paragraph where the markdown of one swallows the
// next: "Reviewing findings**Checking status**Reading the report". A blank line
// on the part boundary keeps the blocks the model actually drew.
func TestCodexReasoningSummaryPartsKeepTheirBoundary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.reasoning_summary_part.added", map[string]any{"summary_index": 0})
		sse(w, "response.reasoning_summary_text.delta", map[string]any{"delta": "**Reviewing findings**"})
		sse(w, "response.reasoning_summary_part.added", map[string]any{"summary_index": 1})
		sse(w, "response.reasoning_summary_text.delta", map[string]any{"delta": "**Checking status**"})
		sse(w, "response.output_text.delta", map[string]any{"delta": "done"})
		sseCompleted(w)
	}))
	defer srv.Close()

	p := newCodexTestProvider(t, srv.URL)
	var streamed strings.Builder
	resp, err := p.Stream(context.Background(),
		[]Message{{Role: RoleUser, Content: "hi"}}, nil,
		func(c StreamChunk) { streamed.WriteString(c.ReasoningDelta) })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	const want = "**Reviewing findings**\n\n**Checking status**"
	if resp.Reasoning != want {
		t.Errorf("response reasoning = %q, want %q", resp.Reasoning, want)
	}
	// The live stream has to carry the same break, or the body redraws when the
	// turn is persisted.
	if streamed.String() != want {
		t.Errorf("streamed reasoning = %q, want %q", streamed.String(), want)
	}
}

// TestCodexReasoningLeadingPartAddsNoBlankLine keeps the first part flush: a
// separator before any text would open the reasoning body with an empty line.
func TestCodexReasoningLeadingPartAddsNoBlankLine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.reasoning_summary_part.added", map[string]any{"summary_index": 0})
		sse(w, "response.reasoning_summary_text.delta", map[string]any{"delta": "**Planning**"})
		sseCompleted(w)
	}))
	defer srv.Close()

	p := newCodexTestProvider(t, srv.URL)
	resp, err := p.Stream(context.Background(),
		[]Message{{Role: RoleUser, Content: "hi"}}, nil, func(StreamChunk) {})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if resp.Reasoning != "**Planning**" {
		t.Errorf("response reasoning = %q, want %q", resp.Reasoning, "**Planning**")
	}
}

// TestCodexAnnouncesToolCallWhenItsNameIsKnown covers the silence the operator
// sees while the model composes a tool call. The name arrives with
// response.output_item.added and the arguments stream after it, which can take
// seconds; announcing only on .done leaves the transcript with nothing to show
// and a Stop button that looks like a hang.
func TestCodexAnnouncesToolCallWhenItsNameIsKnown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.output_item.added", map[string]any{
			"output_index": 0,
			"item": map[string]any{
				"id": "fc_1", "type": "function_call", "call_id": "call_1", "name": "run_command", "arguments": "",
			},
		})
		sse(w, "response.function_call_arguments.delta", map[string]any{"item_id": "fc_1", "delta": `{"command":"ls"}`})
		sse(w, "response.output_item.done", map[string]any{
			"item": map[string]any{
				"id": "fc_1", "type": "function_call", "call_id": "call_1", "name": "run_command", "arguments": `{"command":"ls"}`,
			},
		})
		sseCompleted(w)
	}))
	defer srv.Close()

	p := newCodexTestProvider(t, srv.URL)
	var announced []ToolCall
	var deltas string
	resp, err := p.Stream(context.Background(),
		[]Message{{Role: RoleUser, Content: "hi"}}, nil,
		func(c StreamChunk) {
			if c.ToolCallDelta != nil {
				if c.ToolCallDelta.ID != "call_1" {
					t.Error("delta has wrong call ID")
				}
				deltas += c.ToolCallDelta.InputJSON
			}
			if c.ToolCallNamed != nil {
				announced = append(announced, *c.ToolCallNamed)
			}
			if c.ToolCall != nil {
				announced = append(announced, *c.ToolCall)
			}
		})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if deltas != `{"command":"ls"}` {
		t.Fatalf("argument deltas: %q", deltas)
	}
	if len(announced) < 2 {
		t.Fatalf("announced %d tool calls, want the name first and the complete call after: %+v", len(announced), announced)
	}
	first := announced[0]
	if first.Name != "run_command" || first.ID != "call_1" {
		t.Errorf("first announcement = %+v, want the name and id of the call", first)
	}
	if first.InputJSON != "" {
		t.Errorf("first announcement carries arguments %q; they have not streamed yet", first.InputJSON)
	}
	// The call is executed from the response, so announcing early must not
	// duplicate it there.
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("response tool calls = %d, want 1: %+v", len(resp.ToolCalls), resp.ToolCalls)
	}
	if resp.ToolCalls[0].InputJSON != `{"command":"ls"}` {
		t.Errorf("response tool call arguments = %q", resp.ToolCalls[0].InputJSON)
	}
}

// TestCodexStreamTerminalStates pins how a Codex Responses stream ends: only a
// terminal event makes an answer, response.incomplete names why it stopped
// short, and a stream cut or failed after deltas reached the caller is never
// retried into a second copy of them.
func TestCodexStreamTerminalStates(t *testing.T) {
	delta := func(w io.Writer, text string) {
		sse(w, "response.output_text.delta", map[string]any{"delta": text})
	}
	incomplete := func(w io.Writer, reason string) {
		details := map[string]any{}
		if reason != "" {
			details["reason"] = reason
		}
		sse(w, "response.incomplete", map[string]any{"response": map[string]any{
			"status": "incomplete", "incomplete_details": details,
			"usage": map[string]any{"input_tokens": 9, "output_tokens": 4},
		}})
	}
	for name, tc := range map[string]struct {
		script        func(w io.Writer)
		wantContent   string
		wantResponse  bool
		wantStop      string
		wantErr       string
		wantTruncated bool
		wantRetryable bool
	}{
		"clean EOF before any event": {
			script:        func(io.Writer) {},
			wantErr:       "stream truncated",
			wantTruncated: true,
			wantRetryable: true,
		},
		"clean EOF after text": {
			script:        func(w io.Writer) { delta(w, "Hello "); delta(w, "wor") },
			wantResponse:  true,
			wantContent:   "Hello wor",
			wantErr:       "stream truncated",
			wantTruncated: true,
		},
		"clean EOF after a tool call drops the call": {
			script: func(w io.Writer) {
				sse(w, "response.output_item.done", map[string]any{"item": map[string]any{
					"type": "function_call", "call_id": "call_1", "name": "run_command", "arguments": `{"command":"rm -rf build"}`,
				}})
			},
			wantErr:       "stream truncated",
			wantTruncated: true,
		},
		"incomplete at the output cap": {
			script:       func(w io.Writer) { delta(w, "Hello"); incomplete(w, "max_output_tokens") },
			wantResponse: true,
			wantContent:  "Hello",
			wantStop:     "max_tokens",
		},
		"incomplete on the content filter": {
			script:       func(w io.Writer) { delta(w, "Hel"); incomplete(w, "content_filter") },
			wantResponse: true,
			wantContent:  "Hel",
			wantStop:     "content_filter",
		},
		"incomplete for a reason nothing maps": {
			script:       func(w io.Writer) { delta(w, "Hel"); incomplete(w, "server_overloaded") },
			wantResponse: true,
			wantContent:  "Hel",
			wantErr:      "response incomplete: server_overloaded",
		},
		"incomplete after text for a reason that reads retryable": {
			script:       func(w io.Writer) { delta(w, "Hel"); incomplete(w, "upstream 503 Service Unavailable") },
			wantResponse: true,
			wantContent:  "Hel",
			wantErr:      "response incomplete: upstream 503 Service Unavailable",
		},
		"incomplete without a reason": {
			script:  func(w io.Writer) { incomplete(w, "") },
			wantErr: "response incomplete: no reason given",
		},
		"failed before any delta": {
			script: func(w io.Writer) {
				sse(w, "response.failed", map[string]any{"response": map[string]any{
					"status": "failed", "error": map[string]any{"code": "server_error", "message": "The model crashed"},
				}})
			},
			wantErr: "codex stream: server_error: The model crashed",
		},
		"failed after deltas is not replayed": {
			script: func(w io.Writer) {
				delta(w, "Hello")
				sse(w, "response.failed", map[string]any{"response": map[string]any{
					"status": "failed", "error": map[string]any{"code": "server_error", "message": "upstream said 503 Service Unavailable"},
				}})
			},
			wantErr: "upstream said 503 Service Unavailable",
		},
		// The flat error event is named by its code like a response.failed is:
		// the code is a field of the event itself (issue #602).
		"a flat error event is named by its code": {
			script: func(w io.Writer) {
				sse(w, "error", map[string]any{"code": "invalid_prompt", "message": "The prompt was refused.", "param": nil})
			},
			wantErr: "codex stream: invalid_prompt: The prompt was refused.",
		},
		"a failure whose message is empty is named by its code alone": {
			script: func(w io.Writer) {
				sse(w, "response.failed", map[string]any{"response": map[string]any{
					"status": "failed", "error": map[string]any{"code": "server_error", "message": ""},
				}})
			},
			wantErr: "codex stream: server_error",
		},
		"a failure that names nothing falls back to its event": {
			script: func(w io.Writer) {
				sse(w, "error", map[string]any{"code": "", "message": "", "param": nil})
			},
			wantErr: "codex stream error",
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				tc.script(w)
			}))
			defer srv.Close()

			var streamed []StreamChunk
			resp, err := newCodexTestProvider(t, srv.URL).Stream(context.Background(),
				[]Message{{Role: RoleUser, Content: "hi"}}, nil,
				func(c StreamChunk) { streamed = append(streamed, c) })

			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Stream: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Stream error = %v, want %q", err, tc.wantErr)
			}
			if err != nil {
				if got := IsStreamTruncated(err); got != tc.wantTruncated {
					t.Errorf("IsStreamTruncated = %v, want %v", got, tc.wantTruncated)
				}
				if got := isRetryableLLMError(err); got != tc.wantRetryable {
					t.Errorf("retryable = %v, want %v (%d chunks already streamed)", got, tc.wantRetryable, len(streamed))
				}
			}
			if (resp != nil) != tc.wantResponse {
				t.Fatalf("response = %+v, want one: %v", resp, tc.wantResponse)
			}
			if resp == nil {
				return
			}
			if resp.Content != tc.wantContent || resp.StopReason != tc.wantStop {
				t.Errorf("response content %q stop %q, want %q and %q", resp.Content, resp.StopReason, tc.wantContent, tc.wantStop)
			}
			if len(resp.ToolCalls) != 0 {
				t.Errorf("a response that did not finish carries tool calls: %+v", resp.ToolCalls)
			}
			if tc.wantStop != "" && (resp.InputTokens != 9 || resp.OutputTokens != 4) {
				t.Errorf("usage of the incomplete response = %d/%d, want 9/4", resp.InputTokens, resp.OutputTokens)
			}
		})
	}
}

// TestCodexStreamCancelKeepsPartialText covers a Stop mid-answer: the text
// already streamed comes back next to the cancellation, which is not
// retried.
func TestCodexStreamCancelKeepsPartialText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.output_text.delta", map[string]any{"delta": "Hello"})
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := newCodexTestProvider(t, srv.URL).Stream(ctx,
		[]Message{{Role: RoleUser, Content: "hi"}}, nil,
		func(c StreamChunk) {
			if c.TextDelta != "" {
				cancel()
			}
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Stream error = %v, want context.Canceled", err)
	}
	if isRetryableLLMError(err) {
		t.Error("a cancelled stream must not be retried")
	}
	if resp == nil || resp.Content != "Hello" {
		t.Fatalf("partial response = %+v, want the streamed text", resp)
	}
}

// TestCodexCompleteRetriesACutStream covers the callers that take the answer
// whole (compaction, a JSON direct completion, prompt enhancement): nothing
// was shown to them, so a stream cut midway is retried instead of failing.
func TestCodexCompleteRetriesACutStream(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.output_text.delta", map[string]any{"delta": "Hello"})
		if calls.Add(1) == 1 {
			return
		}
		sse(w, "response.output_text.delta", map[string]any{"delta": " world"})
		sseCompleted(w)
	}))
	defer srv.Close()

	provider := applyResilientWrap(newCodexTestProvider(t, srv.URL), ProviderInput{
		RetryMax: 1, RetryBase: time.Millisecond, RetryMaxDelay: time.Millisecond,
	})
	resp, err := provider.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
	if err != nil {
		t.Fatalf("Complete: %v (after %d requests)", err, calls.Load())
	}
	if resp.Content != "Hello world" || calls.Load() != 2 {
		t.Fatalf("content %q after %d requests, want the retried whole answer after 2", resp.Content, calls.Load())
	}
}

// TestCodexStreamSkipsFramesWithoutData covers the frames that carry no
// event: the ": keep-alive" comment the backend sends while the model is
// silent, a run of blank lines, a frame that names an event but carries no
// data, and data lines with nothing in them. The openai-go decoder dispatched
// each of them as an event with empty data, and its decode failed as
// "unexpected end of JSON input", which read as an event cut inside its JSON
// and cut the turn. Each is skipped, wherever it falls, and the answer reads
// on to its terminal event, through Stream and Complete alike.
func TestCodexStreamSkipsFramesWithoutData(t *testing.T) {
	cases := []struct {
		name  string
		frame string
	}{
		{"keep-alive comment", ": keep-alive\n\n"},
		{"comment run", ": keep-alive\n: keep-alive\n\n"},
		{"blank lines", "\n\n\n"},
		{"event name without data", "event: keepalive\n\n"},
		{"empty data line", "data:\n\n"},
		{"data line holding a space", "data:  \n\n"},
		{"comment ahead of an id", ": keep-alive\nid: 7\n\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.frame)
				sse(w, "response.created", map[string]any{"response": map[string]any{"status": "in_progress"}})
				_, _ = io.WriteString(w, tc.frame)
				sse(w, "response.reasoning_summary_text.delta", map[string]any{"delta": "Thinking"})
				_, _ = io.WriteString(w, tc.frame)
				sse(w, "response.output_text.delta", map[string]any{"delta": "Hello"})
				_, _ = io.WriteString(w, tc.frame)
				sse(w, "response.output_text.delta", map[string]any{"delta": " world"})
				_, _ = io.WriteString(w, tc.frame)
				sseCompleted(w)
				_, _ = io.WriteString(w, tc.frame)
			}))
			defer srv.Close()

			p := newCodexTestProvider(t, srv.URL)
			messages := []Message{{Role: RoleUser, Content: "hi"}}
			var streamed string
			resp, err := p.Stream(context.Background(), messages, nil, func(c StreamChunk) { streamed += c.TextDelta })
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if resp.Content != "Hello world" || streamed != "Hello world" || resp.Reasoning != "Thinking" || resp.StopReason != "end_turn" {
				t.Fatalf("Stream = %q (streamed %q, reasoning %q, stop %q), want the whole answer", resp.Content, streamed, resp.Reasoning, resp.StopReason)
			}
			resp, err = p.Complete(context.Background(), messages, nil)
			if err != nil {
				t.Fatalf("Complete: %v", err)
			}
			if resp.Content != "Hello world" || resp.StopReason != "end_turn" {
				t.Fatalf("Complete = %q (stop %q), want the whole answer", resp.Content, resp.StopReason)
			}
			if got := calls.Load(); got != 2 {
				t.Fatalf("requests = %d, want one per call", got)
			}
		})
	}
}

// TestCodexStreamInBandErrorThroughTheDecoder pins the error event the live
// backend sends when it is overloaded, a whole frame with a top-level "error"
// member: it still reaches the SDK's stream, which answers it with its own
// "received error while streaming: <member>" spelling, and it is a real
// in-band error, not an event cut inside its JSON.
func TestCodexStreamInBandErrorThroughTheDecoder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header()["Content-Type"] = nil
		_, _ = io.WriteString(w, ": keep-alive\n\n")
		sse(w, "error", map[string]any{"error": map[string]any{
			"type": "service_unavailable_error", "code": "server_is_overloaded",
			"message": "Our servers are currently overloaded. Please try again later.",
		}})
	}))
	defer srv.Close()

	_, err := newCodexTestProvider(t, srv.URL).Stream(context.Background(),
		[]Message{{Role: RoleUser, Content: "hi"}}, nil, func(StreamChunk) {})
	if err == nil || !strings.Contains(err.Error(), "received error while streaming: ") || !strings.Contains(err.Error(), "server_is_overloaded") {
		t.Fatalf("Stream error = %v, want the in-band error in the SDK's spelling", err)
	}
	if IsStreamTruncated(err) {
		t.Errorf("a whole in-band error event is classified as a truncation: %v", err)
	}
}

// TestCodexInBandErrorRetry drives the in-band error event of the live
// backend through the real SDK decoder and the resilient wrapper (issue
// #537): an overload before any output is retried like a 503 and the next
// attempt's answer is what the caller gets; the same event after a text delta
// is not replayed (the agent's provider recovery owns it), and an in-band
// error that is not an overload stays final whatever its message says.
func TestCodexInBandErrorRetry(t *testing.T) {
	const overloadMessage = "Our servers are currently overloaded. Please try again later."
	inBand := func(errType, code, message string) func(io.Writer) {
		return func(w io.Writer) {
			sse(w, "error", map[string]any{"error": map[string]any{
				"type": errType, "code": code, "message": message, "param": nil,
			}})
		}
	}
	overload := inBand("service_unavailable_error", "server_is_overloaded", overloadMessage)
	hello := func(w io.Writer) {
		sse(w, "response.output_text.delta", map[string]any{"delta": "Hello"})
		sseCompleted(w)
	}
	afterText := func(w io.Writer) {
		sse(w, "response.output_text.delta", map[string]any{"delta": "Hel"})
		overload(w)
	}
	cases := []struct {
		name          string
		scripts       []func(io.Writer)
		wantRequests  int32
		wantErr       bool
		wantTransient bool
		wantStreamed  string
		// wantText is the exact error the caller gets, where the case pins it.
		wantText string
	}{
		{name: "overload before any output is retried and succeeds", scripts: []func(io.Writer){overload, hello},
			wantRequests: 2, wantStreamed: "Hello"},
		{name: "overload on every attempt ends with the provider's error after the retries", scripts: []func(io.Writer){overload},
			wantRequests: 3, wantErr: true, wantTransient: true,
			wantText: `codex stream: received error while streaming: {"code":"server_is_overloaded","message":"` + overloadMessage + `","param":null,"type":"service_unavailable_error"}`},
		{name: "overload after a text delta is not replayed", scripts: []func(io.Writer){afterText, hello},
			wantRequests: 1, wantErr: true, wantTransient: true, wantStreamed: "Hel"},
		{name: "invalid request is final", scripts: []func(io.Writer){
			inBand("invalid_request_error", "invalid_prompt", "The prompt was refused."), hello},
			wantRequests: 1, wantErr: true},
		// The words of a message are not a verdict: only the decoded type and
		// code are.
		{name: "an invalid request that says overloaded is final", scripts: []func(io.Writer){
			inBand("invalid_request_error", "context_length_exceeded", overloadMessage), hello},
			wantRequests: 1, wantErr: true},
		{name: "a gateway's 500 before any output is retried and succeeds", scripts: []func(io.Writer){
			inBand("api_error", "500", "upstream failed"), hello},
			wantRequests: 2, wantStreamed: "Hello"},
		{name: "an invalid request whose message names a status is final", scripts: []func(io.Writer){
			inBand("invalid_request_error", "invalid_prompt", "Unsupported identifier 529 was supplied"), hello},
			wantRequests: 1, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := int(calls.Add(1)) - 1
				w.Header().Set("Content-Type", "text/event-stream")
				tc.scripts[min(n, len(tc.scripts)-1)](w)
			}))
			defer srv.Close()
			inner := newCodexTestProvider(t, srv.URL)
			provider := applyResilientWrap(inner, ProviderInput{
				RetryMax: 2, RetryBase: time.Millisecond, RetryMaxDelay: time.Millisecond,
			})

			var streamed strings.Builder
			resp, err := provider.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil,
				func(c StreamChunk) { streamed.WriteString(c.TextDelta) })
			if got := calls.Load(); got != tc.wantRequests {
				t.Errorf("requests = %d, want %d", got, tc.wantRequests)
			}
			if got := streamed.String(); got != tc.wantStreamed {
				t.Errorf("streamed text = %q, want %q: a retry must never show text twice", got, tc.wantStreamed)
			}
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("Stream: %v (after %d requests)", err, calls.Load())
				}
				if resp == nil || resp.Content != "Hello" || resp.StopReason != "end_turn" {
					t.Fatalf("resp = %+v, want the second attempt's whole answer", resp)
				}
				return
			}
			if err == nil {
				t.Fatalf("Stream succeeded with %+v, want the provider's error", resp)
			}
			if !strings.HasPrefix(err.Error(), "codex stream: received error while streaming: ") {
				t.Errorf("error = %q, want the same in-band error the user saw before", err)
			}
			if tc.wantText != "" && err.Error() != tc.wantText {
				t.Errorf("error = %q, want %q", err, tc.wantText)
			}
			if got := IsTransientProviderError(err); got != tc.wantTransient {
				t.Errorf("IsTransientProviderError = %v, want %v", got, tc.wantTransient)
			}
		})
	}
}

// TestCodexResponseEventOverloadRetry covers the two shapes of an overload the
// Responses API reports as its own event rather than as the error member the
// SDK intercepts (issue #602): response.failed, whose error object rides on
// the response, and the flat error event, whose code is a field of the event.
// Before any output either one is retried like a 503; after a text delta it
// is not replayed but stays transient for the agent's provider recovery; any
// other code is final whatever its message says.
func TestCodexResponseEventOverloadRetry(t *testing.T) {
	const overloadMessage = "Our servers are currently overloaded. Please try again later."
	failed := func(code, message string) func(io.Writer) {
		return func(w io.Writer) {
			sse(w, "response.failed", map[string]any{"response": map[string]any{
				"status": "failed",
				"error":  map[string]any{"code": code, "message": message},
			}})
		}
	}
	flat := func(code, message string) func(io.Writer) {
		return func(w io.Writer) {
			sse(w, "error", map[string]any{"code": code, "message": message, "param": nil})
		}
	}
	hello := func(w io.Writer) {
		sse(w, "response.output_text.delta", map[string]any{"delta": "Hello"})
		sseCompleted(w)
	}
	afterText := func(event func(io.Writer)) func(io.Writer) {
		return func(w io.Writer) {
			sse(w, "response.output_text.delta", map[string]any{"delta": "Hel"})
			event(w)
		}
	}
	cases := []struct {
		name          string
		scripts       []func(io.Writer)
		wantRequests  int32
		wantErr       bool
		wantTransient bool
		wantStreamed  string
		// wantStatus and wantOutcome pin what the rest of Coddy reads off the
		// error: the status UpstreamStatus hands the HTTP surface and the
		// compaction, and the outcome the exporter counts. A 503 reached by a
		// scan of the message text rather than by the event's fields would
		// pass the retry assertions above and fail these.
		wantStatus  int
		wantOutcome string
	}{
		{name: "response.failed overload before any output is retried and succeeds",
			scripts:      []func(io.Writer){failed("server_is_overloaded", overloadMessage), hello},
			wantRequests: 2, wantStreamed: "Hello"},
		{name: "flat error overload before any output is retried and succeeds",
			scripts:      []func(io.Writer){flat("server_is_overloaded", overloadMessage), hello},
			wantRequests: 2, wantStreamed: "Hello"},
		{name: "response.failed overload on every attempt ends with the provider's error after the retries",
			scripts:      []func(io.Writer){failed("server_is_overloaded", overloadMessage)},
			wantRequests: 3, wantErr: true, wantTransient: true,
			wantStatus: 503, wantOutcome: "server_error"},
		{name: "response.failed overload after a text delta is not replayed",
			scripts:      []func(io.Writer){afterText(failed("server_is_overloaded", overloadMessage)), hello},
			wantRequests: 1, wantErr: true, wantTransient: true, wantStreamed: "Hel",
			wantStatus: 503, wantOutcome: "server_error"},
		{name: "flat error overload after a text delta is not replayed",
			scripts:      []func(io.Writer){afterText(flat("server_is_overloaded", overloadMessage)), hello},
			wantRequests: 1, wantErr: true, wantTransient: true, wantStreamed: "Hel",
			wantStatus: 503, wantOutcome: "server_error"},
		{name: "response.failed with another code is final",
			scripts:      []func(io.Writer){failed("invalid_prompt", "The prompt was refused."), hello},
			wantRequests: 1, wantErr: true, wantOutcome: "error"},
		// The words of a message are not a verdict: only the code is.
		{name: "response.failed with another code that says overloaded is final",
			scripts:      []func(io.Writer){failed("invalid_prompt", overloadMessage), hello},
			wantRequests: 1, wantErr: true, wantOutcome: "error"},
		// A code the message never names reaches the overflow test through the
		// message both events are now written into, so the request is counted
		// as the refusal it is rather than as an unexplained failure.
		{name: "flat error with another code that says overloaded is final",
			scripts:      []func(io.Writer){flat("context_length_exceeded", overloadMessage), hello},
			wantRequests: 1, wantErr: true, wantOutcome: "context_overflow"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := int(calls.Add(1)) - 1
				w.Header().Set("Content-Type", "text/event-stream")
				tc.scripts[min(n, len(tc.scripts)-1)](w)
			}))
			defer srv.Close()
			provider := applyResilientWrap(newCodexTestProvider(t, srv.URL), ProviderInput{
				RetryMax: 2, RetryBase: time.Millisecond, RetryMaxDelay: time.Millisecond,
			})

			var streamed strings.Builder
			resp, err := provider.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil,
				func(c StreamChunk) { streamed.WriteString(c.TextDelta) })
			if got := calls.Load(); got != tc.wantRequests {
				t.Errorf("requests = %d, want %d", got, tc.wantRequests)
			}
			if got := streamed.String(); got != tc.wantStreamed {
				t.Errorf("streamed text = %q, want %q: a retry must never show text twice", got, tc.wantStreamed)
			}
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("Stream: %v (after %d requests)", err, calls.Load())
				}
				if resp == nil || resp.Content != "Hello" || resp.StopReason != "end_turn" {
					t.Fatalf("resp = %+v, want the second attempt's whole answer", resp)
				}
				return
			}
			if err == nil {
				t.Fatalf("Stream succeeded with %+v, want the provider's error", resp)
			}
			if !strings.HasPrefix(err.Error(), "codex stream: ") {
				t.Errorf("error = %q, want the stream's error", err)
			}
			if got := IsTransientProviderError(err); got != tc.wantTransient {
				t.Errorf("IsTransientProviderError = %v, want %v", got, tc.wantTransient)
			}
			if got := UpstreamStatus(err); got != tc.wantStatus {
				t.Errorf("UpstreamStatus = %d, want %d: the status is read off the event's fields", got, tc.wantStatus)
			}
			if got := CallOutcome(err); got != tc.wantOutcome {
				t.Errorf("CallOutcome = %q, want %q", got, tc.wantOutcome)
			}
		})
	}
}

// TestCodexEventDecoderWithoutABody mirrors ssestream.NewDecoder: a request
// that failed before a response hands the SDK's stream a nil Decoder, which
// it neither reads nor closes, never a typed nil it would call into.
func TestCodexEventDecoderWithoutABody(t *testing.T) {
	if d := newCodexEventDecoder(nil); d != nil {
		t.Errorf("no response: decoder = %#v, want nil", d)
	}
	if d := newCodexEventDecoder(&http.Response{}); d != nil {
		t.Errorf("no body: decoder = %#v, want nil", d)
	}
}

// TestCodexConfiguredMaxTokensNeverReachesTheWire builds a codex provider the
// way every surface does - a models[] entry, ResolveLLM, NewProvider - and
// reads the request the backend received: a configured max_tokens (and
// temperature) is not on it, which is why the config check, the dry run and
// the startup log call that setting one that bounds nothing.
func TestCodexConfiguredMaxTokensNeverReachesTheWire(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.output_text.delta", map[string]any{"delta": "ok"})
		sseCompleted(w)
	}))
	defer srv.Close()
	t.Setenv(EnvCodexBaseURL, srv.URL)

	home := t.TempDir()
	cfg := &config.Config{
		Paths:     config.Paths{Home: home},
		Providers: []config.ProviderConfig{{Name: "codex", Type: "codex"}},
		Models:    []config.ModelEntry{{Model: "codex/gpt-5.5", MaxTokens: 8192, Temperature: 0.3}},
	}
	authPath := config.CodexAuthPath(home, "codex")
	if err := os.MkdirAll(filepath.Dir(authPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(writeCodexAuth(t, t.TempDir(), codexAuthFile{
		AuthMode: codexAuthModeChatGPT,
		Tokens:   codexTokens{AccessToken: makeJWT(time.Now().Add(time.Hour)), RefreshToken: "rt", AccountID: "acct"},
	}), authPath); err != nil {
		t.Fatal(err)
	}
	rm, err := cfg.ResolveLLM("codex/gpt-5.5")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewProvider(ProviderInput{
		Type: rm.ProviderType, Model: rm.Model, AuthPath: rm.AuthPath,
		MaxTokens: rm.MaxTokens, Temperature: rm.Temperature, RetryDisabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(StreamChunk) {}); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if body["model"] != "gpt-5.5" {
		t.Fatalf("the request never reached the stand-in backend: %v", body)
	}
	for _, key := range []string{"max_output_tokens", "max_tokens", "temperature"} {
		if v, ok := body[key]; ok {
			t.Errorf("the codex request carries %s=%v, which its backend rejects", key, v)
		}
	}
	if got := cfg.UnsentModelSettings(); len(got) != 1 || got[0].Key != "max_tokens" {
		t.Errorf("the config does not report the unsent max_tokens: %+v", got)
	}
}
