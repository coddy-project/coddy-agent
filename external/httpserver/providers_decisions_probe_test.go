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
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func decisionProbeConfig(upstreamURL string, home string) *config.Config {
	return &config.Config{
		Paths: config.Paths{Home: home, CWD: home},
		Providers: []config.ProviderConfig{{
			Name:    "local",
			Type:    "openai",
			APIBase: upstreamURL,
			APIKey:  "sk-probe-secret",
			Proxy:   "none",
		}},
	}
}

func postDecisionProbe(t *testing.T, url string, body any, contentType ...string) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	ct := "application/json"
	if len(contentType) > 0 {
		ct = contentType[0]
	}
	res, err := http.Post(url, ct, bytes.NewReader(raw))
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

func TestProviderDecisionsProbeUsesSavedProviderAndSyntheticSubject(t *testing.T) {
	for _, api := range []string{"systemone", "decisions"} {
		t.Run(api, func(t *testing.T) {
			var calls atomic.Int32
			var gotAuth atomic.Value
			var gotBody atomic.Value
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				gotAuth.Store(r.Header.Get("Authorization"))
				raw, _ := io.ReadAll(r.Body)
				gotBody.Store(string(raw))
				wantPath := "/" + api
				if r.URL.Path != wantPath {
					t.Errorf("path = %q, want %q", r.URL.Path, wantPath)
				}
				w.Header().Set("Content-Type", "application/json")
				if api == "systemone" {
					_, _ = w.Write([]byte(`{"answers":{"safety":{"choice":"safe","probabilities":{"safe":0.99,"unsafe":0.01}}}}`))
				} else {
					_, _ = w.Write([]byte(`{"answers":[{"type":"choice","name":"safety","choice":"safe","probabilities":[{"value":"safe","probability":0.99},{"value":"unsafe","probability":0.01}]}]}`))
				}
			}))
			defer upstream.Close()

			home := t.TempDir()
			ts := newProviderModelsServer(t, decisionProbeConfig(upstream.URL, home))
			res := postDecisionProbe(t, ts.URL+"/coddy/providers/decisions/probe", map[string]any{
				"provider": "local",
				"model":    "vendor/model-with/slashes",
				"api":      api,
			})
			body := readBodyString(t, res)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", res.StatusCode, body)
			}
			var answer struct {
				OK bool `json:"ok"`
			}
			if err := json.Unmarshal([]byte(body), &answer); err != nil || !answer.OK {
				t.Fatalf("answer = %s, want {ok:true}", body)
			}
			if calls.Load() != 1 {
				t.Fatalf("upstream calls = %d, want 1", calls.Load())
			}
			if got := gotAuth.Load(); got != "Bearer sk-probe-secret" {
				t.Fatalf("authorization = %v", got)
			}
			payload := gotBody.Load().(string)
			if !strings.Contains(payload, `"vendor/model-with/slashes"`) {
				t.Fatalf("probe did not send the bare API model id: %s", payload)
			}
			if !strings.Contains(payload, "command: pwd") {
				t.Fatalf("probe did not use the fixed benign subject: %s", payload)
			}
			if strings.Contains(payload, upstream.URL) {
				t.Fatalf("probe sent endpoint data: %s", payload)
			}
			var wire map[string]any
			if err := json.Unmarshal([]byte(payload), &wire); err != nil {
				t.Fatal(err)
			}
			subject, _ := wire["state"].(string)
			if api == "decisions" {
				subject, _ = wire["input"].(string)
			}
			if subject != "command: pwd" {
				t.Fatalf("subject = %q, want exactly command: pwd", subject)
			}
		})
	}
}

func TestProviderDecisionsProbeValidation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("upstream must not be called")
	}))
	defer upstream.Close()
	home := t.TempDir()
	ts := newProviderModelsServer(t, decisionProbeConfig(upstream.URL, home))
	endpoint := ts.URL + "/coddy/providers/decisions/probe"

	for _, tc := range []struct {
		name        string
		body        any
		contentType string
		wantStatus  int
	}{
		{"unknown provider", map[string]any{"provider": "missing", "model": "x", "api": "systemone"}, "application/json", http.StatusNotFound},
		{"empty provider", map[string]any{"provider": "", "model": "x", "api": "systemone"}, "application/json", http.StatusBadRequest},
		{"empty model", map[string]any{"provider": "local", "model": "", "api": "systemone"}, "application/json", http.StatusBadRequest},
		{"unknown api", map[string]any{"provider": "local", "model": "x", "api": "legacy"}, "application/json", http.StatusBadRequest},
		{"client url rejected", map[string]any{"provider": "local", "model": "x", "api": "systemone", "api_base": upstream.URL}, "application/json", http.StatusBadRequest},
		{"plain content type", map[string]any{"provider": "local", "model": "x", "api": "systemone"}, "text/plain", http.StatusUnsupportedMediaType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := postDecisionProbe(t, endpoint, tc.body, tc.contentType)
			body := readBodyString(t, res)
			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", res.StatusCode, tc.wantStatus, body)
			}
		})
	}
}

func TestProviderDecisionsProbeRequiresConfiguredAuth(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("an unauthenticated probe reached the provider")
	}))
	defer upstream.Close()
	cfg := decisionProbeConfig(upstream.URL, t.TempDir())
	cfg.HTTPServer.AuthToken = "test-http-token"
	_, ts := authTestServer(t, cfg)
	res := postDecisionProbe(t, ts.URL+"/coddy/providers/decisions/probe", map[string]string{
		"provider": "local", "model": "model", "api": "systemone",
	})
	if body := readBodyString(t, res); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated probe -> %d, want 401: %s", res.StatusCode, body)
	}
}

func TestProviderDecisionsProbeFailureIsSanitizedOrdinaryError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"upstream secret detail sk-probe-secret"}`))
	}))
	defer upstream.Close()
	home := t.TempDir()
	ts := newProviderModelsServer(t, decisionProbeConfig(upstream.URL, home))

	res := postDecisionProbe(t, ts.URL+"/coddy/providers/decisions/probe", map[string]any{
		"provider": "local",
		"model":    "missing-model",
		"api":      "systemone",
	})
	body := readBodyString(t, res)
	if res.StatusCode != http.StatusBadGateway {
		t.Fatalf("incompatible probe -> %d, want 502: %s", res.StatusCode, body)
	}
	if !strings.Contains(body, `"error"`) {
		t.Fatalf("error is not an ordinary JSON error: %s", body)
	}
	if strings.Contains(body, "upstream secret detail") || strings.Contains(body, "sk-probe-secret") || strings.Contains(body, upstream.URL) {
		t.Fatalf("error leaks upstream detail, credential or URL: %s", body)
	}
}

func TestProviderModelsRetainDecisionOnlyMetadata(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"classifier","type":"decision","api":{"systemone":{}}}]}`)
	}))
	defer upstream.Close()
	ts := newProviderModelsServer(t, decisionProbeConfig(upstream.URL, t.TempDir()))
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

	res = postDecisionProbe(t, ts.URL+"/v1/chat/completions", map[string]any{
		"model":    "local/decision",
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	})
	body := readBodyString(t, res)
	if res.StatusCode != http.StatusNotFound || !strings.Contains(body, "model_not_found") {
		t.Fatalf("direct completion with decision-only model -> %d, want 404 model_not_found: %s", res.StatusCode, body)
	}
}
