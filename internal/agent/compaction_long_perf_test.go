package agent

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// Model the cumulative input of a long text session, not a billion-token
// window. Main requests grow incrementally in memory. Only the compactions
// run through the agent; no disk persistence, tokenization API or network.
func BenchmarkCompactionLongSession(b *testing.B) {
	var stats longSessionStats
	for i := 0; i < b.N; i++ {
		benchmarkLongSession(b, &stats)
	}
	percentile := func(ds []time.Duration, p int) float64 {
		slices.Sort(ds)
		return float64(ds[len(ds)*p/100]) / 1e6
	}
	b.ReportMetric(percentile(stats.early, 50), "early-ms/fold")
	b.ReportMetric(percentile(stats.late, 50), "late-ms/fold")
	b.ReportMetric(percentile(stats.all, 95), "p95-ms/fold")
	report := func(total int64, name string) { b.ReportMetric(float64(total)/float64(b.N), name) }
	report(stats.turns, "turns")
	report(stats.total, "main-input-tokens")
	report(int64(len(stats.all)), "folds")
	report(stats.merges, "merges")
	report(stats.fresh, "fresh-summary-input")
	report(stats.shared, "matched-summary-input")
}

type longSessionStats struct {
	early, late, all                    []time.Duration
	turns, total, merges, fresh, shared int64
}

type longSessionProvider struct {
	compactCannedProvider
	b                    *testing.B
	main                 []llm.Message
	tools                []llm.ToolDefinition
	calls, fresh, shared int
}

func (p *longSessionProvider) Complete(_ context.Context, req []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	last := len(req) - 1
	if last < 2 || last > len(p.main) || !req[last].Ephemeral || !reflect.DeepEqual(tools, p.tools) {
		p.b.Fatalf("request %d lost the cached shape", p.calls)
	}
	for i, m := range req[:last] {
		if !sameSentMessage(m, p.main[i]) {
			p.b.Fatalf("request %d diverged at message %d", p.calls, i)
		}
		p.shared += session.EstimateContextTokens(m.Content)
	}
	p.fresh += session.EstimateContextTokens(req[last].Content)
	p.calls++
	return &llm.Response{Content: fmt.Sprintf("Summary %d: %s", p.calls, strings.Repeat("s", 36000)), StopReason: "end_turn"}, nil
}

func benchmarkLongSession(b *testing.B, stats *longSessionStats) {
	const model = "fake/model"
	const window = 272000
	st := &session.State{ID: "sess_long_bench", CWD: b.TempDir(), Mode: session.ModeAgent}
	cfg := &config.Config{Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}}, Models: []config.ModelEntry{{Model: model, MaxContextTokens: window}}, Agent: config.Agent{Model: model}}
	ag := NewAgent(cfg, st, resumePermissionSender{}, slog.New(slog.DiscardHandler))
	pcRecordTurnSend(st, model)
	send, _ := st.TurnSend()
	p := &longSessionProvider{b: b, tools: send.Tools, main: []llm.Message{send.System}}
	ag.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return p, nil }
	size := session.EstimateContextTokens(send.System.Content)
	var total int64
	var times []time.Duration
	turns, merges := 0, 0
	add := func(m llm.Message) {
		st.AddMessage(m)
		p.main = append(p.main, m)
		size += session.EstimateContextTokens(m.Content)
	}
	for total < 1_500_000_000 {
		turns++
		add(userText(fmt.Sprintf("Question %d", turns)))
		total += int64(size)
		add(llm.Message{Role: llm.RoleAssistant, Content: fmt.Sprintf("Answer %d %s", turns, strings.Repeat("a", 3000))})
		if size < window*95/100 {
			continue
		}
		// The main request ends before the answer; the kept tail includes it.
		p.main = p.main[:len(p.main)-1]
		pcRecordTurnSend(st, model)
		ag.noteAcceptedChainPrefix(p.main)
		start := time.Now()
		res, err := ag.CompactSession(b.Context(), CompactOptions{})
		times = append(times, time.Since(start))
		if err != nil || res.MergeError != "" {
			b.Fatalf("turn %d: %v %+v", turns, err, res)
		}
		if res.MergedSummaries > 0 {
			merges++
		}
		p.main = append([]llm.Message{send.System}, windowOf(st)...)
		size = 0
		for _, m := range p.main {
			size += session.EstimateContextTokens(m.Content)
		}
	}
	if merges < 2 || p.calls != len(times)+merges {
		b.Fatalf("folds=%d merges=%d calls=%d", len(times), merges, p.calls)
	}
	n := len(times) / 3
	stats.early = append(stats.early, times[:n]...)
	stats.late = append(stats.late, times[len(times)-n:]...)
	stats.all = append(stats.all, times...)
	stats.turns += int64(turns)
	stats.total += total
	stats.merges += int64(merges)
	stats.fresh += int64(p.fresh)
	stats.shared += int64(p.shared)
}
