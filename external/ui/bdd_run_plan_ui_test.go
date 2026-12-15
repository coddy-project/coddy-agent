//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestRunPlanUIFeature(t *testing.T) {
	const step = "Run plan stays disabled until the turn ends"
	suite := godog.TestSuite{
		Name: "run_plan_ui",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step("^"+step+"$", func() error {
				return runVitestScenario("src/ui/messages/MessageList.test.tsx", step)
			})
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/run_plan_ui.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("run plan UI feature failed")
	}
}
