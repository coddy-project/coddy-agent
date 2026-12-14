package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheResponsesFoldProvenance(t *testing.T) {
	const model = "fixture/model"
	for _, change := range []string{"none", "permission", "grant", "rules", "reload", "reload with retired agent", "reload with detached agent"} {
		t.Run(change, func(t *testing.T) {
			var calls atomic.Int32
			old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer old-key" {
					t.Error("unexpected method, route or credential")
					http.Error(w, "unexpected provider request", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"resp_fixture","status":"completed","output":[{"type":"message","id":"msg_fixture","status":"completed","role":"assistant","content":[{"type":"output_text","text":"folded summary","annotations":[]}]}]}`)
			}))
			t.Cleanup(old.Close)
			next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("cached fold must not contact the replacement route with the retired turn")
				http.Error(w, "unexpected provider request", http.StatusBadRequest)
			}))
			t.Cleanup(next.Close)

			on, off := true, false
			cfg := &config.Config{
				Paths:     config.Paths{Home: t.TempDir()},
				Agent:     config.Agent{Model: model},
				Providers: []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: old.URL + "/v1", APIKey: "old-key", Proxy: "none"}},
				Models: []config.ModelEntry{{Model: model, MaxContextTokens: 8192, MaxTokens: 1024,
					Responses: &config.ResponsesModelOptions{UseAPI: true, DynamicInstructions: &off, LosslessReplay: &on}}},
			}
			st := seededCompactState(t, 2)
			mgr := session.NewManager(cfg, nil, nil, nil, st.GetCWD(), nil)
			newAgent := func(c *config.Config) *Agent {
				a := NewAgent(c, st, resumePermissionSender{}, nil)
				a.SetSubagentRuntime(mgr)
				return a
			}
			a := newAgent(cfg)
			transport, err := a.getProvider(string(session.ModeAgent))
			if err != nil {
				t.Fatal(err)
			}
			window := st.GetMessages()
			messages := append([]llm.Message{{Role: llm.RoleSystem, Content: "standing prompt"}}, window...)
			main, err := transport.provider.Complete(t.Context(), messages, nil)
			if err != nil || !main.ResponsesProjection.CanReuse() {
				t.Fatalf("no accepted main projection: %v", err)
			}
			a.noteTurnSend(transport, messages, nil, string(session.ModeAgent), a.captureAuxiliary(transport, true), false)
			a.noteAcceptedResponsesProjection(main.ResponsesProjection)

			switch change {
			case "permission":
				st.SetPermissionMode("bypass")
			case "grant":
				st.AddCommandGrantIfNew("go test")
			case "rules":
				st.ReplaceRulesCatalog(nil)
			case "reload", "reload with retired agent", "reload with detached agent":
				replacement := *cfg
				replacement.Providers = []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: next.URL + "/v1", APIKey: "new-key", Proxy: "none"}}
				mgr.ReplaceConfig(&replacement)
				switch change {
				case "reload":
					a = newAgent(mgr.Cfg())
				case "reload with detached agent":
					a = NewAgent(cfg, st, resumePermissionSender{}, nil)
				}
			}
			summary, _, ok := a.cachedFold(t.Context(), []compactionCandidate{{modelID: model}}, cachedFoldSpec{Window: window, Cut: 2})
			if change == "none" {
				if !ok || summary != "folded summary" || calls.Load() != 2 {
					t.Fatalf("compatible fold returned %q, ok=%v; old route requests=%d", summary, ok, calls.Load())
				}
			} else if ok || calls.Load() != 1 {
				t.Fatalf("stale cached fold returned %q, ok=%v; old route requests=%d", summary, ok, calls.Load())
			}
		})
	}
}
