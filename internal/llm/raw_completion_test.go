package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenAIRawCompletionUsesCompletionsEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/completions" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Prompt string   `json:"prompt"`
			Stop   []string `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Prompt != "before<cursor>after" || len(body.Stop) != 1 || body.Stop[0] != "\n\n" {
			t.Errorf("request: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cmpl_1","model":"test","choices":[{"text":"inserted"}],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`))
	}))
	defer server.Close()
	provider, err := NewProvider(ProviderInput{Type: "openai", Model: "test", BaseURL: server.URL + "/v1", RetryDisabled: true})
	if err != nil {
		t.Fatal(err)
	}
	completer, ok := AsRawCompleter(provider)
	if !ok {
		t.Fatal("OpenAI provider does not expose raw completion")
	}
	response, err := completer.CompleteRaw(context.Background(), "before<cursor>after", []string{"\n\n"})
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "inserted" || response.InputTokens+response.OutputTokens != 6 {
		t.Fatalf("response: %+v", response)
	}
}
