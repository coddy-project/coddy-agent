package config_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"gopkg.in/yaml.v3"
)

func TestComputerUseDefaults(t *testing.T) {
	want := config.DefaultComputerUseConfig()
	if want.Enable || want.Backend != "auto" || want.Wayland.IdleTimeoutSeconds != 300 ||
		want.Screenshot.Resolution != "source" || want.Screenshot.JPEGQuality != 88 || want.Screenshot.SettleTimeoutMS != 450 ||
		!want.Input.AllowMouse || !want.Input.AllowKeyboard || want.Safety.ActionTimeoutSeconds != 60 ||
		!want.Scripts.AllowScripts || want.Scripts.MaxActions != 10 || want.Scripts.DefaultActions != 1 {
		t.Fatalf("unexpected defaults: %+v", want)
	}
	for _, tc := range []struct {
		name  string
		parse func([]byte, config.Paths) (*config.Config, error)
		empty string
		block string
	}{
		{"YAML", config.ParseConfigYAML, "", "computer_use: {enable: true, screenshot: {jpeg_quality: 70}}"},
		{"JSON", config.ParseAndValidateConfigJSON, "{}", `{"computer_use":{"enable":true,"screenshot":{"jpeg_quality":70}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := tc.parse([]byte(tc.empty), config.Paths{})
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.ComputerUse; got != want {
				t.Fatalf("omitted config = %+v, want %+v", got, want)
			}
			cfg, err = tc.parse([]byte(tc.block), config.Paths{})
			if err != nil {
				t.Fatal(err)
			}
			partial := want
			partial.Enable = true
			partial.Screenshot.JPEGQuality = 70
			if got := cfg.ComputerUse; got != partial {
				t.Fatalf("partial config = %+v, want %+v", got, partial)
			}
		})
	}
}

func TestComputerUsePreservesFalseAndZero(t *testing.T) {
	const input = `computer_use:
  backend: wayland
  screenshot: {resolution: 1024x768, jpeg_quality: 100, settle_timeout_ms: 0}
  input: {allow_mouse: false, allow_keyboard: false}
  safety: {action_timeout_seconds: 300}
  scripts: {allow_scripts: false, max_actions: 3, default_actions: 3}
`
	want := config.DefaultComputerUseConfig()
	want.Backend = "wayland"
	want.Screenshot.Resolution = "1024x768"
	want.Screenshot.JPEGQuality = 100
	want.Screenshot.SettleTimeoutMS = 0
	want.Input.AllowMouse = false
	want.Input.AllowKeyboard = false
	want.Safety.ActionTimeoutSeconds = 300
	want.Scripts.AllowScripts = false
	want.Scripts.MaxActions = 3
	want.Scripts.DefaultActions = 3
	cfg, err := config.ParseConfigYAML([]byte(input), config.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ComputerUse; got != want {
		t.Fatalf("initial YAML config = %+v, want %+v", got, want)
	}
	body, err := json.Marshal(config.ConfigToJSONDTO(cfg))
	if err != nil {
		t.Fatal(err)
	}
	fromJSON, err := config.ParseAndValidateConfigJSON(body, config.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	if got := fromJSON.ComputerUse; got != want {
		t.Fatalf("round-tripped JSON config = %+v, want %+v", got, want)
	}
	saved, err := config.MarshalConfigYAMLPreservingComments(fromJSON, []byte("# Existing configuration\n"))
	if err != nil {
		t.Fatal(err)
	}
	fromSaved, err := config.ParseConfigYAML(saved, config.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	if got := fromSaved.ComputerUse; got != want {
		t.Fatalf("round-tripped YAML config = %+v, want %+v\n%s", got, want, saved)
	}
}

func TestComputerUseRejectsInvalidConfig(t *testing.T) {
	for _, tc := range []struct{ path, section, field, value string }{
		{"wayland.idle_timeout_seconds", "wayland", "idle_timeout_seconds", "0"},
		{"wayland.idle_timeout_seconds", "wayland", "idle_timeout_seconds", "9"},
		{"wayland.idle_timeout_seconds", "wayland", "idle_timeout_seconds", "3601"},
		{"backend", "", "backend", `"invalid"`},
		{"backend", "", "backend", `""`},
		{"screenshot.resolution", "screenshot", "resolution", `"01600x900"`},
		{"screenshot.resolution", "screenshot", "resolution", `"4096x2161"`},
		{"screenshot.resolution", "screenshot", "resolution", `"auto"`},
		{"screenshot.resolution", "screenshot", "resolution", `"original"`},
		{"screenshot.resolution", "screenshot", "resolution", `"raw"`},
		{"screenshot.jpeg_quality", "screenshot", "jpeg_quality", "0"},
		{"screenshot.jpeg_quality", "screenshot", "jpeg_quality", "101"},
		{"screenshot.settle_timeout_ms", "screenshot", "settle_timeout_ms", "-1"},
		{"screenshot.settle_timeout_ms", "screenshot", "settle_timeout_ms", "5001"},
		{"safety.action_timeout_seconds", "safety", "action_timeout_seconds", "0"},
		{"safety.action_timeout_seconds", "safety", "action_timeout_seconds", "301"},
		{"scripts.max_actions", "scripts", "max_actions", "0"},
		{"scripts.max_actions", "scripts", "max_actions", "11"},
		{"scripts.default_actions", "scripts", "default_actions", "0"},
		{"scripts.default_actions", "scripts", "default_actions", "11"},
		{"scripts.default_actions", "scripts", "default_actions", `3,"max_actions":2`},
	} {
		t.Run(tc.path+"="+tc.value, func(t *testing.T) {
			nested := `{"` + tc.field + `":` + tc.value + `}`
			if tc.section != "" {
				nested = `{"` + tc.section + `":` + nested + `}`
			}
			body := []byte(`{"computer_use":` + nested + `}`)
			for _, parse := range []func([]byte, config.Paths) (*config.Config, error){config.ParseConfigYAML, config.ParseAndValidateConfigJSON} {
				if _, err := parse(body, config.Paths{}); err == nil || !strings.Contains(err.Error(), "computer_use."+tc.path) {
					t.Fatalf("error for %s = %v, want computer_use.%s", body, err, tc.path)
				}
			}
		})
	}
}

func TestParseComputerUseResolution(t *testing.T) {
	for _, tc := range []struct {
		value         string
		width, height int
	}{
		{"source", 0, 0}, {"1600x900", 1600, 900}, {"240x240", 240, 240},
		{"4096x2160", 4096, 2160}, {"2160x4096", 2160, 4096},
		{"239x240", 0, 0}, {"240x239", 0, 0}, {"4097x240", 0, 0}, {"240x4097", 0, 0},
		{"4096x2161", 0, 0}, {"2161x4096", 0, 0}, {"4096x4096", 0, 0},
		{"", 0, 0}, {"auto", 0, 0}, {"original", 0, 0}, {"raw", 0, 0}, {"SOURCE", 0, 0}, {"source ", 0, 0}, {"240", 0, 0}, {"240x", 0, 0}, {"240x240x240", 0, 0},
		{"0240x240", 0, 0}, {"240x0240", 0, 0}, {"+240x240", 0, 0}, {"-240x240", 0, 0},
		{"240X240", 0, 0}, {"240×240", 0, 0}, {"２４０x240", 0, 0}, {"240x٢٤٠", 0, 0},
		{" 240x240", 0, 0}, {"240 x240", 0, 0}, {"240x240\n", 0, 0}, {"123456789012345x240", 0, 0},
	} {
		width, height, err := config.ParseComputerUseResolution(tc.value)
		if valid := tc.width != 0 || tc.value == "source"; (err == nil) != valid || width != tc.width || height != tc.height {
			t.Errorf("ParseComputerUseResolution(%q) = %dx%d, %v; want %dx%d (valid: %t)", tc.value, width, height, err, tc.width, tc.height, valid)
		}
	}
}

func TestComputerUseConfig(t *testing.T) {
	var defaults config.Config
	if defaults.ComputerUse.Enable {
		t.Fatal("computer use must be disabled by default")
	}

	var cfg config.Config
	if err := yaml.Unmarshal([]byte("computer_use:\n  enable: true\n"), &cfg); err != nil {
		t.Fatalf("unmarshal computer_use: %v", err)
	}
	if !cfg.ComputerUse.Enable {
		t.Fatal("computer_use.enable: true was not loaded")
	}
	roundTripped := config.JSONDTOToConfig(config.ConfigToJSONDTO(&cfg), config.Paths{})
	if !roundTripped.ComputerUse.Enable {
		t.Fatal("computer_use.enable: true was lost in the JSON settings round trip")
	}

	properties, ok := config.UISchemaMap()["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("UI schema properties are missing")
	}
	section, ok := properties["computer_use"].(map[string]interface{})
	if !ok {
		t.Fatal("UI schema has no computer_use section")
	}
	fields, ok := section["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("computer_use UI schema properties are missing")
	}
	enable, ok := fields["enable"].(map[string]interface{})
	if !ok {
		t.Fatal("computer_use.enable is missing from the UI schema")
	}
	if got := enable["type"]; got != "boolean" {
		t.Fatalf("computer_use.enable type = %v, want boolean", got)
	}
	if got := enable["default"]; got != false {
		t.Fatalf("computer_use.enable default = %v, want false", got)
	}

	raw, err := config.UISchemaJSONHiding("computer_use")
	if err != nil {
		t.Fatalf("hide computer_use: %v", err)
	}
	var hidden map[string]interface{}
	if err := json.Unmarshal(raw, &hidden); err != nil {
		t.Fatalf("decode hidden UI schema: %v", err)
	}
	hiddenProperties := hidden["properties"].(map[string]interface{})
	if _, found := hiddenProperties["computer_use"]; found {
		t.Fatal("computer_use remains visible in a build without computeruse")
	}
}

func TestComputerUseWaylandInteger(t *testing.T) {
	for _, parse := range []func([]byte, config.Paths) (*config.Config, error){config.ParseConfigYAML, config.ParseAndValidateConfigJSON} {
		for _, value := range []string{"10", "3600", "10.5", `"30"`} {
			_, err := parse([]byte(`{"computer_use":{"wayland":{"idle_timeout_seconds":`+value+`}}}`), config.Paths{})
			if valid := value == "10" || value == "3600"; (err == nil) != valid {
				t.Errorf("timeout %s: %v, want valid=%t", value, err, valid)
			}
		}
	}
}
