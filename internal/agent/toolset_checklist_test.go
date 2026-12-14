package agent

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
)

func TestPromptCacheToolsetChecklist(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		tools, denied           []string
		instructions, checklist bool
	}{
		{"hidden", []string{"read"}, nil, false, false},
		{"reader denied", nil, []string{todo.ToolNamePlanRead}, false, false},
		{"read only", []string{todo.ToolNamePlanRead}, nil, false, true},
		{"missing move", nil, []string{todo.ToolNameItemMove}, false, true},
		{"complete", todo.AllCoddyTodoToolNames, nil, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, st, _ := modelToolsAgent(t, session.ModeAgent, "", toolRow{Model: "fake/small", Tools: tc.tools, DisallowedTools: tc.denied})
			st.SetPlan([]acp.PlanEntry{{Content: "CHECKLIST_MARKER", Status: "pending"}})
			prompt := a.buildSystemPromptParts("agent", nil, a.currentToolDefinitions("agent"))
			for _, text := range []string{prompt.Content, prompt.DynamicSystem} {
				for _, name := range todo.AllCoddyTodoToolNames {
					if strings.Contains(text, name) != tc.instructions {
						t.Errorf("expected %s in system prompt: %t", name, tc.instructions)
					}
				}
			}
			rt := a.buildRequestRuntimeContext(t.Context(), prompt, prompt.ToolDefs, true)
			if strings.Contains(rt.legacy, "CHECKLIST_MARKER") != tc.checklist ||
				strings.Contains(rt.instructions, todo.ToolNamePlanRead) != tc.checklist ||
				strings.Contains(rt.userData+rt.instructions, "CHECKLIST_MARKER") {
				t.Errorf("unexpected checklist visibility in runtime context: %+v", rt)
			}
			if rt.appendOnly == nil {
				t.Fatalf("unexpected runtime fallback: %s", rt.fallbackReason)
			}
			if got := rt.appendOnly.Todo; (got != (llm.ResponsesRuntimeTodo{})) != tc.checklist {
				t.Errorf("unexpected append-only checklist: %+v", got)
			}
		})
	}
}
