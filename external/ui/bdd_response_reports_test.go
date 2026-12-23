//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestWebUIResponseReportsFeature(t *testing.T) {
	steps := map[string]string{
		`^the policy opens safely in the browser or in the mobile app$`:             "shows a safe policy link or dispatches the native mobile privacy event",
		`^an explicit report sends only a category by default and shows a receipt$`: "reports a finished response without including its text by default",
		`^a mobile report can include a manually edited excerpt$`:                   "lets the user insert and edit an excerpt before sending through the mobile relay",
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
