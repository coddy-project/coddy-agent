//go:build http && ui

package ui

import (
	"regexp"
	"testing"

	"github.com/cucumber/godog"
)

func TestWebUIChatDraftsFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "web_ui_chat_drafts",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			for _, name := range []string{
				"the folder plus restores its draft and files after visiting another chat",
				"a first chat starts in the home directory and its plus restores files",
				"the first send uses the home directory and consumes its draft",
				"each chat keeps its own unsent text and files",
			} {
				sc.Step("^"+regexp.QuoteMeta(name)+"$", func() error {
					return runVitestScenario("src/ui/App.chatDrafts.test.tsx", name)
				})
			}
			const recallStep = "arrows recall sent messages in order without sending"
			sc.Step("^"+regexp.QuoteMeta(recallStep)+"$", func() error {
				return runVitestScenario("src/ui/chat/ChatScreen.recall.test.tsx", recallStep)
			})
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/web_ui_chat_drafts.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("web UI chat drafts feature failed")
	}
}
