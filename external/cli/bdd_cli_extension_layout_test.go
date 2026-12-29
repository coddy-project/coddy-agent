//go:build cli

package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
	"github.com/cucumber/godog"
)

func layoutTestApp(t *testing.T) *App {
	a := newTestApp(t)
	a.sessionID = "test"
	a.chat.AddChild(tui.NewText("original conversation", 0, 0, nil))
	a.editor.SetText("private draft")
	a.panels.jobs = make(chan panelJob, 4)
	a.panels.frames = []views.Frame{{Key: "desk/main", Title: "Desk", Command: "desk", Placement: "right", Revision: 42, View: &views.Node{Type: "column", Children: []views.Node{{Type: "input", Label: "Search", Action: "query"}, {Type: "button", Label: "Open", Action: "open"}}}}}
	return a
}

func layoutText(a *App) string {
	a.screen.RenderNow()
	return tui.StripTerminalSequences(strings.Join(a.screen.Snapshot(), "\n"))
}

func layoutKey(a *App, key string) {
	if !a.handleGlobalKey([]byte(key)) {
		a.dispatchInput([]byte(key))
	}
}

func TestConsoleLayoutFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "cli_extension_layout", Options: &godog.Options{Format: "progress", Paths: []string{"../../features/cli_extension_layout.feature"}, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		var a *App
		s.Step(`^a console with a portable form and an unsent prompt$`, func() { a = layoutTestApp(t) })
		s.Step(`^I switch to the full panel layout$`, func() { a.dispatchSlash("/extensions full desk/main") })
		s.Step(`^the panel replaces the transcript and prompt$`, func() error {
			frame := layoutText(a)
			if !strings.Contains(frame, "Search") || strings.Contains(frame, "private draft") || strings.Contains(frame, "original conversation") {
				return fmt.Errorf("not replaced: %s", frame)
			}
			return nil
		})
		s.Step(`^I submit a literal command to the extension editor$`, func() { layoutKey(a, "!"); a.handlePaste([]byte("!echo hello")); layoutKey(a, "\r") })
		s.Step(`^only the selected panel receives the text$`, func() error {
			select {
			case job := <-a.panels.jobs:
				if in := job.input; in != nil && in.Key == "desk/main" && in.ID == "query" && in.Value == "!!echo hello" && in.Revision == 42 && !a.shellActive {
					return nil
				}
			default:
			}
			return fmt.Errorf("panel did not receive the literal input")
		})
		s.Step(`^I return to the standard console$`, func() { layoutKey(a, "\x07") })
		s.Step(`^the transcript and unsent prompt are still present$`, func() error {
			frame := layoutText(a)
			if !strings.Contains(frame, "private draft") || !strings.Contains(frame, "original conversation") {
				return fmt.Errorf("not restored: %s", frame)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("console layout feature failed")
	}
}
