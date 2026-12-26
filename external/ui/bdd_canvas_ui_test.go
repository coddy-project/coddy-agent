//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestCanvasWebUIFeature(t *testing.T) {
	const file = "src/ui/canvas/CanvasNavigation.test.tsx"
	suite := godog.TestSuite{
		Name: "canvas-web-ui",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^choosing a search result reveals its folded group without a write$`, func() error {
				return runVitestScenario(file, "search reveals a hidden member in a locked view, without saving it")
			})
			sc.Step(`^the reader can follow the edges to the last slide and go back without a write$`, func() error {
				return runVitestScenario(file, "presentation uses the start slide, follows edges, reveals a folded member and walks back without writes")
			})
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{"../../features/canvas_web_ui.feature"}, TestingT: t, Strict: true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("canvas navigation scenarios failed")
	}
}
