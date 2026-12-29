//go:build desktop

package shell

import (
	"fmt"
	"os/exec"
	"regexp"
	"testing"

	"github.com/cucumber/godog"
)

func TestSessionWorkspaceFeature(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required to execute the desktop shell")
	}
	suite := godog.TestSuite{
		Name: "desktop_session_workspace",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var cmd *exec.Cmd
			var output []byte
			var runErr error
			sc.Step(`^a restored tab for session "old" with workspace "/stale" and workspace resolution pending$`, func() {
				cmd = exec.Command(node, "--test", "--test-reporter=tap", "--test-name-pattern=^session tabs discard draft workspace state$", "testdata/shell_behavior.test.mjs")
			})
			sc.Step(`^a draft tab navigates to session "new"$`, func() {
				output, runErr = cmd.CombinedOutput()
			})
			sc.Step(`^session frame URLs omit workspace parameters and saved session tabs have no draft workspace state$`, func() error {
				if runErr != nil {
					return fmt.Errorf("shell: %w\n%s", runErr, output)
				}
				if !regexp.MustCompile(`(?m)^ok [0-9]+ - session tabs discard draft workspace state$`).Match(output) {
					return fmt.Errorf("scenario did not run:\n%s", output)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../../features/desktop_session_workspace.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("desktop session workspace feature failed")
	}
}
