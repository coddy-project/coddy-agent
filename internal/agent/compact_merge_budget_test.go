package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// The first call writes the new block. Subsequent calls retell the old rows.
type mergeBudgetProvider struct {
	compactCannedProvider
	reply   llm.Response
	cancel  context.CancelFunc
	onMerge func()
}

func (p *mergeBudgetProvider) Complete(ctx context.Context, req []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	if len(p.requests) == 0 {
		return p.compactCannedProvider.Complete(ctx, req, tools)
	}
	if p.onMerge != nil {
		p.onMerge()
	}
	p.requests = append(p.requests, req)
	if p.cancel != nil {
		p.cancel()
	}
	return &p.reply, nil
}

func mergeBudgetSession(t *testing.T, cached bool, sizes ...int) (*Agent, *session.State, *mergeBudgetProvider) {
	t.Helper()
	var rows []llm.Message
	for i, n := range sizes {
		m := session.NewCompactionSummaryMessage("", "fake/model")
		if i > 0 {
			m = session.NewCompactionBlockMessage("", "fake/model", true)
		}
		m.Content += strings.Repeat(string(rune('a'+i)), 3*n-len(m.Content))
		rows = append(rows, m)
	}
	st := stateOf(t, rows, []llm.Message{userText("older"), {Role: llm.RoleAssistant, Content: "answer"}, userText("stay")})
	if cached {
		pcRecordTurnSend(st, "fake/model")
	}
	p := &mergeBudgetProvider{compactCannedProvider: compactCannedProvider{t: t, summary: "new block"}, reply: llm.Response{Content: "merged", StopReason: "end_turn"}}
	keep := 1
	ag := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep}, p)
	ag.cfg.Models[0].MaxContextTokens = 30000
	return ag, st, p
}

func TestPromptCacheMergeBudgetWithOversizedFirstRow(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%t", cached), func(t *testing.T) {
			ag, st, p := mergeBudgetSession(t, cached, 64719, 17314, 17805, 7607, 31670)
			ag.cfg.Models[0].MaxContextTokens = 258400
			p.summary = strings.Repeat("n", 11102*3-len(session.NewCompactionBlockMessage("", "", true).Content))
			preamble := len(session.NewCompactionSummaryMessage("", "").Content)
			p.reply.Content = strings.Repeat("s", 66985*3-preamble)
			before := windowOf(st)
			res, err := ag.CompactSession(t.Context(), CompactOptions{})
			if err != nil || res.MergedSummaries != 5 || len(p.requests) != 2 || chainTokens(st) != 78087 {
				t.Fatalf("err=%v calls=%d size=%d", err, len(p.requests), chainTokens(st))
			}
			req := p.requests[1]
			last := req[len(req)-1]
			target := 42636 - 11102 - session.EstimateContextTokens(session.NewCompactionSummaryMessage("", "").Content)
			if !strings.Contains(last.Content, fmt.Sprintf("%d estimated tokens", target)) {
				t.Errorf("merge instruction lacks the %d-token body target", target)
			}
			if cached {
				if len(req) != 7 || req[0].Content != pcTurnSystem || !last.Ephemeral {
					t.Fatal("lost cached merge shape")
				}
				for i, m := range before[:5] {
					if req[i+1].Content != m.Content {
						t.Fatalf("prefix changed at row %d", i)
					}
				}
			}
			if strings.Contains(transcriptText(p.requests[0]), "estimated tokens") {
				t.Fatal("merge target leaked into the ordinary fold")
			}
		})
	}
}

