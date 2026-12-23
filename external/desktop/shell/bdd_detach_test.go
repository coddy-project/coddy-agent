//go:build desktop

package shell

import (
	"bytes"
	"fmt"
	"os/exec"
	"regexp"
	"testing"

	"github.com/cucumber/godog"
)

func TestDetachFeature(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required to execute the desktop shell")
	}
	suite := godog.TestSuite{
		Name: "desktop_detach",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			run := func(name string) error {
				cmd := exec.Command(node, "--test", "--test-reporter=tap", "--test-name-pattern=^"+regexp.QuoteMeta(name), "testdata/shell_behavior.test.mjs")
				output, err := cmd.CombinedOutput()
				if err != nil {
					return fmt.Errorf("shell: %w\n%s", err, output)
				}
				if !bytes.Contains(output, []byte("# pass 1")) {
					return fmt.Errorf("detach scenario did not run:\n%s", output)
				}
				return nil
			}
			sc.Step(`^a tab with a chosen workspace$`, func() error { return run("dragging a tab keeps its chosen workspace") })
			var result error
			sc.Step(`^I drag a tab onto another window's strip$`, func() {
				result = run("move between open strips")
			})
			sc.Step(`^the tab takes the chosen position without opening another window$`, func() error {
				return result
			})
			sc.Step(`^I drag the last main tab to another open strip$`, func() {
				result = run("moving the last main tab")
			})
			sc.Step(`^the source closes without a blank chat and the destination keeps the full row on restart$`, func() error {
				return result
			})
			sc.Step(`^I resize a detached window and switch back to its first chat$`, func() {
				result = run("resizing a detached window")
			})
			sc.Step(`^only the visible chat follows the window and neither chat reloads$`, func() error {
				return result
			})
			sc.Step(`^I middle-click the only tab of a secondary window$`, func() {
				result = run("middle-clicking the only secondary tab")
			})
			sc.Step(`^the window closes without creating a replacement chat$`, func() error {
				return result
			})
			sc.Step(`^I drag a chat away from the strip$`, func() {
				result = run("drag a chat away")
			})
			sc.Step(`^the chat opens in its own window and each window keeps its own tabs$`, func() error {
				return result
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../../features/desktop_detach.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("desktop detach feature failed")
	}
}
