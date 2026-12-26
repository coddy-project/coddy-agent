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
			sc.Step(`^the undo arrow removes only the last mark and Exit asks before discarding the rest$`, func() error {
				return runVitestScenario("src/ui/canvas/CanvasDraw.test.tsx", "CanvasDraw distinguishes undoing a step from exiting Draw")
			})
			sc.Step(`^the chat composer opens over the board with removable inline picks$`, func() error {
				return runVitestScenario("src/ui/canvas/CanvasPromptBar.test.tsx", "one composer opens with inline picks and sends only the remaining element")
			})
			sc.Step(`^a mouse pan keeps the browser from dragging selected text$`, func() error {
				return runVitestScenario(file, "primary mouse down on the empty board prevents native dragging")
			})
			sc.Step(`^the arrow keys pan without writing to the board$`, func() error {
				return runVitestScenario(file, "plain arrows pan an unselected board in screen pixels (Comment: false)")
			})
			sc.Step(`^holding an arrow moves the selected card one pixel at a time in one edit$`, func() error {
				return runVitestScenario(file, "a held arrow moves a selected card one board pixel per event with one undo")
			})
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
