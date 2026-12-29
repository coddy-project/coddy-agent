package session

import (
	"slices"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// CompactionSnapshot copies the active chain and tail under one read lock.
// A hidden opening prompt stays in its relative position for the split and
// merge planners. MessagesForLLM still excludes it from the provider input.
// Summary copies retain their depth but no longer carry parent counts.
// blocks lists original transcript positions; add offset to tail positions.
func (s *State) CompactionSnapshot() (rows []llm.Message, blocks []int, offset int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	blocks, tail := LLMWindow(s.Messages)
	if len(blocks) == 0 {
		return slices.Clone(s.Messages), nil, 0
	}
	open, found := OpeningPromptIndex(s.Messages)
	hidden := found && open < tail
	rows = make([]llm.Message, 0, len(blocks)+1+len(s.Messages)-tail)
	for _, idx := range blocks {
		if hidden && open < idx {
			rows = append(rows, s.Messages[open])
			hidden = false
		}
		rows = append(rows, projectedSummary(s.Messages[idx]))
	}
	offset = tail - len(rows)
	return append(rows, s.Messages[tail:]...), blocks, offset
}
