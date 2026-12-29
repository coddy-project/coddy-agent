package agent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const archiveBenchmarkSummary = "Synthetic workspace progress: the fixture is ready and the remaining work is to check the output."

type archiveBenchmarkProvider struct {
	requests [2][]llm.Message
	calls    int
}

func (p *archiveBenchmarkProvider) Complete(_ context.Context, msgs []llm.Message, _ []llm.ToolDefinition) (*llm.Response, error) {
	if p.calls >= len(p.requests) {
		return nil, fmt.Errorf("unexpected compaction provider call %d", p.calls+1)
	}
	p.requests[p.calls] = msgs
	p.calls++
	return &llm.Response{Content: archiveBenchmarkSummary, StopReason: "end_turn"}, nil
}

func (*archiveBenchmarkProvider) Stream(context.Context, []llm.Message, []llm.ToolDefinition, func(llm.StreamChunk)) (*llm.Response, error) {
	return nil, fmt.Errorf("compaction must not stream")
}

func BenchmarkCompactionArchiveScaling(b *testing.B) {
	for _, tc := range []struct {
		name       string
		window     int
		wantMerged int
		mergeOnly  bool
	}{
		{name: "fold_no_merge", window: 64000},
		{name: "fold_with_merge", window: 30000, wantMerged: 4},
		{name: "merge_only", window: 30000, wantMerged: 4, mergeOnly: true},
	} {
		for _, archived := range []int{0, 10000, 50000, 100000} {
			b.Run(fmt.Sprintf("%s/archive=%d", tc.name, archived), func(b *testing.B) {
				benchmarkCompactionArchive(b, archived, tc.window, tc.wantMerged, tc.mergeOnly)
			})
		}
	}
}

func benchmarkCompactionArchive(b *testing.B, archived, window, wantMerged int, mergeOnly bool) {
	const blocks, compacted, kept = 5, 8, 4
	const model = "fake/model"
	rows := make([]llm.Message, 0, archived+blocks+compacted+kept+1)
	payload := strings.Repeat("The synthetic file has one more entry to review. ", 6)
	for i := range archived {
		rows = append(rows, llm.Message{
			Role:    []llm.Role{llm.RoleUser, llm.RoleAssistant}[i%2],
			Content: fmt.Sprintf("Archived row %d. %s", i, payload),
		})
	}
	for i := range blocks {
		row := chainBlock(fmt.Sprintf("Previous summary %d", i), 2000)
		row.CompactionBlock = i != 0
		rows = append(rows, row)
	}
	for i := range (compacted + kept) / 2 {
		rows = append(rows, userText(fmt.Sprintf("Active question %d. %s", i, payload)),
			llm.Message{Role: llm.RoleAssistant, Content: fmt.Sprintf("Active answer %d. %s", i, payload)})
	}
	keep, discover := kept/2, false
	st := &session.State{ID: "sess_archive_benchmark", CWD: b.TempDir(), Mode: session.ModeAgent}
	pcRecordTurnSend(st, model)
	send, _ := st.TurnSend()
	provider := &archiveBenchmarkProvider{}
	ag := NewAgent(&config.Config{
		Paths:      config.Paths{Home: b.TempDir()},
		Providers:  []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}},
		Models:     []config.ModelEntry{{Model: model, MaxTokens: 100, MaxContextTokens: window}},
		Agent:      config.Agent{Model: model},
		Compaction: config.Compaction{KeepRecentTurns: &keep},
		Rules:      config.Rules{AutoDiscover: &discover},
	}, st, resumePermissionSender{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ag.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return provider, nil }
	chain, err := ag.compactionChain("", "")
	if err != nil {
		b.Fatal(err)
	}
	previous := append([]llm.Message{send.System}, llmHistoryMessages(session.MessagesForLLM(rows))...)
	var cuts []int
	if !mergeOnly {
		cuts = append(cuts, 1+blocks+compacted)
	}
	if wantMerged > 0 {
		cuts = append(cuts, 1+1+wantMerged)
	}
	if mergeOnly {
		rows = slices.Insert(rows, len(rows)-kept, session.NewCompactionBlockMessage(archiveBenchmarkSummary, model, true))
	}

	// Reserve space for two inserts. Only the suffix at and after the base row
	// needs resetting; the untimed preflight checks that the archive is untouched.
	transcript := make([]llm.Message, len(rows), len(rows)+2)
	copy(transcript, rows)
	reset := func() {
		*provider = archiveBenchmarkProvider{}
		copy(transcript[archived:], rows[archived:])
		// The main request predates the new block in the merge-only fixture.
		st.Messages = transcript[:archived+blocks]
		ag.noteAcceptedChainPrefix(rows[archived : archived+blocks])
		st.Messages = transcript
	}
	ctx := context.Background()
	measure := func(progress *compactionRow) (merged int, result *CompactionResult, err error) {
		if mergeOnly {
			merged, err = ag.mergeChain(ctx, chain, "", "", progress)
			return merged, nil, err
		}
		result, err = ag.CompactSession(ctx, CompactOptions{})
		if result != nil {
			merged = result.MergedSummaries
		}
		return merged, result, err
	}
	check := func(merged int, result *CompactionResult, err error) {
		if err != nil || merged != wantMerged {
			b.Fatalf("merged %d, want %d; error: %v", merged, wantMerged, err)
		}
		if !mergeOnly && (result == nil || result.CompactedMessages != compacted || result.KeptMessages != kept || result.Steps != 1 || result.MergeError != "") {
			b.Fatalf("unexpected compaction result: %+v", result)
		}
		if provider.calls != len(cuts) {
			b.Fatalf("provider calls = %d, want %d", provider.calls, len(cuts))
		}
		for i, cut := range cuts {
			req := provider.requests[i]
			if len(req) != cut+1 || !req[cut].Ephemeral {
				b.Fatalf("request %d has %d messages; want %d prefix messages and an ephemeral instruction", i, len(req), cut)
			}
			for j := range cut {
				if !sameSentMessage(req[j], previous[j]) {
					b.Fatalf("request %d differs from the previous send at prefix message %d", i, j)
				}
			}
		}
	}
	reset()
	check(measure(ag.newCompactionRow()))
	if !reflect.DeepEqual(st.Messages[:archived], rows[:archived]) {
		b.Fatal("compaction rewrote the archived prefix")
	}

	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		reset()
		var progress *compactionRow
		if mergeOnly {
			progress = ag.newCompactionRow()
		}
		b.StartTimer()
		merged, result, err := measure(progress)
		b.StopTimer()
		check(merged, result, err)
		b.StartTimer()
	}
	if !mergeOnly {
		b.ReportMetric(float64(cuts[0]), "fold-prefix-msgs")
	}
	if wantMerged > 0 {
		b.ReportMetric(float64(cuts[len(cuts)-1]), "merge-prefix-msgs")
	}
}
