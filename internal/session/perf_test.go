package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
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

func BenchmarkPromptHistory(b *testing.B) {
	msgs := buildHistory(3000)
	toolResult := strings.Repeat("tool output\n", 4096)
	for i := range msgs {
		switch msgs[i].Role {
		case llm.RoleUser:
			msgs[i].Content = "Review the **API** in `app.go`"
		case llm.RoleTool:
			msgs[i].Content = toolResult
		}
	}
	state := &State{ID: "sess_benchmark", Messages: msgs}
	mgr := &Manager{sessions: map[string]*State{state.ID: state}}
	b.ReportAllocs()
	for b.Loop() {
		prompts, err := mgr.PromptHistory(state.ID)
		if err != nil || len(prompts) != 1000 {
			b.Fatalf("got %d prompts: %v", len(prompts), err)
		}
	}
}

func BenchmarkHistorySearch(b *testing.B) {
	root := b.TempDir()
	messages := buildHistory(300)
	for i := range messages {
		if messages[i].Role == llm.RoleTool {
			messages[i].Content = strings.Repeat("tool output\n", 1024)
		}
	}
	data, _, err := encodeMessagesFile(messages, nil, "")
	if err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(root, messagesFile)
	if err := os.WriteFile(path, data, 0600); err != nil {
		b.Fatal(err)
	}
	rows := []SessionListEntry{{bundleDir: root}}
	for _, name := range []string{"rebuild", "disk", "cached"} {
		b.Run(name, func(b *testing.B) {
			fs := &FileStore{Root: root}
			b.ReportAllocs()
			if name == "rebuild" {
				b.SetBytes(int64(len(data)))
			}
			if _, err := fs.FilterSnapshotListForSearch(rows, "repository 298"); err != nil {
				b.Fatal(err)
			}
			for b.Loop() {
				if name == "rebuild" {
					if err := os.Remove(filepath.Join(root, searchSidecar)); err != nil {
						b.Fatal(err)
					}
				}
				if name != "cached" {
					fs = &FileStore{Root: root}
				}
				if got, err := fs.FilterSnapshotListForSearch(rows, "repository 298"); err != nil || len(got) != 1 {
					b.Fatalf("%v: %v", got, err)
				}
			}
		})
	}
}

func BenchmarkKimiUsageKeyFingerprint(b *testing.B) {
	p := config.ProviderConfig{Name: "work", Type: "kimi", APIKey: "synthetic-key"}
	dir := b.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		providerUsageFingerprint(p, dir, false)
	}
}
