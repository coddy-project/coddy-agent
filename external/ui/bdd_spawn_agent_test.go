//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

// Run the DOM assertion in Vitest, where the actual React component is rendered.
// The http,ui test matrix installs these dependencies through make ui-build.
func TestSpawnAgentCardFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "spawn_agent_card",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^the spawn agent card shows its identity, description, multiline prompt, timeout and result$`, func() error {
				return runVitestScenario("src/ui/messages/SpawnAgentCard.test.tsx",
					"spawn_agent displays identity and bottom model/reasoning/timeout metadata")
			})
			sc.Step(`^the tool header identifies a resume in English and Russian$`, func() error {
				for _, locale := range []string{"en", "ru"} {
					if err := runVitestScenario("src/ui/messages/SpawnAgentCard.test.tsx", locale+" names a resume in the tool header"); err != nil {
						return err
					}
				}
				return nil
			})
			sc.Step(`^a prompt that fits has no More control$`, func() error {
				return runVitestScenario("src/ui/messages/SpawnAgentCard.test.tsx",
					"a prompt that fits has no More control")
			})
			sc.Step(`^the More control follows the prompt's overflow as the card resizes$`, func() error {
				return runVitestScenario("src/ui/messages/SpawnAgentCard.test.tsx",
					"the More control follows the prompt's overflow as the card resizes")
			})
			sc.Step(`^the task card alone links to the child transcript$`, func() error {
				return runVitestScenario("src/ui/messages/SpawnAgentCard.test.tsx",
					"the task card alone links to the child transcript")
			})
			sc.Step(`^the inbox shows peers and messages as separate rows$`, func() error {
				return runVitestScenario("src/ui/messages/SteerCard.test.tsx", "the inbox shows peers and messages as separate rows")
			})
			sc.Step(`^a message to a peer uses the same receipt as steering$`, func() error {
				return runVitestScenario("src/ui/messages/SteerCard.test.tsx", "a message to a peer uses the same receipt as steering")
			})
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/spawn_agent_card.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("spawn agent card feature failed")
	}
}
