package session

import "testing"

// The context fill an agent provider reports itself (usage_update) wins the
// ring over Coddy's transcript estimate, but only for the model it was
// measured under: a stale report from a model the session no longer runs on
// must not serve as the new model's fill.
func TestWindowUsagePrefersTheAgentsReport(t *testing.T) {
	b := &ContextBreakdown{
		EstimatedTotal: 5000,
		AgentUsage:     &AgentContextUsage{Model: "agent/default", Used: 100, Size: 1000},
	}
	if got := b.WindowUsage("agent/default"); got != 100 {
		t.Fatalf("WindowUsage = %d, want the agent-reported 100", got)
	}
	b.AgentUsage.Model = ""
	if u := b.ReportedUsage("agent/default"); u != nil {
		t.Fatalf("unattributed report applies to another model: %+v", u)
	}
	b.AgentUsage.Model = "agent/other"
	if got := b.WindowUsage("agent/default"); got != 5000 {
		t.Fatalf("WindowUsage = %d, want the estimate 5000 for another model's report", got)
	}
}
