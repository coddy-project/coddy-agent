package session

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestDecisionOnlyModelExcludedFromSession(t *testing.T) {
	cfg := &config.Config{Paths: config.Paths{Home: t.TempDir()}, Models: []config.ModelEntry{
		{Model: "local/check", Decisions: &config.DecisionsModelOptions{Enable: true, Only: true, API: "systemone"}},
		{Model: "local/both", Decisions: &config.DecisionsModelOptions{Enable: true, API: "decisions"}},
	}}
	st := &State{SelectedModelID: "local/check"}
	if got := st.EffectiveModelID(cfg); got != "local/both" {
		t.Errorf("restored model = %q", got)
	}
	if ids := configuredModelIDs(cfg); len(ids) != 1 || ids[0] != "local/both" {
		t.Errorf("session choices = %v", ids)
	}
	for _, opt := range BuildACPConfigOptions(cfg, st) {
		if opt.ID == "model" {
			if opt.CurrentValue != "local/both" || len(opt.Options) != 1 || opt.Options[0].Value != "local/both" {
				t.Errorf("ACP options = %+v", opt)
			}
			return
		}
	}
	t.Error("ACP lost the hybrid model")
}
