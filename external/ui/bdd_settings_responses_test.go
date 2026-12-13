//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestWebUISettingsResponsesFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "web_ui_settings_responses",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^the Settings drawer saves explicit capability overrides and can restore inheritance independently$`, func() error {
				return runVitestScenario("src/ui/settings/Settings.responses.test.tsx",
					"Responses settings capability overrides save as booleans and return to missing keys independently")
			})
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/web_ui_settings_responses.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("web UI settings Responses feature failed")
	}
}
