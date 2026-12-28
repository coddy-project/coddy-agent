package agent

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cucumber/godog"
	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/statistics"
)

func TestPromptCacheAnthropicWrites(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "anthropic_writes",
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/prompt_cache_anthropic_writes.feature"}, Strict: true, TestingT: t},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var body []byte
			var store *statistics.Store
			sc.Step(`^Anthropic reports (\d+) cache writes for a (default completion|one-hour stream)$`, func(tokens int, mode string) error {
				stream := mode == "one-hour stream"
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						return
					}
					body = raw
					usage := fmt.Sprintf(`{"input_tokens":0,"output_tokens":0,"cache_creation_input_tokens":%d}`, tokens)
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						_, err = fmt.Fprintf(w, `event: message_start
data: {"type":"message_start","message":{"type":"message","role":"assistant","content":[],"usage":%s}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}

event: message_stop
data: {"type":"message_stop"}

`, usage)
					} else {
						w.Header().Set("Content-Type", "application/json")
						_, err = fmt.Fprintf(w, `{"type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":%s}`, usage)
					}
					if err != nil {
						t.Error(err)
					}
				}))
				defer srv.Close()
				provider := config.ProviderConfig{Name: "test", Type: "anthropic", APIKey: "test", Proxy: "none", APIBase: srv.URL}
				if stream {
					provider.CacheTTL = "1h"
				}
				const model = "test/claude-sonnet-5-5"
				cfg := &config.Config{Providers: []config.ProviderConfig{provider}, Models: []config.ModelEntry{{Model: model}}}
				rm, err := cfg.ResolveLLM(model)
				if err != nil {
					return err
				}
				rm.Stream = stream
				a := &Agent{cfg: cfg, state: &session.State{}}
				p, err := llm.NewProvider(a.turnProviderInput(rm))
				if err != nil {
					return err
				}
				store = statistics.New(t.TempDir())
				if err := store.UpdateSettings(func(st *statistics.Settings) error {
					st.Prices = map[string]statistics.Price{model: {Input: 2}}
					return nil
				}); err != nil {
					return err
				}
				ctx, rec := statistics.Begin(t.Context(), store, statistics.Event{}, func(err error) { t.Error(err) })
				defer rec.Finish()
				messages := []llm.Message{{Role: llm.RoleSystem, Content: "system"}, {Role: llm.RoleUser, Content: "hello"}}
				if stream {
					_, err = p.Stream(ctx, messages, nil, func(llm.StreamChunk) {})
				} else {
					_, err = p.Complete(ctx, messages, nil)
				}
				return err
			})
			sc.Step(`^the cache markers (omit the TTL|request one hour)$`, func(mode string) error {
				for _, path := range []string{"system.0.cache_control", "messages.0.content.0.cache_control"} {
					cc := gjson.GetBytes(body, path)
					ttl := cc.Get("ttl")
					if cc.Get("type").String() != "ephemeral" || (mode == "omit the TTL" && ttl.Exists()) || (mode == "request one hour" && ttl.String() != "1h") {
						return fmt.Errorf("%s = %s, expected markers to %s", path, cc.Raw, mode)
					}
				}
				return nil
			})
			sc.Step(`^statistics estimate (\d+) cents for the call$`, func(cents int) error {
				report, err := store.Query(statistics.Filter{})
				if err != nil {
					return err
				}
				cost := report.Totals.CostUSD
				if cost == nil {
					return fmt.Errorf("missing estimate: %+v", report.Totals)
				}
				if math.Abs(*cost*100-float64(cents)) > 1e-8 {
					return fmt.Errorf("got $%.2f, want %d cents", *cost, cents)
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("Anthropic cache write scenarios failed")
	}
}
