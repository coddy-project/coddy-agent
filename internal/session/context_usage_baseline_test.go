package session

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func TestSendContextUsageUpdateUsesMeasuredBaseline(t *testing.T) {
	cfg := windowTestConfig(t.TempDir())
	cfg.Agent.Model = "hub/configured"
	m := newWindowTestManager(t, cfg, &windowListing{}, nil)
	sender := m.server.(*contextUsageCapture)
	st := &State{ID: "sess_usage_baseline", Mode: ModeAgent, contextWindows: m}
	for _, tc := range []struct {
		name, model                 string
		estimateAtSend, input, want int
	}{
		{"same model", "hub/configured", 900, 500, 610},
		{"rounded growth margin", "hub/configured", 999, 500, 502},
		{"model switched", "hub/reported", 900, 500, 1000},
		{"missing estimate", "hub/configured", 0, 500, 1000},
		{"projection shrank", "hub/configured", 1100, 1200, 1200},
		{"legacy measurement", "", 900, 500, 1000},
		{"legacy underestimate", "", 900, 1100, 1200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st.SetLastContextBreakdown(&ContextBreakdown{
				EstimatedTotal: 1000, ProviderEstimateTokens: tc.estimateAtSend,
				ProviderInputTokens: tc.input, ProviderModel: tc.model,
			})
			before := len(sender.updates)
			m.sendContextUsageUpdate(st.ID, st)
			if len(sender.updates) != before+1 {
				t.Fatal("expected one usage update")
			}
			update, ok := sender.updates[before].(acp.UsageUpdate)
			if !ok || update.Used != tc.want || update.Size != 32000 {
				t.Fatalf("usage = %+v, want %d of 32000", sender.updates[before], tc.want)
			}
		})
	}
}
