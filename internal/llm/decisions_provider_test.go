package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestDecisionForProviderProtocols(t *testing.T) {
	for _, tc := range []struct{ api, path, body string }{
		{"systemone", "/systemone", `{"answers":{"safety":{"choice":"safe","probabilities":{"safe":0.9,"unsafe":0.1}}}}`},
		{"decisions", "/decisions", `{"answers":[{"type":"choice","name":"safety","choice":"safe","probabilities":[{"value":"safe","probability":0.9},{"value":"unsafe","probability":0.1}]}]}`},
	} {
		t.Run(tc.api, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					t.Errorf("path = %s", r.URL.Path)
				}
				if r.Header.Get("Authorization") != "" {
					t.Errorf("unexpected auth")
				}
				var v map[string]any
				if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
					t.Error(err)
				}
				if tc.api == "decisions" {
					if _, ok := v["input"]; !ok {
						t.Error("missing input")
					}
					if _, ok := v["questions"].([]any); !ok {
						t.Error("questions not array")
					}
				} else if _, ok := v["state"]; !ok {
					t.Error("missing state")
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			p := config.ProviderConfig{Name: "local", Type: "openai", APIBase: srv.URL, Proxy: "none"}
			d, err := DecisionForProvider(context.Background(), p, "", "model", tc.api, DecisionSubject{Command: "ls"})
			if err != nil || d.Probability(DecisionUnsafe) > 0.11 {
				t.Fatalf("decision=%+v err=%v", d, err)
			}
		})
	}
}

func TestDecisionForProviderRejectsMissingProbabilitiesAndRedirects(t *testing.T) {
	for _, api := range []string{"systemone", "decisions"} {
		t.Run(api, func(t *testing.T) {
			calls := 0
			redirect := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if redirect {
					http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
					return
				}
				if api == "systemone" {
					_, _ = w.Write([]byte(`{"answers":{"safety":"safe"}}`))
				} else {
					_, _ = w.Write([]byte(`{"answers":[{"type":"choice","name":"safety","choice":"safe"}]}`))
				}
			}))
			defer srv.Close()
			p := config.ProviderConfig{Name: "local", Type: "openai", APIBase: srv.URL, Proxy: "none"}
			if _, err := DecisionForProvider(context.Background(), p, "", "model", api, DecisionSubject{}); err == nil {
				t.Fatal("accepted missing probabilities")
			}
			redirect = true
			if _, err := DecisionForProvider(context.Background(), p, "", "model", api, DecisionSubject{}); err == nil {
				t.Fatal("accepted redirect")
			}
			if calls != 2 {
				t.Fatalf("calls=%d", calls)
			}
		})
	}
}

