package tools

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestDecisionOnlyModelExcludedFromToolChoices(t *testing.T) {
	cfg := &config.Config{Models: []config.ModelEntry{
		{Model: "local/check", Decisions: &config.DecisionsModelOptions{Enable: true, Only: true, API: "systemone"}},
		{Model: "local/both", Decisions: &config.DecisionsModelOptions{Enable: true, API: "decisions"}},
	}}
	for _, def := range []string{SwitchModelTool(cfg).Definition.Description, SessionGoalTool(cfg).Definition.Description, CompactContextTool(cfg).Definition.Description} {
		if strings.Contains(def, "local/check") || !strings.Contains(def, "local/both") {
			t.Errorf("unexpected chat choices in %s", def)
		}
	}
	if modelSwitchOffered(cfg) {
		t.Error("decision-only model made switch_model available")
	}
}
