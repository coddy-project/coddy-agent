package session

import (
	"math"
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
		{"counter overflow", "hub/configured", 999, math.MaxInt, math.MaxInt},
		{"exact measurement", "hub/configured", 900, 900, 1000},
		{"small correction", "hub/configured", 900, 899, 1000},
		{"provider counted more", "hub/configured", 900, 920, 1020},
		{"same model", "hub/configured", 900, 500, 610},
		{"rounded growth margin", "hub/configured", 999, 500, 502},
		{"model switched", "hub/reported", 900, 500, 1000},
		{"missing estimate", "hub/configured", 0, 500, 1000},
		{"projection shrank", "hub/configured", 1100, 1200, 1200},
		{"legacy measurement", "", 900, 500, 1000},
		{"legacy underestimate", "", 900, 1100, 1000},
		{"small decrease", "hub/configured", 1001, 500, 500},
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
