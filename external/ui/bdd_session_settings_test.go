//go:build http && ui

package ui

import (
	"regexp"
	"testing"

	"github.com/cucumber/godog"
)

// Vitest checks the composer's new-chat preferences and stored session
// settings against a stub that applies the prompt settings. Each step names
// its test.
func TestWebUISessionSettingsFeature(t *testing.T) {
	const file = "src/ui/App.settingsPerSession.test.tsx"
	steps := []string{
		"a new chat keeps Plan and the reasoning level picked in an existing session",
		"a new chat keeps Ask and the reasoning level picked in an existing session",
		"a new chat keeps Agent and the reasoning level picked in an existing session",
		"the picked mode survives reopening the app and viewing another session",
		"a mode picked on the start page creates the chat in that mode",
		"a prompt sent while the opened session's settings are read carries nothing of the previous session",
		"a mode picked in a session is sent with its next prompt, and stays in that session",
		"picking a running chat in History keeps its messages and restores its settings",
	}
	suite := godog.TestSuite{
		Name: "web_ui_session_settings",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			for _, name := range steps {
				sc.Step("^"+regexp.QuoteMeta(name)+"$", func() error {
					return runVitestScenario(file, name)
				})
			}
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/web_ui_session_settings.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("web UI session settings feature failed")
	}
}
