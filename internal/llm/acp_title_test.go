package llm

import "testing"

func TestACPDescriptiveRetitle(t *testing.T) {
	var last AgentToolCall
	st := newACPStreamState(func(c StreamChunk) { last = *c.AgentTool })
	for _, title := range []string{"Preparing file...", "Write notes.txt", "Write"} {
		st.tool(acpSessionUpdate{ToolCallID: "1", Title: title, Kind: "edit"})
	}
	st.endTools()
	if last.Title != "Write notes.txt" {
		t.Fatalf("last title = %q", last.Title)
	}
}
