package config

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestComputerUseWaylandSettingsFeature(t *testing.T) {
	suite := godog.TestSuite{
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			var cfg *Config
			ctx.Step(`^Wayland is configured with an idle timeout of (\d+) seconds$`, func(seconds int) error {
				body := fmt.Sprintf("computer_use:\n  backend: wayland\n  wayland:\n    idle_timeout_seconds: %d\n", seconds)
				var err error
				cfg, err = ParseConfigYAML([]byte(body), Paths{})
				return err
			})
			ctx.Step(`^Settings saves the configuration through the JSON editor$`, func() error {
				body, err := json.Marshal(ConfigToJSONDTO(cfg))
				if err != nil {
					return err
				}
				edited, err := ParseAndValidateConfigJSON(body, Paths{})
				if err != nil {
					return err
				}
				saved, err := MarshalConfigYAMLPreservingComments(edited, nil)
				if err != nil {
					return err
				}
				cfg, err = ParseConfigYAML(saved, Paths{})
				return err
			})
			ctx.Step(`^the reloaded Wayland idle timeout is (\d+) seconds$`, func(seconds int) error {
				if cfg.ComputerUse.Backend != "wayland" || cfg.ComputerUse.Wayland.IdleTimeoutSeconds != seconds {
					return fmt.Errorf("unexpected settings: %+v", cfg.ComputerUse)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/computer_use_wayland_settings.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("Wayland Settings feature failed")
	}
}
