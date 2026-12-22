package agent

import (
	"crypto/rand"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	commandMinBytes  = 8 << 10
	commandEdgeBytes = 1024
)

// Decide once, before the result enters either history. Re-evaluating the
// setting or the tool offer during replay would invalidate a cached prefix.
func (a *Agent) markCommandPreview(m *llm.Message) {
	// Hook feedback is part of Content and must reach the model in full.
	if a.callHasHookText || len(m.ImageParts) != 0 || len(m.Content) < commandMinBytes {
		return
	}
	re := &a.cfg.Compaction.ResultEviction
	if !re.CommandPreview || !re.IsEnabled() || len(m.Content) <= re.EffectiveMinResultBytes() {
		return
	}
	if t := a.evictionTransport; t != nil {
		if !t.commandRecovery {
			return
		}
	} else if !offersTool(a.currentToolDefinitions(a.state.EffectiveMode()), "keep_result") {
		// A persisted permission resumes before the continuation builds its transport.
		return
	}
	if utf8.ValidString(m.Content) {
		// Provider call IDs can repeat even within one session.
		m.CommandPreviewID = rand.Text()
	}
}

func commandEdges(text string) (int, int) {
	head, tail := commandEdgeBytes, len(text)-commandEdgeBytes
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	for tail < len(text) && !utf8.RuneStart(text[tail]) {
		tail++
	}
	return head, tail
}

// Only the provider sees the preview. The persisted tool result and the
// output of a later keep_result call both contain the retained text.
func projectCommandPreviews(msgs []llm.Message) []llm.Message {
	var out []llm.Message
	for i := range msgs {
		m := &msgs[i]
		if m.CommandPreviewID == "" || m.Role != llm.RoleTool || len(m.Content) < commandMinBytes || len(m.ImageParts) != 0 {
			continue
		}
		if out == nil {
			out = slices.Clone(msgs)
		}
		head, tail := commandEdges(m.Content)
		out[i].Content = fmt.Sprintf("[run_command preview, %d bytes; get retained output without rerunning: keep_result {\"command_id\":%q}]\n%s\n[...]\n%s", len(m.Content), m.CommandPreviewID, m.Content[:head], m.Content[tail:])
		out[i].CommandPreviewID = ""
	}
	if out == nil {
		return msgs
	}
	return out
}

func (a *Agent) commandResult(id string) (string, error) {
	if id == "" {
		return "", fmt.Errorf("keep_result: missing command_id")
	}
	msgs := a.state.GetMessages()
	_, tail := session.LLMWindow(msgs)
	for i := len(msgs) - 1; i >= tail; i-- {
		m := &msgs[i]
		if m.Role == llm.RoleTool && m.CommandPreviewID == id {
			return m.Content, nil
		}
	}
	return "", fmt.Errorf("keep_result: unknown or expired command_id in this session")
}
