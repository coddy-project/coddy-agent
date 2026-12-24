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
