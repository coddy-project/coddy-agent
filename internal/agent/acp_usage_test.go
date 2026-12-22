package agent

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// A session on an acp model reports the context fill the agent itself sent:
// the scripted agent's usage_update of 100 out of 1000 reaches the surface as
// the ring's usage_update and stays on the session's breakdown for replays
// (a new client, a disk refresh), where the transcript estimate does not
// measure the agent's own context.
func TestACPModelReportsTheAgentsContextUsage(t *testing.T) {
	cfg, _ := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{{Status: true, Text: []string{"done"}}}})
	st := storedACPSession(t, "sess_acp_usage")
	sender := &acpSender{}
	if err := runACPTurn(t, cfg, st, sender, "hi"); err != nil {
		t.Fatal(err)
	}

	sender.mu.Lock()
	var usage *acp.UsageUpdate
	for _, u := range sender.updates {
		if v, ok := u.(acp.UsageUpdate); ok {
			cp := v
			usage = &cp
		}
	}
	sender.mu.Unlock()
	if usage == nil {
		t.Fatalf("the surface received no usage_update: %#v", sender.updates)
	}
	if usage.Used != 100 || usage.Size != 1000 {
		t.Fatalf("usage_update = %+v, want the agent's report of 100 out of 1000", usage)
	}

	b := st.GetLastContextBreakdown()
	if b == nil || b.AgentUsage == nil {
		t.Fatalf("the session keeps no agent-reported usage: %#v", b)
	}
	if b.AgentUsage.Used != 100 || b.AgentUsage.Size != 1000 {
		t.Fatalf("AgentUsage = %+v, want used 100 of size 1000", b.AgentUsage)
	}
	if got := b.WindowUsage("agent/default"); got != 100 {
		t.Fatalf("WindowUsage = %d, want the agent-reported 100", got)
	}
	stats, err := session.ReadSessionStats(st.GetPersistedSessionDir())
	if err != nil || stats == nil || stats.ContextBreakdown == nil {
		t.Fatalf("stored stats = %+v, %v", stats, err)
	}
	if u := stats.ContextBreakdown.ReportedUsage("agent/default"); u == nil || u.Used != 100 || u.Size != 1000 {
		t.Fatalf("stored usage = %+v", u)
	}
}
