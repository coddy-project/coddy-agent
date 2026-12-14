package llm

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

func oversizedReplayReasoning() string {
	return strings.Replace(replayThinkItem, "fixture-opaque", strings.Repeat("a", maxResponsesReplayBytes), 1)
}

func replaySummaryPart(index int) string {
	return fmt.Sprintf(`{"type":"response.reasoning_summary_part.added","item_id":"rs_1","output_index":0,"summary_index":%d}`, index)
}

func replaySummaryDelta(index int, text string) string {
	return fmt.Sprintf(`{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":%d,"delta":%q}`, index, text)
}

func TestPromptCacheResponsesTerminalRecoveryFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "prompt-cache-responses-terminal-recovery",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var resp *Response
			var calls []ToolCall
			var summary strings.Builder
			run := func(events ...string) error {
				_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
				var err error
				resp, err = replayFixtureChunks(t, request, func(c StreamChunk) {
					summary.WriteString(c.ReasoningDelta)
					if c.ToolCall != nil {
						calls = append(calls, *c.ToolCall)
					}
				}, events...)
				return err
			}
			checkCall := func() error {
				if resp == nil || len(resp.ToolCalls) != 1 || len(calls) != 1 || calls[0] != resp.ToolCalls[0] || calls[0] != (ToolCall{ID: "call_1", Name: "look", InputJSON: "{}"}) {
					return fmt.Errorf("did not deliver exactly one validated call: response=%+v, emitted=%+v", resp, calls)
				}
				return nil
			}
			sc.When(`^a completed Responses stream reports oversized reasoning and a tool call through indexed done items$`, func() error {
				return run(replayDone(0, oversizedReplayReasoning()), replayDone(1, replayCallItem), replayCompleted(""))
			})
			sc.Then(`^the validated tool call is delivered once without replaying the oversized output$`, func() error {
				if err := checkCall(); err != nil {
					return err
				}
				if resp.ResponsesReplay != nil {
					return fmt.Errorf("captured replay over budget")
				}
				return nil
			})
			sc.When(`^a completed Responses stream ends its reasoning with an empty summary part$`, func() error {
				think := strings.Replace(replayThinkItem, `"summary":[]`, `"summary":[{"type":"summary_text","text":"A"},{"type":"summary_text","text":""}]`, 1)
				return run(replaySummaryPart(0), replaySummaryDelta(0, "A"), replaySummaryPart(1), replaySummaryDelta(1, ""), replayCompleted(`,"output":[`+think+`,`+replayCallItem+`]`))
			})
			sc.Then(`^the visible reasoning has no trailing separator and the validated tool call is delivered once$`, func() error {
				if err := checkCall(); err != nil {
					return err
				}
				if resp.Reasoning != "A" || summary.String() != "A" || resp.ResponsesReplay == nil {
					return fmt.Errorf("did not preserve the nonempty summary and replay: final=%q, streamed=%q, replay=%t", resp.Reasoning, summary.String(), resp.ResponsesReplay != nil)
				}
				return nil
			})
			sc.When(`^the Responses stream sends argument fragments with the same output index and only one item ID$`, func() error {
				return run(
					`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{"}`,
					`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"}"}`,
					replayDone(0, replayCallItem), replayCompleted(`,"output":[`+replayCallItem+`]`),
				)
			})
			sc.Then(`^the validated tool call is delivered once and the completed output is retained for replay$`, func() error {
				if err := checkCall(); err != nil {
					return err
				}
				if resp.ResponsesReplay == nil {
					return fmt.Errorf("did not capture the completed output for replay")
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/prompt_cache_responses_terminal_recovery.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("Responses terminal recovery suite failed")
	}
}
