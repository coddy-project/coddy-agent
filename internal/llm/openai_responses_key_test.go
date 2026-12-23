package llm

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

type responsesKeyProbe struct {
	path   string
	header http.Header
	body   map[string]json.RawMessage
}

func newResponsesKeyServer(t *testing.T) (*httptest.Server, *[]responsesKeyProbe) {
	t.Helper()
	var probes []responsesKeyProbe
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("request body is not JSON: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		probes = append(probes, responsesKeyProbe{path: r.URL.Path, header: r.Header.Clone(), body: body})
		switch r.URL.Path {
		case "/v1/responses":
			if string(body["stream"]) == "true" {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: "+replayCompleted(`,"output":[`+replayTextItem+`]`)+"\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"completed","output":[`+replayTextItem+`]}`)
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"chatcmpl_fixture","object":"chat.completion","created":0,"model":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server, &probes
}

func responsesProbeString(t *testing.T, probe responsesKeyProbe, name string) (string, bool) {
	t.Helper()
	raw, ok := probe.body[name]
	if !ok {
		return "", false
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("request body field %s is not a string: %s", name, raw)
	}
	return value, true
}

func responsesProbeKey(t *testing.T, probe responsesKeyProbe) string {
	t.Helper()
	key, ok := responsesProbeString(t, probe, "prompt_cache_key")
	if !ok {
		t.Fatalf("request %s has no prompt_cache_key: %s", probe.path, probe.body)
	}
	if key == "" {
		t.Fatalf("request %s sent an empty prompt_cache_key", probe.path)
	}
	return key
}

func openAIResponsesWireProvider(t *testing.T, baseURL, sessionID string) Provider {
	t.Helper()
	p, err := NewProvider(ProviderInput{
		Type: "openai", Name: "gateway", Model: "fixture", BaseURL: baseURL,
		APIKey: "fixture-key", ProxyURL: "none", RetryDisabled: true, SessionID: sessionID,
		Responses: config.ResponsesModelOptions{UseAPI: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPromptCacheOpenAIResponsesKeyWire(t *testing.T) {
	server, probes := newResponsesKeyServer(t)
	const sessionID = "sess_wire_fixture"
	messages := []Message{{Role: RoleUser, Content: "hello"}}

	p := openAIResponsesWireProvider(t, server.URL+"/v1", sessionID)
	for name, call := range map[string]func() (*Response, error){
		"stream":   func() (*Response, error) { return p.Stream(t.Context(), messages, nil, nil) },
		"complete": func() (*Response, error) { return p.Complete(t.Context(), messages, nil) },
	} {
		if _, err := call(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(*probes) != 2 {
		t.Fatalf("got %d requests, want stream and complete", len(*probes))
	}
	key := regexp.MustCompile(`^[0-9a-f]{64}$`)
	first := responsesProbeKey(t, (*probes)[0])
	if !key.MatchString(first) {
		t.Fatalf("prompt_cache_key = %q, want 64 lower-case hex", first)
	}
	if first == sessionID {
		t.Fatal("prompt_cache_key is the raw session id")
	}
	for i, probe := range *probes {
		if probe.path != "/v1/responses" {
			t.Fatalf("request %d hit %q, want /v1/responses", i, probe.path)
		}
		if got := responsesProbeKey(t, probe); got != first {
			t.Fatalf("request %d prompt_cache_key = %q, want %q", i, got, first)
		}
		for name := range probe.header {
			switch strings.ToLower(name) {
			case "x-session-id", "session_id", "session-id", "x-opencode-session":
				t.Errorf("request %d sent non-standard header %q", i, name)
			}
		}
	}

	// A provider rebuilt for the next turn sends the same key.
	if _, err := openAIResponsesWireProvider(t, server.URL+"/v1", sessionID).Stream(t.Context(), messages, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(*probes) != 3 {
		t.Fatalf("got %d requests, want three", len(*probes))
	}
	if got := responsesProbeKey(t, (*probes)[2]); got != first {
		t.Fatalf("rebuilt provider sent %q, want %q", got, first)
	}
}

func TestPromptCacheOpenAIResponsesKeyScope(t *testing.T) {
	const (
		base    = "https://api.openai.com/v1"
		org     = "org-1"
		project = "project-1"
	)
	seed := ProviderInput{
		Type: "openai", Name: "gateway", Model: "fixture", SessionID: "sess_scope",
		APIKey: "first-key", ProxyURL: "none",
	}
	key := func(in ProviderInput) string { return openAIResponsesPromptCacheKey(in, base, org, project) }
	want := key(seed)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(want) {
		t.Fatalf("key = %q, want 64 lower-case hex", want)
	}
	if want == seed.SessionID {
		t.Fatal("key is the raw session id")
	}

	for name, change := range map[string]func(*ProviderInput){
		"api key rotation": func(in *ProviderInput) { in.APIKey = "rotated-key" },
		"reasoning":        func(in *ProviderInput) { in.ReasoningEffort = "high" },
	} {
		other := seed
		change(&other)
		if got := key(other); got != want {
			t.Errorf("%s changed the key: %q != %q", name, got, want)
		}
	}

	for name, endpoint := range map[string]string{
		"trailing slash": base + "/",
		"userinfo/query": "https://user:pass@api.openai.com/v1?x=1#frag",
	} {
		if got := openAIResponsesPromptCacheKey(seed, endpoint, org, project); got != want {
			t.Errorf("%s endpoint changed the key: %q != %q", name, got, want)
		}
	}

	proxied := seed
	proxied.ProxyURL = "http://127.0.0.1:1080"
	proxiedAuth := seed
	proxiedAuth.ProxyURL = "http://user:secret@127.0.0.1:1080"
	if key(proxiedAuth) != key(proxied) {
		t.Error("proxy credentials changed the key")
	}

	for name, mutate := range map[string]func(*ProviderInput){
		"session":  func(in *ProviderInput) { in.SessionID = "sess_other" },
		"provider": func(in *ProviderInput) { in.Name = "other-row" },
		"model":    func(in *ProviderInput) { in.Model = "other-model" },
		"proxy":    func(in *ProviderInput) { in.ProxyURL = "http://127.0.0.1:1080" },
	} {
		other := seed
		mutate(&other)
		if got := key(other); got == want {
			t.Errorf("%s change kept the key %q", name, got)
		}
	}
	for name, endpoint := range map[string]string{
		"path": "https://api.openai.com/v2",
		"host": "https://other.example.invalid/v1",
	} {
		if got := openAIResponsesPromptCacheKey(seed, endpoint, org, project); got == want {
			t.Errorf("%s change kept the key %q", name, got)
		}
	}
	if got := openAIResponsesPromptCacheKey(seed, base, "org-2", project); got == want {
		t.Errorf("org change kept the key %q", got)
	}
	if got := openAIResponsesPromptCacheKey(seed, base, org, "project-2"); got == want {
		t.Errorf("project change kept the key %q", got)
	}

	for name, in := range map[string]ProviderInput{
		"empty session":      func() ProviderInput { in := seed; in.SessionID = ""; return in }(),
		"whitespace session": func() ProviderInput { in := seed; in.SessionID = "   "; return in }(),
		"invalid proxy":      func() ProviderInput { in := seed; in.ProxyURL = "not-a-proxy"; return in }(),
	} {
		if got := key(in); got != "" {
			t.Errorf("%s produced key %q, want omitted", name, got)
		}
	}
	if got := openAIResponsesPromptCacheKey(seed, "relative/base", org, project); got != "" {
		t.Errorf("base without host produced key %q, want omitted", got)
	}
}

func TestPromptCacheOpenAIResponsesKeyOmitted(t *testing.T) {
	server, probes := newResponsesKeyServer(t)
	messages := []Message{{Role: RoleUser, Content: "hello"}}
	for _, sessionID := range []string{"", "   "} {
		p := openAIResponsesWireProvider(t, server.URL+"/v1", sessionID)
		if _, err := p.Stream(t.Context(), messages, nil, nil); err != nil {
			t.Fatalf("session %q: %v", sessionID, err)
		}
	}
	if len(*probes) != 2 {
		t.Fatalf("got %d requests, want two", len(*probes))
	}
	for i, probe := range *probes {
		if _, ok := probe.body["prompt_cache_key"]; ok {
			t.Errorf("request %d sent prompt_cache_key without a conversation id", i)
		}
	}

	// The Chat Completions path stays untouched.
	chat, err := NewProvider(ProviderInput{
		Type: "openai", Name: "gateway", Model: "fixture", BaseURL: server.URL + "/v1",
		APIKey: "fixture-key", ProxyURL: "none", RetryDisabled: true, SessionID: "sess_chat",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Complete(t.Context(), messages, nil); err != nil {
		t.Fatalf("chat completion: %v", err)
	}
	if len(*probes) != 3 {
		t.Fatalf("got %d requests, want the chat completion", len(*probes))
	}
	last := (*probes)[2]
	if last.path != "/v1/chat/completions" {
		t.Fatalf("chat completion hit %q", last.path)
	}
	if _, ok := last.body["prompt_cache_key"]; ok {
		t.Error("chat completion sent prompt_cache_key")
	}
}

func TestPromptCacheOpenAIResponsesKeyReplayCompatibility(t *testing.T) {
	server, probes := newResponsesKeyServer(t)
	on := true
	in := ProviderInput{
		Type: "openai", Name: "gateway", Model: "fixture", BaseURL: server.URL + "/v1",
		APIKey: "fixture-key", ProxyURL: "none", SessionID: "sess_replay",
		Responses: config.ResponsesModelOptions{UseAPI: true, LosslessReplay: &on},
	}
	hc, err := HTTPClientForProviderProxy("none")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := newAPIResponsesProvider(in, hc)
	if err != nil {
		t.Fatal(err)
	}
	// A provider built before this change carried no prompt cache key.
	old := *provider
	old.promptCacheKey = ""
	messages := []Message{{Role: RoleSystem, Content: "standing"}, {Role: RoleUser, Content: "question"}}
	first, err := old.Stream(t.Context(), messages, nil, nil)
	if err != nil {
		t.Fatalf("old provider stream: %v", err)
	}
	if first == nil || first.ResponsesReplay == nil {
		t.Fatalf("old provider captured no replay: %+v, %v", first, err)
	}
	if len(*probes) != 1 {
		t.Fatalf("got %d requests, want one", len(*probes))
	}
	if _, ok := (*probes)[0].body["prompt_cache_key"]; ok {
		t.Fatal("the old provider sent a prompt cache key")
	}

	messages = append(messages,
		Message{Role: RoleAssistant, Content: first.Content, ResponsesReplay: first.ResponsesReplay},
		Message{Role: RoleUser, Content: "continue"},
	)
	second, err := provider.Stream(t.Context(), messages, nil, nil)
	if err != nil {
		t.Fatalf("provider with key rejected an older receipt: %v", err)
	}
	if second == nil || second.ResponsesReplay == nil {
		t.Fatalf("replayed response captured no replay: %+v, %v", second, err)
	}
	if len(*probes) != 2 {
		t.Fatalf("got %d requests, want two", len(*probes))
	}
	if key := responsesProbeKey(t, (*probes)[1]); key == "" {
		t.Fatal("request with key lost prompt_cache_key")
	}
	if input := string((*probes)[1].body["input"]); !strings.Contains(input, `"phase":"commentary"`) {
		t.Fatalf("replay receipt was not replayed into the request input: %s", input)
	}
}

func TestPromptCacheOpenAIResponsesKeyServiceTier(t *testing.T) {
	var captured map[string]json.RawMessage
	transport := replayRoundTripper(func(req *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(req.Body).Decode(&captured); err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + replayTextItem + `]}`)),
		}, nil
	})
	tier := "priority"
	provider, err := newAPIResponsesProvider(ProviderInput{
		Type: "openai", Name: "gateway", Model: "fixture", BaseURL: "https://api.openai.com/v1",
		APIKey: "fixture-key", ProxyURL: "none", SessionID: "sess_tier", ServiceTier: &tier,
		Responses: config.ResponsesModelOptions{UseAPI: true},
	}, &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Complete(t.Context(), []Message{{Role: RoleUser, Content: "tier"}}, nil); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if key, ok := responsesProbeString(t, responsesKeyProbe{body: captured}, "prompt_cache_key"); !ok || key == "" {
		t.Fatalf("prompt_cache_key missing next to service_tier: %s", captured)
	}
	if tierValue, _ := responsesProbeString(t, responsesKeyProbe{body: captured}, "service_tier"); tierValue != "priority" {
		t.Fatalf("service_tier = %q, want priority", tierValue)
	}
}
