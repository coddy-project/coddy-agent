package session

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

type agentUpdateRecorder struct {
	chunkRecorder
	chunks []acp.MessageChunkUpdate
}

func (r *agentUpdateRecorder) SendSessionUpdate(_ string, update any) error {
	if u, ok := update.(acp.MessageChunkUpdate); ok {
		r.chunks = append(r.chunks, u)
	}
	return nil
}

func TestReplayAgentUpdates(t *testing.T) {
	rec := &agentUpdateRecorder{}
	m := &Manager{server: rec}
	msgs := []llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "ask", Name: "request_user_input_async"}}},
		{Role: llm.RoleTool, ToolCallID: "ask", Content: "Sent", AgentUpdate: "Which test?"},
		{Role: llm.RoleAssistant, Content: "Checking the results."},
		{Role: llm.RoleUser, Content: "Do not resume.", InterruptedTurn: true},
	}
	if err := m.replayConversation("demo", msgs, "", nil); err != nil {
		t.Fatal(err)
	}
	if len(rec.chunks) != 2 || rec.chunks[0].SessionUpdate != acp.UpdateTypeAgentMessageChunk || rec.chunks[0].Content.Text != "Which test?" || rec.chunks[0].MessageID != acp.MessageID(1) || rec.chunks[1].Content.Text != "Checking the results." {
		t.Errorf("replay = %+v", rec.chunks)
	}
}

type replayStatusRecorder struct {
	chunkRecorder
	statuses map[string]string
}

func (r *replayStatusRecorder) SendSessionUpdate(_ string, update any) error {
	if u, ok := update.(acp.ToolCallStatusUpdate); ok {
		r.statuses[u.ToolCallID] = u.Status
	}
	return nil
}

func TestReplayStoredToolStatuses(t *testing.T) {
	rec := &replayStatusRecorder{statuses: map[string]string{}}
	m := &Manager{server: rec}
	msgs := []llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "sleep", Name: "clock.sleep"}, {ID: "legacy", Name: "read"}}},
		{Role: llm.RoleTool, ToolCallID: "sleep", Content: "cancelled", ToolCancelled: true},
		{Role: llm.RoleTool, ToolCallID: "legacy", Content: "done"},
		{Role: llm.RoleTool, ToolCallID: "orphan", Content: "cancelled", ToolCancelled: true},
	}
	if err := m.replayConversation("demo", msgs, "", nil); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"sleep": "cancelled", "legacy": "completed", "orphan": "cancelled"} {
		if got := rec.statuses[id]; got != want {
			t.Errorf("%s status = %q, want %q", id, got, want)
		}
	}
}
