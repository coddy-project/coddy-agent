package session

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func BenchmarkAttentionTurn(b *testing.B) {
	m := &Manager{runner: func(context.Context, *State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "end_turn", nil
	}}
	st := &State{ID: "bench"}
	st.SetMode("ask")
	ctx := b.Context()
	prompt := []acp.ContentBlock{{Type: "text", Text: "hello"}}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := m.runSupervisedTurn(ctx, st, prompt, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAttentionSnapshot(b *testing.B) {
	var a TurnAttention
	a.BeginTurn()
	defer a.EndTurn(false)
	b.ReportAllocs()
	for b.Loop() {
		_ = a.Snapshot()
	}
}
