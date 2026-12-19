package llm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenCodeModelMetadataIsolation(t *testing.T) {
	// Optional fields must not break another row, or affect the same id
	// behind a different provider protocol.
	opencodeConfigTestCatalog(t, `{"data":[
		{"id":"a","limit":{"context":65536,"output":"2048"},"capabilities":{"reasoning":{"effort":["high","HIGH","off"," max ",""],"default":{"type":"effort","value":"low"}}},
		 "cost":{"text":{"input":{"price":0,"cache":{"read":0}},"output":{"price":0}}}},
		{"id":"b","limit":{"context":128000,"output":-1},"capabilities":{"reasoning":{"effort":"bad"}},"cost":{"text":{"input":{"price":0.2}}}},
		{"id":"c","limit":{"output":"oops"},"capabilities":{"reasoning":{"toggle":true}},"cost":{"text":{"input":{"price":2},"output":{"price":-1}}}},
		{"id":"d","capabilities":{"reasoning":{"effort":[]}},"cost":{"text":{"input":{"price":2},"output":{"price":4}}}}
	]}`)
	for _, provider := range []string{"opencode", "openai"} {
		rows, err := ListModels(t.Context(), ProviderInput{Type: provider, BaseURL: opencodeAPIBase(""), APIKey: "test"})
		if err != nil || len(rows) != 4 {
			t.Fatalf("%s: %v, %v", provider, rows, err)
		}
		a, b, c, d := rows[0], rows[1], rows[2], rows[3]
		if provider == "openai" {
			if a.ContextWindow != 65536 || a.MaxTokens != 0 || a.MaxOutputTokens != 0 || a.ReasoningLevels != nil || a.Price != nil {
				t.Fatalf("OpenCode fields leaked: %+v", a)
			}
			continue
		}
		if a.MaxTokens != 2048 || a.ReasoningLevels == nil || strings.Join(*a.ReasoningLevels, ",") != "high,max" || a.ReasoningDefault != "" ||
			a.Price == nil || a.Price.Cached == nil || *a.Price.Cached != 0 {
			t.Errorf("valid fields: %+v", a)
		}
		for _, row := range []ModelEntry{b, c} {
			if row.MaxTokens != 0 || row.MaxOutputTokens != 0 || row.Price != nil || row.ReasoningLevels != nil {
				t.Errorf("bad metadata: %+v", row)
			}
		}
		if b.ContextWindow != 128000 || d.Price == nil || d.Price.Cached != nil || d.ReasoningLevels == nil || len(*d.ReasoningLevels) != 0 {
			t.Errorf("missing and explicit values: %+v, %+v", b, d)
		}
	}
}

func TestOpenCodeListingUsesSelectedGateway(t *testing.T) {
	t.Setenv(EnvOpenCodeBaseURL, "")
	stand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		level := map[string]string{"/go/v1/models": "low", "/v1/models": "high"}[r.URL.Path]
		_, _ = w.Write([]byte(`{"data":[{"id":"shared","capabilities":{"reasoning":{"effort":["` + level + `"]}}}]}`))
	}))
	defer stand.Close()
	original := opencodeEndpoints
	opencodeEndpoints = []string{stand.URL + "/go/v1", stand.URL + "/v1"}
	t.Cleanup(func() { opencodeEndpoints = original })
	for i, want := range []string{"low", "high"} {
		base := opencodeEndpoints[i]
		rows, err := ListModels(t.Context(), ProviderInput{Type: "opencode", BaseURL: base, ProxyURL: "none"})
		if err != nil || len(rows) != 1 || rows[0].ReasoningLevels == nil || strings.Join(*rows[0].ReasoningLevels, ",") != want {
			t.Fatalf("%s: want %s, got %+v, %v", base, want, rows, err)
		}
	}
}

func TestOpenCodePartialLimitsAndDefault(t *testing.T) {
	var m ModelEntry
	m.readOpenCodeMetadata([]byte(`{"output":2048}`), []byte(`{"reasoning":{"effort":["HIGH"],"default":{"type":"effort","value":" HIGH "}}}`), nil)
	if m.MaxTokens != 2048 || m.ContextWindow != 0 {
		t.Errorf("output-only limit: %+v", m)
	}
	if m.ReasoningDefault != "high" {
		t.Errorf("default effort = %q, want high", m.ReasoningDefault)
	}
	m.readOpenCodeMetadata([]byte(`{"output":384000}`), nil, nil)
	if m.MaxTokens <= 0 || m.MaxTokens > 8192 || m.MaxOutputTokens != 384000 {
		t.Errorf("unbounded starting budget: %+v", m)
	}
}

func TestOpenCodeMessagesEffortBudget(t *testing.T) {
	client, err := HTTPClientForProviderProxy("none")
	if err != nil {
		t.Fatal(err)
	}
	var previous int64
	for _, level := range []string{"high", "xhigh", "max"} {
		provider, err := newOpenCodeProvider(ProviderInput{Model: "qwen4-max", MaxTokens: 8192, ReasoningEffort: level}, client)
		if err != nil {
			t.Fatal(err)
		}
		p := provider.(*anthropicProvider)
		body, err := json.Marshal(p.buildParams("", nil, nil))
		if err != nil {
			t.Fatal(err)
		}
		var request struct {
			Thinking struct {
				Budget int64 `json:"budget_tokens"`
			} `json:"thinking"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Fatal(err)
		}
		budget := request.Thinking.Budget
		if !p.thinkingEnabled() || budget <= previous || budget >= 8192 {
			t.Fatalf("%s budget %d after %d", level, budget, previous)
		}
		previous = budget
	}
	if anthropicThinkingBudget("xhigh", 8192) != 0 {
		t.Fatal("ordinary Messages provider changed")
	}
}
