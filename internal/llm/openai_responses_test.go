package llm

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestPromptCacheOpenAIResponsesBlockingFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
		overflow         bool
	}{
		{"null", `null`, "missing terminal answer", 200, false},
		{"duplicate call", `{"status":"completed","output":[` + replayCallItem + `,` + replayCallItem + `]}`, "invalid terminal output", 200, false},
		{"ambiguous call type", `{"status":"completed","output":[` + strings.Replace(replayCallItem, `"type":"function_call"`, `"Type":"message","type":"function_call"`, 1) + `]}`, "invalid terminal output", 200, false},
		{"HTTP error", `{"error":{"code":"context_length_exceeded","message":"private-echo"}}`, "HTTP 400", 400, true},
		{"terminal failure", `{"status":"failed","error":{"code":"context_length_exceeded","message":"private-echo"}}`, "reported an error", 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			p, err := NewProvider(ProviderInput{Type: "openai", Model: "fixture", BaseURL: server.URL,
				APIKey: "fixture-key", ProxyURL: "none", RetryDisabled: true, Responses: config.ResponsesModelOptions{UseAPI: true}})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := p.Complete(t.Context(), []Message{{Role: RoleUser, Content: "test"}}, nil)
			if resp != nil || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-echo") || IsContextOverflow(err) != tc.overflow {
				t.Fatalf("expected safe %q error with overflow=%t; result present: %t; error: %v", tc.want, tc.overflow, resp != nil, err)
			}
		})
	}
}

func TestPromptCacheOpenAIResponsesValidatesWithoutReplay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{replayTextDelta, replayDone(1, replayCallItem), replayCompleted(`,"output":[` + replayTextItem + `]`)} {
			_, _ = io.WriteString(w, "data: "+event+"\n\n")
		}
	}))
	defer server.Close()
	p, err := NewProvider(ProviderInput{Type: "openai", Model: "fixture", BaseURL: server.URL,
		APIKey: "fixture-key", ProxyURL: "none", RetryDisabled: true, Responses: config.ResponsesModelOptions{UseAPI: true}})
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	resp, err := p.Stream(t.Context(), []Message{{Role: RoleUser, Content: "test"}}, nil, func(chunk StreamChunk) {
		if chunk.ToolCall != nil {
			calls++
		}
	})
	if !IsResponsesProtocolError(err) || resp == nil || resp.Content != "Checking" || calls != 0 || len(resp.ToolCalls) != 0 || resp.ResponsesReplay != nil {
		t.Fatalf("expected a non-executable partial, got %#v, %v, %d emitted calls", resp, err, calls)
	}
}
