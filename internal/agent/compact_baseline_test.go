package agent

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestAutoCompactUsesMeasuredBaseline(t *testing.T) {
	for _, tc := range []struct {
		name                string
		threshold, measured int
		want                bool
	}{
		{"below default", 0, 839, false},
		{"at default", 0, 840, true},
		{"below explicit threshold", 80, 689, false},
		{"at explicit threshold", 80, 690, true},
		{"missing measurement", 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := seededCompactState(t, 3)
			p := &compactCannedProvider{t: t, summary: "summary"}
			keep := 1
			a := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep, ThresholdPercent: tc.threshold}, p)
			a.cfg.Models[0].MaxContextTokens = 1000
			// The local estimate alone would always trigger. The last 100 estimated
			// tokens add 110 to the measured input, including the growth margin.
			st.SetLastContextBreakdown(&session.ContextBreakdown{EstimatedTotal: 980, ProviderEstimateTokens: 880, ProviderInputTokens: tc.measured, ProviderModel: st.EffectiveModelID(a.cfg)})
			if got := a.maybeAutoCompact(context.Background()); got != tc.want {
				t.Errorf("compacted = %t, want %t", got, tc.want)
			}
			wantCalls := 0
			if tc.want {
				wantCalls = 1
			}
			if len(p.requests) != wantCalls {
				t.Errorf("summarizer calls = %d, want %d", len(p.requests), wantCalls)
			}
		})
	}
}
