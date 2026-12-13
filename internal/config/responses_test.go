package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResponsesOptionsRoundTrip(t *testing.T) {
	paths := Paths{Home: t.TempDir(), CWD: t.TempDir()}
	paths.ConfigPath = filepath.Join(paths.Home, "config.yaml")
	const source = `providers:
  - name: gateway
    type: openai
    api_base: https://gateway.example/v1
models:
  - model: gateway/custom
    responses:
      use_api: true
      dynamic_instructions: false
  - model: gateway/other
    responses:
      lossless_replay: true
  - model: gateway/chat
`
	parse := func(data []byte) *Config {
		t.Helper()
		cfg, err := ParseConfigYAML(data, paths)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	check := func(cfg *Config) {
		t.Helper()
		custom, err := cfg.ResolveLLM("gateway/custom")
		if err != nil {
			t.Fatal(err)
		}
		r := custom.Responses
		if !r.UseAPI || r.DynamicInstructions == nil || *r.DynamicInstructions || r.LosslessReplay != nil {
			t.Fatalf("custom options = %+v, want explicit Responses, dynamic false and replay unset", r)
		}
		other, err := cfg.ResolveLLM("gateway/other")
		if err != nil {
			t.Fatal(err)
		}
		r = other.Responses
		if r.UseAPI || r.DynamicInstructions != nil || r.LosslessReplay == nil || !*r.LosslessReplay {
			t.Fatalf("other options = %+v, want no API switch, dynamic unset and replay true", r)
		}
		if cfg.FindModelEntry("gateway/chat").Responses != nil {
			t.Fatal("an absent block became explicit")
		}
	}
	cfg := parse([]byte(source))
	check(cfg)
	jsonData, err := json.Marshal(ConfigToJSONDTO(cfg))
	if err != nil {
		t.Fatal(err)
	}
	var dto ConfigJSON
	if err := json.Unmarshal(jsonData, &dto); err != nil {
		t.Fatal(err)
	}
	saved := JSONDTOToConfig(&dto, paths)
	check(saved)
	if err := os.WriteFile(paths.ConfigPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	// An unrelated Settings edit must keep the options, including explicit false.
	saved.Agent.MaxTurns++
	yamlData, err := MarshalConfigYAMLForEdit(saved, cfg, cfg, paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	check(parse(yamlData))

	*ConfigToJSONDTO(cfg).Models[0].Responses.DynamicInstructions = true
	*dto.Models[0].Responses.DynamicInstructions = true
	check(cfg)
	check(saved)
}

func TestResponsesOptionsCanBeStagedIndependently(t *testing.T) {
	paths := testPathConfig(t, withModeline("providers:\n  - name: gateway\n    type: openai\nmodels:\n  - model: gateway/custom\n"))
	commands := mustParseUCI(t,
		`set models[model=gateway/custom].responses.use_api=true`,
		`set models[model=gateway/custom].responses.dynamic_instructions=true`,
		`set models[model=gateway/custom].responses.lossless_replay=false`,
		`delete models[model=gateway/custom].responses.dynamic_instructions`,
	)
	if _, err := CommitUCICommands(paths, commands); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := cfg.ResolveLLM("gateway/custom")
	if err != nil {
		t.Fatal(err)
	}
	r := resolved.Responses
	if !r.UseAPI || r.DynamicInstructions != nil || r.LosslessReplay == nil || *r.LosslessReplay {
		t.Fatalf("options = %+v, want explicit Responses, dynamic unset and replay false", r)
	}
}

func TestResponsesUseAPIRequiresOpenAI(t *testing.T) {
	const source = `providers:
  - name: hosted
    type: anthropic
models:
  - model: hosted/example
    responses:
      use_api: true
`
	_, err := ParseConfigYAML([]byte(source), Paths{Home: t.TempDir(), CWD: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "responses.use_api") {
		t.Fatalf("expected an error about responses.use_api, got %v", err)
	}
}
