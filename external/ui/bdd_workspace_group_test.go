//go:build http && ui

package ui

import (
	"regexp"
	"testing"

	"github.com/cucumber/godog"
)

func TestWorkspaceGroupFeature(t *testing.T) {
	const file = "src/ui/App.sessionStart.test.tsx"
	steps := []string{
		"the first message saves and binds a project with only the primary folder",
		"the first chat saves a new project and appears under its ID in History",
		"an explicitly loaded group is applied after the folder and branch and before the first prompt",
	}
	suite := godog.TestSuite{
		Name: "web_ui_workspace_group",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			for _, name := range []string{
				"a named project can be applied with just the primary folder",
				"the project button edits saved folder permissions from an existing chat",
				"the editor offers three storage icons and Apply for the current chat",
				"the project title links to the project guide without leaving the editor",
			} {
				sc.Step("^"+regexp.QuoteMeta(name)+"$", func() error {
					return runVitestScenario("src/ui/chat/WorkspaceGroupControl.test.tsx", name)
				})
			}
			for _, name := range []string{
				"History filters and groups chats by the project selected at creation",
				"History shows the new chat button before the saved projects arrive",
				"History starts a new chat only from a saved project heading",
				"History reveals ten more chats in just the chosen group",
				"Folder shows off-page paths before scrolling and opens them on demand",
			} {
				sc.Step("^"+regexp.QuoteMeta(name)+"$", func() error {
					return runVitestScenario("src/ui/sessions/projectHistory.test.tsx", name)
				})
			}
			for _, name := range steps {
				sc.Step("^"+regexp.QuoteMeta(name)+"$", func() error {
					return runVitestScenario(file, name)
				})
			}
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/web_ui_workspace_group.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("project group feature failed")
	}
}
