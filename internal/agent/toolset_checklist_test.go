package agent

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
)

func TestToolsetChecklistPrompt(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		tools                   []string
		instructions, checklist bool
	}{
		{"hidden", []string{"read"}, false, false},
		{"read only", []string{todo.ToolNamePlanRead}, false, true},
		{"complete", todo.AllCoddyTodoToolNames, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, st, _ := modelToolsAgent(t, session.ModeAgent, "", toolRow{Model: "fake/small", Tools: tc.tools})
			st.SetPlan([]acp.PlanEntry{{Content: "CHECKLIST_MARKER", Status: "pending"}})
			prompt := a.buildSystemPromptParts("agent", nil, a.currentToolDefinitions("agent"))
			if got := strings.Contains(prompt.Content, "Todo checklist status flow"); got != tc.instructions {
				t.Errorf("checklist instructions present = %t, want %t", got, tc.instructions)
			}
			if got := strings.Contains(a.buildTurnContext(prompt), "CHECKLIST_MARKER"); got != tc.checklist {
				t.Errorf("current checklist present = %t, want %t", got, tc.checklist)
			}
		})
	}
}
