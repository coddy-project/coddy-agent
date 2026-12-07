package llm

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/cucumber/godog"
	"github.com/tidwall/gjson"
)

func TestPromptCacheCodexDiagnosticTurnsFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "prompt-cache-turn-diagnostics",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var logs bytes.Buffer
			var p *codexProvider
			const sessionID = 1 // Only this test package's feature uses this lease.
			var prior, current gjson.Result
			msgs := []Message{{Role: RoleSystem, Content: "fixture instructions"}, {Role: RoleUser, Content: "first prompt"}}
			tools := []ToolDefinition{{Name: "fixture_tool", InputSchema: map[string]any{"type": "object"}}}
			var sends uint64
			turn := func(steps int, kind RequestTurnKind) error {
				d := BeginCodexCacheTurn(t.Context(), slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), sessionID, kind)
				defer d.EndTurn(false, false)
				for step := range steps {
					sends++
					logs.Reset()
					ctx, call := d.Begin(t.Context(), sends, step, 0, true)
					_, err := p.Complete(ctx, msgs, tools)
					call.Finish(err == nil)
					if err != nil {
						return err
					}
					prior, current = current, gjson.Parse(logs.String())
					msgs = append(msgs, Message{Role: RoleAssistant, Content: "fixture answer"})
				}
				return nil
			}
			sc.Given(`^an offline Codex backend and debug cache diagnostics$`, func() {
				t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
				t.Cleanup(func() { codexBaselines.discard(sessionID) })
				p = newCodexTestProvider(t, codexDefaultBaseURL)
				p.httpClient = &http.Client{Transport: diagnosticRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					if err := r.Body.Close(); err != nil {
						return nil, err
					}
					var body bytes.Buffer
					sseCompleted(&body)
					return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(&body)}, nil
				})}
			})
			sc.When(`^the first user turn sends two requests$`, func() error { return turn(2, RequestTurnUser) })
			sc.When(`^a background wake extends the conversation with the same instructions and tools$`, func() error {
				msgs = append(msgs, Message{Role: RoleUser, Content: "background task finished"})
				return turn(1, RequestTurnBackgroundWake)
			})
			sc.Then(`^its first request reports a user-to-wake comparison against the last request of the first turn$`, func() error {
				if current.Get("comparison_scope").Str != "turn" || current.Get("previous_call_id").Uint() != 2 ||
					current.Get("comparison_scope").Str == prior.Get("comparison_scope").Str ||
					current.Get("turn_kind").Str != "background_wake" || current.Get("previous_turn_kind").Str != "user" ||
					current.Get("common_items").Int() != 3 || current.Get("first_diff").Int() != 3 ||
					!current.Get("elapsed_ms").Exists() || current.Get("elapsed_ms").Int() < 0 ||
					current.Get("leading_instructions_changed").Type != gjson.False || current.Get("tools_changed").Type != gjson.False {
					return fmt.Errorf("unexpected cross-turn record: %s", current.Raw)
				}
				return nil
			})
			sc.When(`^the next user turn changes the leading developer message$`, func() error {
				msgs[0].Content = "different instructions"
				msgs = append(msgs, Message{Role: RoleUser, Content: "third prompt"})
				return turn(1, RequestTurnUser)
			})
			sc.Then(`^the wake-to-user comparison reports a change at the first input item, not in top-level instructions$`, func() error {
				if current.Get("turn_kind").Str != "user" || current.Get("previous_turn_kind").Str != "background_wake" ||
					current.Get("first_diff").Raw != "0" || current.Get("common_items").Raw != "0" ||
					current.Get("leading_instructions_changed").Type != gjson.True || current.Get("instructions_changed").Type != gjson.False {
					return fmt.Errorf("unexpected instruction change record: %s", current.Raw)
				}
				return nil
			})
			sc.When(`^another user turn changes the tools and request options$`, func() error {
				tools[0].Description = "updated definition"
				p.reasoningEffort = "high"
				msgs = append(msgs, Message{Role: RoleUser, Content: "fourth prompt"})
				return turn(1, RequestTurnUser)
			})
			sc.Then(`^the diagnostic reports both changes separately from the input prefix$`, func() error {
				if current.Get("tools_changed").Type != gjson.True || current.Get("options_changed").Type != gjson.True ||
					current.Get("common_items").Int() != 7 || current.Get("leading_instructions_changed").Type != gjson.False {
					return fmt.Errorf("unexpected tool and option change record: %s", current.Raw)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/prompt_cache_turn_diagnostics.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("prompt cache diagnostics turn suite failed")
	}
}
