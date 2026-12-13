package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const inheritedConfigSentinel = "# parent config sentinel\nagent:\n  max_turns: 17\nmcp_servers: []\n"
const isolationProbeMarker = "isolated config probe passed"

// TestInheritedConfigProbe is run in a separate process by the feature suite.
func TestInheritedConfigProbe(t *testing.T) {
	if os.Getenv("CODDY_ISOLATION_PROBE") != "1" {
		return
	}
	cfg, err := LoadFromCLI(CLIPaths{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Paths.ConfigPath == os.Getenv("CODDY_SENTINEL_PATH") || cfg.Agent.MaxTurns == 17 {
		t.Fatalf("loaded inherited sentinel configuration: %+v", cfg.Paths)
	}
	fmt.Println(isolationProbeMarker)
}

func TestInheritedConfigIsolationFeature(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	var output []byte
	var runErr error
	suite := godog.TestSuite{
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			ctx.Step(`^a parent configuration with a migration sentinel$`, func() error {
				return os.WriteFile(path, []byte(inheritedConfigSentinel), 0o600)
			})
			ctx.Step(`^a test process loads its configuration with the parent path inherited$`, func() error {
				bin, err := platform.Executable()
				if err != nil {
					return err
				}
				cmd := exec.CommandContext(t.Context(), bin, "-test.run=^TestInheritedConfigProbe$", "-test.v")
				cmd.Env = append(cmd.Environ(), EnvCODDYConfig+"="+path, EnvCODDYHome+"="+t.TempDir(),
					"CODDY_SENTINEL_PATH="+path, "CODDY_ISOLATION_PROBE=1", "OPENAI_API_KEY=", "ANTHROPIC_API_KEY=")
				platform.AdaptCommand(cmd)
				output, runErr = cmd.CombinedOutput()
				return nil
			})
			ctx.Step(`^the test process uses its isolated configuration$`, func() error {
				if runErr != nil || !strings.Contains(string(output), isolationProbeMarker) {
					return fmt.Errorf("child probe: %v\n%s", runErr, output)
				}
				return nil
			})
			ctx.Step(`^the parent configuration remains unchanged without backup files$`, func() error {
				body, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if string(body) != inheritedConfigSentinel {
					return fmt.Errorf("sentinel configuration changed: %s", body)
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					return err
				}
				if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
					return fmt.Errorf("unexpected files beside sentinel: %v", entries)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/inherited_config_isolation.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("inherited config isolation feature failed")
	}
}
