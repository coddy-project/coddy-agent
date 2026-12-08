//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestRemoteOfflineRecoveryFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "ui_remote_offline_recovery",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^the web UI reloads on a remote that does not answer$`, func() error {
				return nil
			})
			sc.Step(`^the remote extension catalog never responds$`, func() error {
				return nil
			})
			sc.Step(`^the environment selector and Switch to Local action become available$`, func() error {
				return runVitestScenario("src/ui/extensions/ExtensionsProvider.test.tsx", "mounts the remote shell and Local recovery action when extension discovery hangs")
			})
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/ui_remote_offline_recovery.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("remote offline recovery feature failed")
	}
}
