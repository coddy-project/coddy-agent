//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestWebUIResponseReportsFeature(t *testing.T) {
	steps := map[string]string{
		`^the report slot sits beside the update instead of adding a blank line$`: "keeps the report slot beside prose before tool and thinking rows",
		`^the policy opens safely in the browser or in the mobile app$`:           "shows a safe policy link or dispatches the native mobile privacy event",
		`^the confirmation opens a blank public GitHub issue$`:                    "opens a blank public GitHub issue from a finished response",
		`^the confirmation uses the native mobile destination$`:                   "opens the native mobile report destination with an ordinary link",
	}
	suite := godog.TestSuite{
		Name: "web_ui_response_reports",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			for step, testName := range steps {
				sc.Step(step, func() error {
					return runVitestScenario("src/ui/messages/ResponseReport.test.tsx", testName)
				})
			}
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/web_ui_response_reports.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("web UI response reports feature failed")
	}
}
