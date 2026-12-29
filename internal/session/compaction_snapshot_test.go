package session

import (
	"reflect"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestCompactionSnapshot(t *testing.T) {
	prompt := llm.Message{Role: llm.RoleUser, Content: "keep this prompt"}
	first := NewCompactionSummaryMessage("first", "model")
	next := NewInTurnCompactionSummaryMessage(prompt.Content, "second", "model")
	next.CompactionBlock = true
	merged := NewInTurnCompactionSummaryMessage(prompt.Content, "merged", "model")
	merged.CompactionKeepFirst = true
	follow := llm.Message{Role: llm.RoleUser, Content: "follow up", FollowUp: true}
	for _, tc := range []struct {
		name string
		rows []llm.Message
	}{
		{"no summary", []llm.Message{prompt, follow}},
		{"single summary", []llm.Message{prompt, first, follow}},
		{"hidden prompt", []llm.Message{first, prompt, next, follow}},
		{"visible prompt", []llm.Message{first, next, prompt, follow}},
		{"merged root", []llm.Message{prompt, next, first, next, follow}},
		{"anchored merge", []llm.Message{first, prompt, next, merged, next, follow}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var full []llm.Message
			for _, m := range tc.rows {
				if m.CompactionSummary {
					full = append(full, make([]llm.Message, 1000)...)
				}
				full = append(full, m)
			}
			st := &State{Messages: full}
			rows, blocks, offset := st.CompactionSnapshot()
			wantBlocks, tail := LLMWindow(full)
			_, gotTail := LLMWindow(rows)
			if len(rows) > len(tc.rows) || !reflect.DeepEqual(blocks, wantBlocks) || gotTail+offset != tail || !reflect.DeepEqual(MessagesForLLM(rows), MessagesForLLM(full)) {
				t.Fatalf("rows=%d blocks=%v offset=%d", len(rows), blocks, offset)
			}
			open, ok := OpeningPromptIndex(rows)
			if !ok || rows[open].Content != prompt.Content {
				t.Fatal("lost opening prompt")
			}
			rows[len(rows)-1].Content = "changed"
			if st.Messages[len(full)-1].Content != follow.Content {
				t.Fatal("snapshot aliases state")
			}
		})
	}
}