func TestDecisionErrorsDoNotEchoUpstream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"detail":"private command secret"}`))
	}))
	defer srv.Close()
	_, err := DecisionForProvider(context.Background(), config.ProviderConfig{Name: "local", Type: "openai", APIBase: srv.URL, Proxy: "none"}, "", "model", "decisions", DecisionSubject{})
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("err=%v", err)
	}
}

func TestStrictDecisionRejectsMalformedAnswers(t *testing.T) {
	for _, tc := range []struct{ api, body string }{
		{"systemone", `{"answers":{"safety":{"choice":"safe","label":"unsafe","probabilities":{"safe":1,"unsafe":0}}}}`},
		{"systemone", `{"usage":{"state_truncated":null},"answers":{"safety":{"choice":"safe","probabilities":{"safe":1,"unsafe":0}}}}`},
		{"decisions", `{"state_truncated":null,"answers":[{"type":"choice","name":"safety","choice":"safe","probabilities":[{"value":"safe","probability":1},{"value":"unsafe","probability":0}]}]}`},
		{"systemone", `{"answers":{"safety":{"type":"refusal","choice":"safe","probabilities":{"safe":1,"unsafe":0}}}}`},
		{"systemone", `{"answers":{"safety":{"type":"score","choice":"safe","probabilities":{"safe":1,"unsafe":0}}}}`},
		{"systemone", `{"answers":{"safety":{"choice":"safe","probabilities":{"safe":1,"unsafe":1,"unsafe":0}}}}`},
		{"systemone", `{"answers":{"safety":{"choice":"safe","probabilities":{"safe":0.91,"unsafe":0.92}}}}`},
		{"systemone", `{"answers":{"safety":{"choice":"safe","probabilities":{"safe":1,"unsafe":null}}}}`},
		{"systemone", `{"answers":{"safety":{"choice":"safe","probabilities":{"safe":1}}}}`},
		{"decisions", `{"answers":[{"type":"choice","name":"safety","choice":"safe","probabilities":[{"value":"safe","probability":1},{"value":"unsafe","probability":null}]}]}`},
		{"decisions", `{"answers":[{"type":"choice","name":"safety","choice":"safe","probabilities":[{"value":"safe","probability":1},{"value":"safe","probability":0}]}]}`},
		{"decisions", `{"answers":[{"type":"refusal","name":"safety"}]}`},
	} {
		if _, err := decodeStrictDecision([]byte(tc.body), tc.api); err == nil {
			t.Errorf("accepted %s", tc.body)
		}
	}
}

func TestDecisionLocalDoesNotInheritNeuralDeepCredential(t *testing.T) {
	t.Setenv("NEURALDEEP_API_KEY", "nd-private-key")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("unexpected authorization %q", got)
		}
		_, _ = w.Write([]byte(`{"answers":{"safety":{"choice":"safe","probabilities":{"safe":1,"unsafe":0}}}}`))
	}))
	defer srv.Close()
	_, err := DecisionForProvider(context.Background(), config.ProviderConfig{Name: "local", Type: "openai", APIBase: srv.URL, Proxy: "none"}, "", "m", "systemone", DecisionSubject{})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeDecisionRoutes(t *testing.T) {
	t.Setenv(EnvOpenCodeBaseURL, "")
	for _, tc := range []struct{ base, api, want string }{
		{opencodeGoBaseURL, "systemone", "https://opencode.ai/inference/go/systemone/v1/systemone"},
		{opencodeConsoleBaseURL, "systemone", "https://opencode.ai/inference/systemone/v1/systemone"},
		{opencodeGoBaseURL, "decisions", "https://opencode.ai/inference/go/openai/v1/decisions"},
		{opencodeConsoleBaseURL, "decisions", "https://opencode.ai/inference/openai/v1/decisions"},
	} {
		if got := opencodeDecisionBase(tc.base, tc.api) + "/" + tc.api; got != tc.want {
			t.Errorf("got %s want %s", got, tc.want)
		}
	}
}

func TestDecisionLegacyRejectsAmbiguousPayload(t *testing.T) {
	for _, body := range []string{
		`{"answers":{"safety":"unsafe","safety":"safe"}}`,
		`{"state_truncated":true,"state_truncated":false,"answers":{"safety":"safe"}}`,
		`{"usage":{"state_truncated":true,"STATE_TRUNCATED":false},"answers":{"safety":"safe"}}`,
		`{"answers":{"safety":{"choice":"safe","probabilities":{"unsafe":null}}}}`,
		`{"answers":{"safety":{"choice":"safe","probabilities":null}}}`,
		`{"answers":{"safety":{"type":"refusal","choice":"safe"}}}`,
		`{"answers":{"safety":{"refusal":"no","choice":"safe"}}}`,
		`{"answers":{"safety":{"choice":"safe","decision":"unsafe"}}}`,
		`{"answers":{"safety":{"choice":null,"decision":"safe"}}}`,
		`{"Usage":{"state_truncated":null},"answers":{"safety":"safe"}}`,
	} {
		if d, err := neuralDeepDecodeDecision([]byte(body)); err == nil {
			t.Errorf("accepted %s: %+v", body, d)
		}
	}
}

func TestDecisionOpenAIOfficialRequiresCredential(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	calls := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(http.StatusBadGateway) }))
	defer proxy.Close()
	for _, base := range []string{"", OpenAIDefaultAPIBase(), OpenAIDefaultAPIBase() + "/"} {
		p := config.ProviderConfig{Name: "openai", Type: "openai", APIBase: base, Proxy: proxy.URL}
		_, err := DecisionForProvider(context.Background(), p, "", "model", "decisions", DecisionSubject{})
		de, ok := IsNeuralDeepDecisionError(err)
		if !ok || de.Kind != NeuralDeepDecisionUnauthorized {
			t.Errorf("base %q: err=%v", base, err)
		}
	}
	if calls != 0 {
		t.Errorf("proxy saw %d requests", calls)
	}
}