func TestMergePreservesRowsOnInvalidResult(t *testing.T) {
	for _, cached := range []bool{false, true} {
		for _, tc := range []struct {
			name, stop, body string
			cancel           bool
		}{
			{"growth", "end_turn", strings.Repeat("g", 34000), false},
			{"equal", "end_turn", strings.Repeat("e", 33000-len(session.NewCompactionSummaryMessage("", "").Content)), false},
			{"cut", "max_tokens", "partial", false},
			{"cancel", "end_turn", "late answer", true},
		} {
			t.Run(fmt.Sprintf("%s/cached=%t", tc.name, cached), func(t *testing.T) {
				ag, st, p := mergeBudgetSession(t, cached, 6000, 5000)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.cancel {
					p.cancel = cancel
				}
				p.reply = llm.Response{Content: tc.body, StopReason: tc.stop}
				before := windowOf(st)
				res, err := ag.CompactSession(ctx, CompactOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if res.MergedSummaries != 0 || res.MergeError == "" || len(p.requests) != 2 {
					t.Fatalf("merged=%d error=%q calls=%d", res.MergedSummaries, res.MergeError, len(p.requests))
				}
				after := windowOf(st)
				if summaryRowsOf(st) != 3 || after[0].Content != before[0].Content || after[1].Content != before[1].Content || !strings.HasSuffix(after[2].Content, p.summary) {
					t.Fatal("expected original rows plus the new block")
				}
			})
		}
	}
}

func TestMergeRejectsCutIntermediatePass(t *testing.T) {
	ag, st, p := mergeBudgetSession(t, false, 11000, 10000)
	p.reply = llm.Response{Content: "unfinished first pass", StopReason: "max_tokens"}
	res, err := ag.CompactSession(t.Context(), CompactOptions{})
	if err != nil || res.MergeError == "" || len(p.requests) != 2 || summaryRowsOf(st) != 3 {
		t.Fatalf("err=%v calls=%d rows=%d", err, len(p.requests), summaryRowsOf(st))
	}
}

func TestMergeBudgetWithNoRoomForBody(t *testing.T) {
	ag, st, p := mergeBudgetSession(t, false, 3000, 3000)
	p.summary = strings.Repeat("n", 5000*3)
	res, err := ag.CompactSession(t.Context(), CompactOptions{})
	if err != nil || res.MergedSummaries != 2 || len(p.requests) != 2 || chainTokens(st) >= 9900 {
		t.Fatalf("err=%v calls=%d size=%d", err, len(p.requests), chainTokens(st))
	}
	if !strings.Contains(transcriptText(p.requests[1]), "shortest useful") {
		t.Fatal("need a best-effort instruction when the untouched tail already exceeds the aim")
	}
}

func TestPromptCacheMergeBriefFitsPreviousAllowance(t *testing.T) {
	// The old merge brief was 473 ASCII bytes. A longer brief can force a
	// formerly cacheable prefix down the flattened path at the fit boundary.
	for _, target := range []int{0, 31510, int(^uint(0) >> 1)} {
		brief := withChainMergeInstructions("", target)
		if len(brief) > 473 || session.EstimateContextTokens(brief) > 158 {
			t.Errorf("merge brief grew to %d bytes for target %d", len(brief), target)
		}
	}
}

func TestMergeTargetExcludesCarriedPrompt(t *testing.T) {
	prompt := strings.Repeat("Запрос ", 200)
	first := session.NewInTurnCompactionSummaryMessage(prompt, strings.Repeat("x", 18000), "m")
	newest := chainBlock("latest", 500)
	msgs := []llm.Message{userText(prompt), first, chainBlock("next", 4000), newest}
	plan, ok := planChainMerge(msgs, 30000)
	fixed := session.NewInTurnCompactionSummaryMessage(prompt, "", "m")
	want := 4950 - session.EstimateContextTokens(newest.Content) - session.EstimateContextTokens(fixed.Content)
	if !ok || plan.target != want || plan.prompt != prompt {
		t.Fatalf("target=%d want %d, carried=%t", plan.target, want, plan.prompt == prompt)
	}
}

func TestCachedMergeProgressAndDiagnostics(t *testing.T) {
	ag, st, p := mergeBudgetSession(t, true, 6000, 5000)
	sender := &compactionUsageSender{}
	ag.server = sender
	var log strings.Builder
	ag.log = slog.New(slog.NewJSONHandler(&log, nil))
	p.reply.Content = "private merged response"
	p.onMerge = func() {
		for _, u := range sender.updates {
			event, ok := u.(acp.ToolCallStatusUpdate)
			if ok && event.Status == "in_progress" && len(event.Content) > 0 && event.Content[0].Content.Text == "merging earlier summaries" {
				return
			}
		}
		t.Fatal("cached merge started before the client saw the merge stage")
	}
	res, err := ag.CompactSession(t.Context(), CompactOptions{Instructions: "private instructions"})
	if err != nil || res.MergedSummaries != 2 {
		t.Fatalf("merge failed: %v", err)
	}
	tail := session.EstimateContextTokens(session.NewCompactionBlockMessage(p.summary, "", true).Content)
	for _, field := range []string{`"rows":2`, `"calls":1`, `"elapsedMs":`, `"targetBodyTokens":`, fmt.Sprintf(`"beforeTokens":%d`, 11000+tail), fmt.Sprintf(`"afterTokens":%d`, chainTokens(st))} {
		if !strings.Contains(log.String(), field) {
			t.Errorf("missing diagnostic %s", field)
		}
	}
	if strings.Contains(log.String(), "private") || strings.Contains(log.String(), p.summary) || strings.Contains(log.String(), strings.Repeat("a", 50)) {
		t.Fatal("merge log exposed transcript or instructions")
	}
}
