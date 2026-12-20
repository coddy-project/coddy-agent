package config_test

import (
	"encoding/json"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"gopkg.in/yaml.v3"
)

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
