//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestWebUITableExpandFeature(t *testing.T) {
	steps := []struct{ step, file, test string }{
		{`^a table wider than the transcript column and free room beside the column$`,
			"src/ui/markdown/MarkdownTable.test.tsx",
			"a wide Markdown table a table wider than the column with free room beside it offers the expand control"},
		{`^the table offers an expand control that widens the frame symmetrically into the room$`,
			"src/ui/markdown/MarkdownTable.test.tsx",
			"a wide Markdown table pressing the expand control widens the table frame symmetrically into the room"},
		{`^long cell text wraps to fit the expanded frame$`,
			"src/ui/markdown/markdownTableCss.test.ts",
			"a Markdown table keeps its frame and scrolls inside it long cell text wraps to fit the expanded frame"},
		{`^the expanded control offers to collapse the table back into the column$`,
			"src/ui/markdown/MarkdownTable.test.tsx",
			"a wide Markdown table the expanded control names the collapse action and stays pressed"},
		{`^pressing the control again returns the table to the column$`,
			"src/ui/markdown/MarkdownTable.test.tsx",
			"a wide Markdown table pressing the collapse control returns the table to the column"},
	}
	suite := godog.TestSuite{
		Name: "web_ui_table_expand",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			for _, s := range steps {
				sc.Step(s.step, func() error { return runVitestScenario(s.file, s.test) })
			}
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{"../../features/web_ui_table_expand.feature"},
			TestingT: t, Strict: true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("web UI table expand feature failed")
	}
}
