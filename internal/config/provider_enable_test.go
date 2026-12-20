package config

import (
	"strings"
	"testing"
)

func TestProviderEnableResolution(t *testing.T) {
	off := false
	cfg := &Config{
		Providers: []ProviderConfig{{Name: "paused", Type: "openai", Enable: &off}, {Name: "live", Type: "openai"}},
		Models: []ModelEntry{
			{Model: "paused/qwen"},
			{Model: "live/paused/qwen"},
			{Model: "paused/classifier", Decisions: &DecisionsModelOptions{Only: true}},
		},
	}
	if _, err := cfg.ResolveLLM("paused/qwen"); err == nil || !strings.Contains(err.Error(), "providers[].enable") {
		t.Errorf("ResolveLLM on paused row: %v", err)
	}
	if id, err := cfg.MatchModelID("paused/qwen"); err == nil {
		t.Errorf("paused exact match selected %q", id)
	}
	if got := cfg.DisabledProviderOf("paused/classifier"); got != "" {
		t.Errorf("decision-only model reported as disabled chat model of %q", got)
	}
	if err := (Supervisor{Model: "paused/qwen"}).Validate(cfg); err != nil {
		t.Errorf("paused supervisor model must remain valid: %v", err)
	}
}
