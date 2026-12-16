//go:build http

package httpserver

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func decisionListingConfig(upstreamURL string, home string) *config.Config {
	return &config.Config{
		Paths: config.Paths{Home: home, CWD: home},
		Providers: []config.ProviderConfig{{
			Name:    "local",
			Type:    "openai",
			APIBase: upstreamURL,
			Proxy:   "none",
		}},
	}
}

func postDecisionChatRequest(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func readBodyString(t *testing.T, res *http.Response) string {
	t.Helper()
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestProviderModelsRetainDecisionOnlyMetadata(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"classifier","type":"decision","api":{"systemone":{}}}]}`)
	}))
	defer upstream.Close()
	ts := newProviderModelsServer(t, decisionListingConfig(upstream.URL, t.TempDir()))
	res, err := http.Get(ts.URL + "/coddy/providers/local/models")
	if err != nil {
		t.Fatal(err)
	}
	body := readBodyString(t, res)
	var result struct {
		OK     bool `json:"ok"`
		Models []struct {
			ID        string                       `json:"id"`
			Decisions config.DecisionsModelOptions `json:"decisions"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	want := config.DecisionsModelOptions{Enable: true, API: "systemone", Only: true}
	if res.StatusCode != http.StatusOK || !result.OK || len(result.Models) != 1 || result.Models[0].ID != "classifier" || result.Models[0].Decisions != want {
		t.Fatalf("provider listing lost the decision-only model or its metadata: %s", body)
	}
}

func decisionFilterHTTPConfig() *config.Config {
	return &config.Config{
		Providers: []config.ProviderConfig{{Name: "local", Type: "openai", APIBase: "http://127.0.0.1:1"}},
		Models: []config.ModelEntry{
			{Model: "local/chat"},
			{Model: "local/decision", Decisions: &config.DecisionsModelOptions{Enable: true, API: "systemone", Only: true}},
		},
	}
}

func TestDecisionOnlyModelsAreNotListedOrAcceptedForChat(t *testing.T) {
	srv := New(decisionFilterHTTPConfig(), nil, slog.New(slog.DiscardHandler), t.TempDir())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	res, err := http.Get(ts.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	listing := readBodyString(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models -> %d: %s", res.StatusCode, listing)
	}
	if !strings.Contains(listing, `"local/chat"`) {
		t.Fatalf("chat model missing from listing: %s", listing)
	}
	if strings.Contains(listing, "local/decision") {
		t.Fatalf("decision-only model listed for chat: %s", listing)
	}

	res, err = http.Get(ts.URL + "/v1/models/local%2Fdecision")
	if err != nil {
		t.Fatal(err)
	}
	_ = readBodyString(t, res)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("GET decision-only row -> %d, want 404", res.StatusCode)
	}

	res = postDecisionChatRequest(t, ts.URL+"/v1/chat/completions", map[string]any{
		"model":    "local/decision",
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	})
	body := readBodyString(t, res)
	if res.StatusCode != http.StatusNotFound || !strings.Contains(body, "model_not_found") {
		t.Fatalf("direct completion with decision-only model -> %d, want 404 model_not_found: %s", res.StatusCode, body)
	}
}
