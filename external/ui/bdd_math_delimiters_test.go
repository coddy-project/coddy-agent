//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestMathDelimitersFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "web_ui_math_delimiters",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^the SVG picture, the following paragraph and the display formula render separately$`, func() error {
				return runVitestScenario("src/ui/markdown/svgFence.test.tsx", "renders the picture and the formula after a missing SVG fence closer")
			})
			sc.Step(`^a boxed equation with the equals sign on its own line stays one display formula followed by prose$`, func() error {
				return runVitestScenario("src/ui/markdown/mathDelimiters.test.ts", "normalizeMathDelimiters keeps a standalone equals sign inside a boxed display")
			})
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{"../../features/web_ui_math_delimiters.feature"},
			TestingT: t, Strict: true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("display formula scenario failed")
	}
}
