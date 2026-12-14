package agent

import (
	"errors"
	"testing"

	"github.com/cucumber/godog"
)

func TestPromptCacheResponsesRoutesFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "responses-routes",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var route string
			sc.Step(`^the Chat Completions (primary|fallback) reports fewer input tokens than estimated$`, func(r string) { route = r })
			sc.Step(`^the next request keeps the original prefix despite crossing the local estimate threshold$`, func() error {
				if !t.Run(route, func(t *testing.T) { checkMeasuredPrefix(t, route == "fallback") }) {
					return errors.New("premature compaction changed the request")
				}
				return nil
			})
			var mixed bool
			var readers runtimeReaderCase
			sc.Step(`^a Chat Completions primary with a static Responses fallback$`, func() { mixed = true })
			sc.Step(`^the primary receives compacted history after crossing the threshold without switching routes$`, func() error {
				if !t.Run("primary compaction", func(t *testing.T) { checkChatFallbackCompaction(t, chatCompactionCase{mixed: mixed}) }) {
					return errors.New("the primary did not compact its history before sending")
				}
				return nil
			})
			sc.Step(`^an unavailable static Responses primary with a Chat Completions fallback$`, func() {})
			sc.Step(`^the fallback receives compacted history on its next step after crossing its threshold$`, func() error {
				if !t.Run("fallback compaction", func(t *testing.T) {
					checkChatFallbackCompaction(t, chatCompactionCase{mixed: true, betweenSteps: true, responsesPrimary: true})
				}) {
					return errors.New("the fallback did not compact its history before sending")
				}
				return nil
			})
			sc.Step(`^a dynamic Responses request with no checklist or background readers$`, func() {
				readers = runtimeReaderCase{wantTodo: true, wantBG: true}
			})
			sc.Step(`^the request carries the checklist and task details only as user data$`, func() error {
				if !t.Run("user data", func(t *testing.T) { checkRuntimeReaderAvailability(t, readers) }) {
					return errors.New("unreadable runtime details did not stay in user data")
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/prompt_cache_responses_routes.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("Responses routes feature suite failed")
	}
}
