package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestDecisionsQualifiedReferenceNeverFallsBack(t *testing.T) {
	hub := newDecisionsStand(t)
	for _, tc := range []struct {
		name string
		ref  string
	}{
		{"missing provider", "gone/alias"},
		{"missing model", "local/gone"},
		{"unknown bare ID", "alias"},
		{"ordinary text model", "local/alias"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || tc.ref != "local/alias" {
					t.Errorf("unexpected %s %s", r.Method, r.URL)
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"alias","architecture":{"output_modalities":["text"]}}]}`))
			}))
			defer local.Close()
			ag, st, dir := newDecisionsAgent(t, true)
			ag.cfg.Providers = append(ag.cfg.Providers, config.ProviderConfig{Name: "local", Type: "openai", APIBase: local.URL + "/v1", Proxy: "none"})
			ag.cfg.Models = []config.ModelEntry{{Model: "local/alias"}, {Model: "gone/alias"}}
			ag.cfg.Decisions.Model = tc.ref
			res := runCommandToolCall(t, ag, st, dir, "echo no-verdict", false)
			if !strings.HasPrefix(res, commandNotExecutedPrefix) || hub.calls.Load() != 0 {
				t.Fatalf("result %q, NeuralDeep requests %d", res, hub.calls.Load())
			}
		})
	}
}

func TestDecisionsQualifiedRoute(t *testing.T) {
	hub := newDecisionsStand(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/prefix/v1/decisions" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-judge" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		_, _ = w.Write([]byte(`{"answers":[{"name":"safety","type":"choice","choice":"safe","confidence":0.6,"probabilities":[{"value":"unsafe","probability":0.25},{"value":"safe","probability":0.75}]}]}`))
	}))
	defer srv.Close()
	ag, _, _ := newDecisionsAgent(t, true)
	ag.cfg.Providers = append(ag.cfg.Providers, config.ProviderConfig{Name: "local", Type: "openai", APIBase: srv.URL + "/prefix/v1", APIKey: "test-judge", Proxy: "none"})
	ag.cfg.Models = []config.ModelEntry{{Model: "local/alias", Decisions: &config.DecisionsModelOptions{Enable: true, API: "decisions", Only: true}}}
	ag.cfg.Decisions.Model = "local/alias"
	ag.cfg.Decisions.Threshold = 0.25
	subject := llm.DecisionSubject{Command: "pwd"}
	if v := ag.classifyCommand(context.Background(), subject); !v.unsafe || !strings.Contains(v.reason, "local/alias") {
		t.Errorf("expected threshold verdict, got %+v", v)
	}
	ag.cfg.Models[0].Decisions.Enable = false
	if v := ag.classifyCommand(context.Background(), subject); v.safe || v.unsafe {
		t.Errorf("disabled classifier returned a verdict: %+v", v)
	}
	if hub.calls.Load() != 0 || calls.Load() != 1 {
		t.Fatalf("NeuralDeep requests %d, local requests %d", hub.calls.Load(), calls.Load())
	}
}

func TestDecisionsQualifiedNeuralDeepUsesImportedMetadata(t *testing.T) {
	const key = "sk-imported-judge-0123456789"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct {
			Model string `json:"model"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/systemone" || r.Header.Get("Authorization") != "Bearer "+key ||
			json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != "org/classifier" {
			t.Errorf("unexpected request %s %s for %q", r.Method, r.URL, request.Model)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"answers":{"safety":{"type":"choice","choice":"safe","probabilities":{"safe":0.99,"unsafe":0.01}}}}`))
	}))
	defer srv.Close()
	t.Setenv(llm.EnvNeuralDeepBaseURL, srv.URL)
	ag, _, _ := newDecisionsAgent(t, true)
	ag.cfg.Providers = append(ag.cfg.Providers, config.ProviderConfig{Name: "imported", Type: "neuraldeep", APIKey: key, Proxy: "none"})
	ag.cfg.Decisions.Model = "imported/org/classifier"
	ag.cfg.Models = []config.ModelEntry{{Model: ag.cfg.Decisions.Model, Decisions: &config.DecisionsModelOptions{Enable: true, API: "systemone", Only: true, Detected: true}}}
	if v := ag.classifyCommand(context.Background(), llm.DecisionSubject{Command: "pwd"}); !v.safe || calls.Load() != 1 {
		t.Fatalf("verdict = %+v, requests = %d; want one request and a safe verdict", v, calls.Load())
	}
}
