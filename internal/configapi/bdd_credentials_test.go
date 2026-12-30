package configapi

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/cucumber/godog"
)

func TestHostCredentialsFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "host_credentials",
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/host_credentials.feature"}, TestingT: t},
		ScenarioInitializer: func(s *godog.ScenarioContext) {
			var b *Backend
			var h *http.ServeMux
			s.Step(`^an embedded editor with a private credential store$`, func() { b, h = credentialEditor(t, config.Paths{Credentials: credentials.NewSession("test")}) })
			s.Step(`^Settings saves a provider key and a remote token$`, func() { credentialRequest(t, h, "PUT", credentialsBody, 200) })
			s.Step(`^the configuration, recovery files and settings response contain no credential values$`, func() error {
				paths := b.Live().Paths
				if _, err := config.CommitUCICommands(paths, []config.UCICommand{{Op: config.UCIOpSet, Path: "agent.max_turns", Value: "42"}}); err != nil {
					return err
				}
				path := paths.ConfigPath
				for _, p := range []string{path, config.BackupPath(path), config.PrevConfigPath(path)} {
					data, err := os.ReadFile(p)
					if err != nil {
						return err
					}
					if bytes.Contains(data, []byte("synthetic-")) {
						return fmt.Errorf("credential saved in %s", p)
					}
				}
				if bytes.Contains(credentialRequest(t, h, "GET", "", 200), []byte("synthetic-")) {
					return fmt.Errorf("settings exposed a credential")
				}
				return nil
			})
			s.Step(`^the reopened provider and remote can authenticate$`, func() error {
				c, err := config.LoadWithPaths(b.Live().Paths)
				if err != nil {
					return err
				}
				token, err := c.HTTPServer.Remotes[0].EffectiveToken()
				if err != nil || c.Providers[0].EffectiveAPIKey() != "synthetic-key-one" || token != "synthetic-token-one" {
					return fmt.Errorf("credentials not available at use time")
				}
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCredentialChildEnvironment$")
				platform.AdaptCommand(cmd)
				return cmd.Run()
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("embedded credential scenario failed")
	}
}

func TestCredentialChildEnvironment(t *testing.T) {
	for _, v := range os.Environ() {
		if strings.Contains(v, "synthetic-key-one") || strings.Contains(v, "synthetic-token-one") {
			t.Fatal("credential in child environment")
		}
	}
}
