package agent

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type adaptiveMergeProvider struct {
	compactCannedProvider
	deadlines []time.Time
	answer    func(attempt int) *llm.Response
}

func (p *adaptiveMergeProvider) Complete(ctx context.Context, req []llm.Message, _ []llm.ToolDefinition) (*llm.Response, error) {
	p.requests = append(p.requests, req)
	d, _ := ctx.Deadline()
	p.deadlines = append(p.deadlines, d)
	return p.answer(len(p.requests)), nil
}

func (p *adaptiveMergeProvider) reset() {
	p.requests = nil
	p.deadlines = nil
}

func TestPromptCacheAdaptiveMergeStages(t *testing.T) {
	for _, reason := range []string{"max_tokens", "non_shrinking"} {
		t.Run(reason, func(t *testing.T) {
			ag, st, _ := mergeBudgetSession(t, true, 1000, 6000, 6000, 6000, 6000)
			before := st.GetMessages()
			// The active summary indices do not match their transcript positions.
			st.ReplaceMessagesWithoutPersist(slices.Insert(before, 1, userText("archived gap")))
			addMergeStageBlock(st)
			before = st.GetMessages()
			oldWindow := windowOf(st)
			p := &adaptiveMergeProvider{answer: func(attempt int) *llm.Response {
				if attempt == 1 {
					if reason == "max_tokens" {
						return &llm.Response{Content: "partial", StopReason: reason}
					}
					return &llm.Response{Content: strings.Repeat("would grow", 8000)}
				}
				return &llm.Response{Content: "accepted first merge"}
			}}
			install := func(a *Agent) []compactionCandidate {
				a.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return p, nil }
				return []compactionCandidate{{modelID: "fake/model", provider: p}}
			}
			n, err := ag.mergeChain(t.Context(), install(ag), "", "", nil)
			if err != nil || n != 2 || len(p.requests) != 2 || len(p.requests[0]) != 7 || len(p.requests[1]) != 5 {
				t.Fatalf("first stage: merged=%d err=%v requests=%d", n, err, len(p.requests))
			}
			if p.deadlines[0].IsZero() || !p.deadlines[0].Equal(p.deadlines[1]) {
				t.Fatalf("attempts did not share deadline: %v", p.deadlines)
			}
			after := st.GetMessages()
			const insertAt = 4
			if len(after) != len(before)+1 || !reflect.DeepEqual(after[:insertAt], before[:insertAt]) ||
				!reflect.DeepEqual(after[insertAt+1:], before[insertAt:]) || !strings.HasSuffix(after[insertAt].Content, "accepted first merge") {
				t.Fatal("accepted replacement was not inserted at the absolute position after its covered prefix")
			}
			if m := after[insertAt]; !m.CompactionBlock || m.CompactionKeepFirst || m.CompactionParents != 2 || m.CompactionDepth != 1 {
				t.Fatalf("first replacement metadata: %+v", m)
			}

			// The next stage may use another Agent on the same live session.
			ag = compactTestAgent(t, st, ag.cfg.Compaction, p)
			ag.cfg.Models[0].MaxContextTokens = 30000
			chain := install(ag)
			// Neither an old accepted request nor an auxiliary response can prove
			// a prefix that contains the replacement just inserted above.
			ag.noteAcceptedChainPrefix(oldWindow)
			p.reset()
			p.answer = func(int) *llm.Response { return &llm.Response{Content: "accepted second merge"} }
			addMergeStageBlock(st)
			n, err = ag.mergeChain(t.Context(), chain, "", "", nil)
			if err != nil || n != 2 || len(p.requests) != 1 || p.requests[0][0].Content == pcTurnSystem ||
				strings.Contains(transcriptText(p.requests[0]), oldWindow[0].Content) {
				t.Fatalf("stale-prefix stage: merged=%d err=%v requests=%d", n, err, len(p.requests))
			}
			if text := transcriptText(p.requests[0]); strings.Contains(text, "accepted first merge") ||
				!strings.Contains(text, strings.Repeat("d", 100)) || !strings.Contains(text, strings.Repeat("e", 100)) ||
				strings.Contains(text, strings.Repeat("n", 100)) {
				t.Fatal("flattened merge did not isolate the remaining depth-zero siblings")
			}

			p.reset()
			p.answer = func(int) *llm.Response { return &llm.Response{Content: "accepted third merge"} }
			fresh := windowOf(st)
			pcRecordTurnSend(st, "fake/model")
			ag.noteAcceptedChainPrefix(fresh)
			addMergeStageBlock(st)
			n, err = ag.mergeChain(t.Context(), chain, "", "", nil)
			if err != nil || n != 2 || len(p.requests) != 1 || len(p.requests[0]) != 5 ||
				p.requests[0][0].Content != pcTurnSystem || !reflect.DeepEqual(p.requests[0][1:4], fresh[:3]) || !p.requests[0][4].Ephemeral {
				t.Fatalf("fresh-prefix stage: merged=%d err=%v requests=%d", n, err, len(p.requests))
			}
			raw := st.GetMessages()
			found := false
			for _, m := range raw {
				if strings.HasSuffix(m.Content, "accepted third merge") {
					found = true
					if !m.CompactionBlock || m.CompactionKeepFirst || m.CompactionParents != 2 || m.CompactionDepth != 2 {
						t.Fatalf("third replacement metadata: %+v", m)
					}
				}
			}
			if !found {
				t.Fatal("third replacement missing from raw transcript")
			}
			visible := windowOf(st)
			if !reflect.DeepEqual(visible[0], oldWindow[0]) || !strings.HasSuffix(visible[1].Content, "accepted third merge") ||
				strings.Contains(transcriptText(visible), "accepted second merge") || strings.Contains(transcriptText(visible), "accepted first merge") {
				t.Fatal("repeated suffix replacement changed the anchor or exposed an obsolete summary")
			}
		})
	}
}

