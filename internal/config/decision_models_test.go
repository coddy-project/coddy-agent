package config

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const decisionModelsYAML = `providers:
  - name: local
    type: openai
    api_base: http://localhost:8000/v1
  - name: hosted
    type: neuraldeep
  - name: other
    type: anthropic
models:
  - model: local/a-decision
    decisions: {enable: true, api: systemone, only: true}
  - model: local/b-chat
  - model: hosted/frida-decisions
    decisions: {enable: false}
  - model: hosted/clef-flash
  - model: other/chat
  - model: other/manual-only
    decisions: {enable: false, only: true}
`

func TestDecisionModelConfigChatResolution(t *testing.T) {
	cfg, err := parseValidateYAMLBytes(decisionModelsYAML+"decisions: {model: local/a-decision}\n", Paths{})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.FirstModelID(); got != "local/b-chat" {
		t.Errorf("FirstModelID = %q, want local/b-chat", got)
	}
	if got := cfg.FirstNonACPModelID(); got != "local/b-chat" {
		t.Errorf("FirstNonACPModelID = %q, want local/b-chat", got)
	}
	if _, err := cfg.MatchModelID("a-decision"); err == nil {
		t.Error("MatchModelID accepted a decision-only model")
	}
	if _, err := cfg.ResolveLLM("local/a-decision"); err == nil {
		t.Error("ResolveLLM accepted a decision-only model")
	}
	if got := cfg.FindChatModel("other/manual-only"); got != nil {
		t.Errorf("FindChatModel returned disabled decision-only row: %+v", got)
	}
	if got := cfg.EffectiveDecisions(cfg.FindModelEntry("hosted/clef-flash")); got == nil || !got.Enable || !got.Only || got.API != "systemone" {
		t.Errorf("catalog options for clef-flash = %+v", got)
	}
	if got := cfg.FindChatModel("hosted/clef-flash"); got != nil {
		t.Errorf("FindChatModel returned catalog decision-only row: %+v", got)
	}
}

func TestDecisionModelConfigReferences(t *testing.T) {
	for _, tc := range []struct {
		name string
		more string
		want string
	}{
		{"unknown capability", "decisions: {model: local/b-chat}\n", ""},
		{"unknown provider", "decisions: {model: missing/some-model}\n", "unknown provider"},
		{"unknown model", "decisions: {model: local/some-model}\n", "not found"},
		{"unsupported provider", "decisions: {model: other/chat}\n", "anthropic"},
		{"explicit opt out", "decisions: {model: hosted/frida-decisions}\n", "disabled"},
		{"chat default", "agent: {model: local/a-decision}\n", "decision-only"},
		{"compaction", "compaction: {model: local/a-decision}\n", "decision-only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseValidateYAMLBytes(decisionModelsYAML+tc.more, Paths{})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDecisionModelConfigUnknownSelection(t *testing.T) {
	for _, tc := range []struct {
		name, options string
		chat          bool
	}{
		{"unknown", "", false},
		{"manual auto detection and hybrid", "    decisions: {enable: true, only: false}\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := parseValidateYAMLBytes(`providers:
  - name: local
    type: openai
    api_base: http://localhost:8000/v1
decisions: {model: local/unknown}
models:
  - model: local/unknown
`+tc.options, Paths{})
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.FindChatModel("local/unknown") != nil; got != tc.chat {
				t.Errorf("chat eligible = %t, want %t", got, tc.chat)
			}
			opts := cfg.EffectiveDecisions(cfg.FindModelEntry("local/unknown"))
			if tc.chat && (opts == nil || !opts.Enable || opts.API != "") || !tc.chat && opts != nil {
				t.Errorf("unexpected effective options: %+v", opts)
			}
		})
	}
}

func TestDecisionModelConfigRoundTrip(t *testing.T) {
	cfg, err := parseValidateYAMLBytes(decisionModelsYAML, Paths{})
	if err != nil {
		t.Fatal(err)
	}
	dto := ConfigToJSONDTO(cfg)
	dto.Models[0].Decisions.API = "decisions"
	if cfg.Models[0].Decisions.API != "systemone" {
		t.Fatal("DTO modified live options")
	}
	data, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"decisions":{"enable":false}`) || dto.Models[3].Decisions != nil {
		t.Fatalf("JSON DTO lost explicit false or added implicit options: %+v", dto.Models)
	}
	roundTrip := JSONDTOToConfig(dto, Paths{})
	dto.Models[0].Decisions.Enable = false
	if !roundTrip.Models[0].Decisions.Enable {
		t.Fatal("DTO modified decoded options")
	}
	data, err = yaml.Marshal(roundTrip.Models)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "enable: false"); got != 2 {
		t.Fatalf("YAML lost explicit false: %s", data)
	}
}

func TestDecisionModelConfigOpenAIBase(t *testing.T) {
	for _, tc := range []struct {
		name, base string
		wantError  bool
	}{
		{"local", "", true},
		{"local", "http://localhost:8000/v1", false},
		{"openai", "", false},
	} {
		t.Run(tc.name+"/"+tc.base, func(t *testing.T) {
			ref := tc.name + "/unknown"
			cfg := &Config{
				Providers: []ProviderConfig{{Name: tc.name, Type: "openai", APIBase: tc.base}},
				Models:    []ModelEntry{{Model: ref}},
				Decisions: DecisionsConfig{Model: ref},
			}
			err := cfg.ValidateModelsProvidersAndAgent()
			if tc.wantError && (err == nil || !strings.Contains(err.Error(), "api_base")) || !tc.wantError && err != nil {
				t.Errorf("unexpected validation error: %v", err)
			}
		})
	}
}

func TestDecisionModelConfigRequiresEnable(t *testing.T) {
	_, err := parseValidateYAMLBytes(`providers: [{name: openai, type: openai}]
models: [{model: openai/gpt-6-luna, decisions: {only: true}}]`, Paths{})
	if err == nil || !strings.Contains(err.Error(), "enable") {
		t.Errorf("YAML error = %v, want required enable", err)
	}
	_, err = ParseAndValidateConfigJSON([]byte(`{"providers":[{"name":"openai","type":"openai"}],"models":[{"model":"openai/gpt-6-luna","decisions":{"only":true}}]}`), Paths{})
	if err == nil || !strings.Contains(err.Error(), "enable") {
		t.Errorf("JSON error = %v, want required enable", err)
	}
}

func TestDecisionModelConfigUsesCachedMetadataOffline(t *testing.T) {
	cfg, err := parseValidateYAMLBytes(`providers:
  - name: local
    type: openai
    api_base: http://localhost:8000/v1
decisions: {model: local/vendor/classifier}
models:
  - model: local/vendor/classifier
    decisions: {enable: true, api: systemone, only: true, detected: true}
`, Paths{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(ConfigToJSONDTO(cfg))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := ParseAndValidateConfigJSON(data, Paths{})
	if err != nil {
		t.Fatal(err)
	}
	ref := loaded.Decisions.Model
	got := loaded.EffectiveDecisions(loaded.FindModelEntry(ref))
	if want := (DecisionsModelOptions{Enable: true, API: "systemone", Only: true, Detected: true}); got == nil || *got != want {
		t.Fatalf("cached options = %+v, want %+v", got, want)
	}
	if loaded.FindChatModel(ref) != nil || len(loaded.DecisionsCatalogCapabilities()) != 0 {
		t.Fatal("cached decision-only model became a chat row or reported as an embedded capability")
	}
}
