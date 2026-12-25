//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestWebUIResponseReportsFeature(t *testing.T) {
	steps := map[string]string{
		`^the bug button sits immediately before the privacy policy$`:   "places the bug button before the privacy policy in Settings",
		`^assistant messages reserve no space for a report button$`:     "ends every assistant row at the message body",
		`^the policy opens safely in the browser or in the mobile app$`: "shows a safe policy link or dispatches the native mobile privacy event",
		`^the confirmation opens a blank public GitHub issue$`:          "opens a blank public GitHub issue from Settings",
		`^the confirmation uses the native mobile destination$`:         "opens the native mobile report destination with an ordinary link",
	}
	suite := godog.TestSuite{
		Name: "web_ui_response_reports",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			for step, testName := range steps {
				sc.Step(step, func() error {
					return runVitestScenario("src/ui/settings/BugReport.test.tsx", testName)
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