func addMergeStageBlock(st *session.State) {
	st.AddMessage(session.NewCompactionBlockMessage(strings.Repeat("n", 18000), "fake/model", true))
}

func TestAdaptiveMergeCooldownRecovers(t *testing.T) {
	ag, st, _ := mergeBudgetSession(t, true, 1000, 6000, 6000, 6000, 6000)
	p := &adaptiveMergeProvider{answer: func(int) *llm.Response {
		return &llm.Response{Content: "partial", StopReason: "max_tokens"}
	}}
	ag.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return p, nil }
	chain := []compactionCandidate{{modelID: "fake/model", provider: p}}
	for i, calls := range []int{2, 0, 1, 0, 0, 1, 0, 0, 0, 0, 1} {
		addMergeStageBlock(st)
		pcRecordTurnSend(st, "fake/model")
		before := st.GetMessages()
		p.reset()
		if i == 10 {
			p.answer = func(int) *llm.Response { return &llm.Response{Content: "recovered"} }
		}
		n, err := ag.mergeChain(t.Context(), chain, "", "", nil)
		if len(p.requests) != calls {
			t.Fatalf("stage %d: calls=%d, want %d", i, len(p.requests), calls)
		}
		if i == 10 {
			if err != nil || n != 2 || !strings.HasSuffix(windowOf(st)[1].Content, "recovered") {
				t.Fatalf("stage %d failed to recover: merged=%d err=%v", i, n, err)
			}
		} else if n != 0 || (err != nil) != (calls > 0) || !reflect.DeepEqual(before, st.GetMessages()) {
			t.Fatalf("stage %d: merged=%d err=%v or mutated archive", i, n, err)
		}
	}
}

func TestAdaptiveMergeCapsAttempts(t *testing.T) {
	sizes := make([]int, 29)
	for i := range sizes {
		sizes[i] = 600
	}
	ag, st, _ := mergeBudgetSession(t, true, sizes...)
	addMergeStageBlock(st)
	p := &adaptiveMergeProvider{answer: func(attempt int) *llm.Response {
		if attempt < mergeAttempts {
			return &llm.Response{Content: "partial", StopReason: "max_tokens"}
		}
		return &llm.Response{Content: "merged pair"}
	}}
	ag.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return p, nil }
	n, err := ag.mergeChain(t.Context(), []compactionCandidate{{modelID: "fake/model", provider: p}}, "", "", nil)
	var prefixes []int
	for _, req := range p.requests {
		prefixes = append(prefixes, len(req)-3)
	}
	if err != nil || n != 2 || !slices.Equal(prefixes, []int{28, 14, 7, 2}) {
		t.Fatalf("merged=%d err=%v prefixes=%v", n, err, prefixes)
	}
}

func TestAdaptiveMergeKeepsPromptOutsideRetriedPrefix(t *testing.T) {
	ag, st, _ := mergeBudgetSession(t, false, 1000, 6000, 6000, 6000, 6000)
	const prompt = "opening prompt kept verbatim"
	rows := st.GetMessages()[:5]
	owner := session.NewInTurnCompactionSummaryMessage(prompt, strings.Repeat("q", 18000), "fake/model")
	owner.CompactionBlock = true
	rows[3] = owner
	st.ReplaceMessagesWithoutPersist(slices.Insert(rows, 3, userText(prompt)))
	addMergeStageBlock(st)
	p := &adaptiveMergeProvider{answer: func(attempt int) *llm.Response {
		if attempt == 1 {
			return &llm.Response{Content: "partial", StopReason: "max_tokens"}
		}
		return &llm.Response{Content: "merged earlier rows"}
	}}
	n, err := ag.mergeChain(t.Context(), []compactionCandidate{{modelID: "fake/model", provider: p}}, "", "", nil)
	if err != nil || n != 2 || len(p.requests) != 2 {
		t.Fatalf("merged=%d err=%v requests=%d", n, err, len(p.requests))
	}
	visible := windowOf(st)
	if strings.Contains(transcriptText(p.requests[0]), prompt) || strings.Contains(transcriptText(p.requests[1]), prompt) ||
		visible[2].Content != owner.Content || strings.Count(transcriptText(visible), prompt) != 1 {
		t.Fatal("retry exposed or displaced the verbatim prompt from its surviving block")
	}
}
