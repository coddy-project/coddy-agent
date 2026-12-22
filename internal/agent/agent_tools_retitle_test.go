package agent

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestACPAgentToolRetitlePreservesProgress(t *testing.T) {
	for _, tc := range []struct{ name, status, input, want string }{
		{"pending", "pending", "", "pending"},
		{"input sent", "pending", "notes.txt", "in_progress"},
		{"running without input", "in_progress", "", "in_progress"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, st, sender := acpGuardAgent(nil)
			rows := a.newAgentToolRows(st.ID)
			call := llm.AgentToolCall{ID: "1", Title: "Preparing file...", Kind: "edit", Status: tc.status, Input: tc.input}
			rows.report(call, 3)
			before := len(sender.updates)
			call.Title = "Write notes.txt"
			rows.report(call, 7)
			rows.report(call, 8)
			if len(sender.updates) != before+1 {
				t.Fatalf("title updates = %+v", sender.updates[before:])
			}
			u, ok := sender.updates[before].(acp.ToolCallUpdate)
			if !ok || u.ToolCallID != session.AgentToolID(call.ID) || u.Title != call.Title || u.Status != tc.want {
				t.Fatalf("retitle = %+v, want %q %s", u, call.Title, tc.want)
			}
			if stored := rows.stored(); len(stored) != 1 || stored[0].TextOffset != 3 || stored[0].Title != call.Title {
				t.Fatalf("stored = %+v", stored)
			}
		})
	}
}
