package session

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func BenchmarkWriteSessionStats(b *testing.B) {
	dir := b.TempDir()
	known := true
	stats := SessionStats{
		TokenUsageTotal: TokenUsageTotals{
			UsageKnown: &known, InputTokens: 10000, OutputTokens: 1000,
			TotalTokens: 11000, CachedInputTokens: 4000,
		},
		TokenUsageByTurn: []TokenUsageTurn{{
			UsageKnown: &known, TurnIndex: 2, InputTokens: 3000,
			OutputTokens: 300, TotalTokens: 3300, CachedInputTokens: 1200,
		}},
		ContextBreakdown: &ContextBreakdown{SystemPrompt: 1000, Conversation: 5000},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := WriteSessionStats(dir, stats); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarkTurnMessageStart(b *testing.B) {
	state := &State{Messages: make([]llm.Message, 4096)}
	b.ReportAllocs()
	for b.Loop() {
		state.markTurnMessageStart()
	}
}
