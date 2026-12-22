package llm

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
)

// The agent's usage_update (its own context fill) reaches the session through
// Conversation.UsageUpdate: the ring shows the agent's own numbers, not
// Coddy's transcript estimate against the row's configured window.
func TestACPProviderReportsTheAgentsUsageUpdate(t *testing.T) {
	in, _ := acpRow(t, acptest.Script{Turns: []acptest.Turn{{Status: true, Text: []string{"done"}}}})
	var usages []AgentUsageUpdate
	ctx := conversation(t, "s1", func(c *Conversation) {
		c.UsageUpdate = func(u AgentUsageUpdate) { usages = append(usages, u) }
	})
	if _, err := newACPTestProvider(t, in).Stream(ctx, sys(u("hi")), nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(usages) == 0 {
		t.Fatal("Conversation.UsageUpdate was not called for the agent's usage_update")
	}
	last := usages[len(usages)-1]
	if last.Used != 100 || last.Size != 1000 {
		t.Fatalf("UsageUpdate = %+v, want used 100 of size 1000", last)
	}
}
