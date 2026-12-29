package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// chainBlock is a block of the chain whose summary is about tokens estimate
// tokens long and names itself.
func chainBlock(name string, tokens int) llm.Message {
	return session.NewCompactionBlockMessage(name+" "+strings.Repeat("x", tokens*3), "m", true)
}

func TestChainMergeCount(t *testing.T) {
	// A window of 30000 tokens: the chain may take 9900, a merge aims at 4950.
	const window = 30000
	b := func(name string) llm.Message { return chainBlock(name, 2000) }
	turn := func(n int) []llm.Message {
		return []llm.Message{userText(fmt.Sprintf("q%d", n)), {Role: llm.RoleAssistant, Content: "a"}}
	}
	cases := []struct {
		name  string
		msgs  []llm.Message
		wantK int
		ok    bool
	}{
		{
			name: "a chain within its share is left alone",
			msgs: concatMsgs(turn(1), []llm.Message{b("b1")}, turn(2), []llm.Message{b("b2")}, turn(3)),
		},
		{
			name: "an outgrown chain keeps the anchor and newest row",
			// Six rows exceed the share; only the four between the anchor and newest can be merged.
			msgs: concatMsgs(
				turn(1), []llm.Message{b("b1")}, turn(2), []llm.Message{b("b2")}, turn(3), []llm.Message{b("b3")},
				turn(4), []llm.Message{b("b4")}, turn(5), []llm.Message{b("b5")}, turn(6), []llm.Message{b("b6")}, turn(7)),
			wantK: 4, ok: true,
		},
		{
			name: "the rows of the turn in progress go last, when the earlier ones are not enough",
			// The turn's prompt was folded by an in-turn fold: q4 is before b4, so
			// b4..b6 are the turn's. The anchor and newest remain untouched.
			msgs: concatMsgs(
				turn(1), []llm.Message{b("b1")}, turn(2), []llm.Message{b("b2")}, turn(3), []llm.Message{b("b3")},
				[]llm.Message{userText("q4"), {Role: llm.RoleAssistant, Content: "step"}}, []llm.Message{b("b4")},
				[]llm.Message{{Role: llm.RoleAssistant, Content: "step"}}, []llm.Message{b("b5")},
				[]llm.Message{{Role: llm.RoleAssistant, Content: "step"}}, []llm.Message{b("b6")},
				[]llm.Message{{Role: llm.RoleAssistant, Content: "step"}}),
			wantK: 4, ok: true,
		},
		{
			name: "three oversized rows are not enough",
			msgs: []llm.Message{chainBlock("b1", 6000), chainBlock("b2", 6000), chainBlock("b3", 6000)},
		},
		{
			name: "one row that may go is no merge",
			msgs: concatMsgs(
				turn(1), []llm.Message{chainBlock("b1", 6000)},
				[]llm.Message{userText("q2"), {Role: llm.RoleAssistant, Content: "step"}}, []llm.Message{chainBlock("b2", 6000)},
				[]llm.Message{{Role: llm.RoleAssistant, Content: "step"}}),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, ok := planChainMerge(tc.msgs, window)
			k := len(plan.blocks)
			if ok && (plan.blocks[0] == 0 || !strings.Contains(tc.msgs[plan.blocks[0]].Content, "b2 ")) {
				t.Fatalf("merge did not start at B2: %v", plan.blocks)
			}
			if k != tc.wantK || ok != tc.ok {
				t.Fatalf("planChainMerge = %d, %v; want %d, %v", k, ok, tc.wantK, tc.ok)
			}
		})
	}
}

func TestChainMergeSelectsEarliestEqualDepthRun(t *testing.T) {
	block := func(name string, depth int) llm.Message {
		m := chainBlock(name, 3000)
		m.CompactionDepth = depth
		return m
	}
	for _, tc := range []struct {
		name   string
		depths []int
		want   []int
	}{
		{"first run wins over later run", []int{0, 1, 0, 0, 1, 1, 0}, []int{2, 3}},
		{"no adjacent equal depths defers", []int{0, 1, 0, 1, 0}, nil},
		{"newest cannot complete a pair", []int{0, 1, 0, 0}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msgs := make([]llm.Message, len(tc.depths))
			for i, d := range tc.depths {
				msgs[i] = block(fmt.Sprintf("b%d", i), d)
			}
			plan, ok := planChainMerge(msgs, 30000)
			if ok != (tc.want != nil) || len(plan.blocks) != len(tc.want) {
				t.Fatalf("plan=%v ok=%v, want %v", plan.blocks, ok, tc.want)
			}
			for i, idx := range tc.want {
				if plan.blocks[i] != idx {
					t.Fatalf("plan=%v, want %v", plan.blocks, tc.want)
				}
			}
		})
	}
}

// A compaction that leaves the chain over its share keeps the first row and
// merges the following rows: inserted after the last row it retells,
// with the rows after it and the new block untouched, and the transcript
// keeping every row it replaced.
func TestCompactSessionMergesAnOutgrownChain(t *testing.T) {
	var parts [][]llm.Message
	for i := 1; i <= 5; i++ {
		parts = append(parts,
			[]llm.Message{userText(fmt.Sprintf("question %d", i)), {Role: llm.RoleAssistant, Content: fmt.Sprintf("answer %d", i)}},
			[]llm.Message{chainBlock(fmt.Sprintf("B%d", i), 2000)})
	}
	parts = append(parts,
		[]llm.Message{userText("question 6"), {Role: llm.RoleAssistant, Content: "answer 6"}},
		[]llm.Message{userText("question 7"), {Role: llm.RoleAssistant, Content: "answer 7"}})
	st := stateOf(t, parts...)
	keep := 1
	provider := &compactCannedProvider{t: t, summary: "SUMMARY"}
	ag := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep}, provider)
	ag.cfg.Models[0].MaxContextTokens = 30000

	res, err := ag.CompactSession(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Five rows of ~2000 and the new one of a few tokens against a share of
	// 9900: the first row stays as the anchor, and the next four are merged.
	if res.MergedSummaries != 4 {
		t.Fatalf("merged %d rows, want 4", res.MergedSummaries)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("the summarizer was called %d times, want the fold and the merge", len(provider.requests))
	}
	merge := provider.requests[1][1].Content
	for i := 1; i <= 5; i++ {
		if in, want := strings.Contains(merge, fmt.Sprintf("B%d ", i)), i >= 2; in != want {
			t.Fatalf("row B%d in the merge request = %v, want %v", i, in, want)
		}
	}

	window := windowOf(st)
	if !strings.Contains(window[0].Content, "B1 ") {
		t.Fatalf("anchor changed: %q", firstChars(window[0].Content, 120))
	}
	if !window[1].CompactionSummary || !window[1].CompactionBlock || window[1].CompactionKeepFirst || window[1].CompactionDepth != 1 {
		t.Fatalf("wrong merged row: %+v", window[1])
	}
	if !window[2].CompactionBlock || !strings.HasSuffix(window[2].Content, "SUMMARY") {
		t.Fatalf("the newest block is not after the merge: %+v", window[2])
	}
	if got := summaryRowsOf(st); got != 7 {
		t.Fatalf("the transcript holds %d summary rows, want the 5 before, the new block and the merge", got)
	}
	// The merged row sits right after B5 in the transcript.
	msgs := st.GetMessages()
	for i, m := range msgs {
		if m.CompactionParents > 0 {
			if !m.CompactionBlock || m.CompactionKeepFirst || m.CompactionParents != 4 || m.CompactionDepth != 1 {
				t.Fatalf("wrong raw merge metadata: %+v", m)
			}
			if !strings.Contains(msgs[i-1].Content, "B5 ") {
				t.Fatalf("the merged row follows %q, want B5", firstChars(msgs[i-1].Content, 60))
			}
		}
	}

	// The merge left room: the next compaction adds a block and merges nothing,
	// so the rows before it stay the bytes the provider cached.
	before := windowOf(st)[:3]
	st.AddMessage(userText("question 8"))
	st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "answer 8"})
	res, err = ag.CompactSession(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.MergedSummaries != 0 {
		t.Fatalf("the compaction after a merge merged %d rows again", res.MergedSummaries)
	}
	after := windowOf(st)
	for i := range before {
		if after[i].Content != before[i].Content {
			t.Fatalf("row %d changed after a compaction with no merge", i)
		}
	}
}

// A merge the summarizer fails leaves the compaction done: the new block is in,
// the chain is as it was, and the failure is the merge's alone.
func TestCompactSessionKeepsTheBlockWhenTheMergeFails(t *testing.T) {
	var parts [][]llm.Message
	for i := 1; i <= 5; i++ {
		parts = append(parts,
			[]llm.Message{userText(fmt.Sprintf("question %d", i)), {Role: llm.RoleAssistant, Content: "a"}},
			[]llm.Message{chainBlock(fmt.Sprintf("B%d", i), 2000)})
	}
	parts = append(parts,
		[]llm.Message{userText("question 6"), {Role: llm.RoleAssistant, Content: "a"}},
		[]llm.Message{userText("question 7"), {Role: llm.RoleAssistant, Content: "a"}})
	st := stateOf(t, parts...)
	keep := 1
	provider := &failSecondProvider{compactCannedProvider: compactCannedProvider{t: t, summary: "SUMMARY"}}
	ag := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep}, provider)
	ag.cfg.Models[0].MaxContextTokens = 30000

	res, err := ag.CompactSession(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("the compaction failed with its merge: %v", err)
	}
	if res.MergedSummaries != 0 || res.MergeError == "" {
		t.Fatalf("result = %+v, want no rows merged and the merge's failure reported", res)
	}
	if got := summaryRowsOf(st); got != 6 {
		t.Fatalf("the transcript holds %d summary rows, want the 5 before and the new block", got)
	}
}

// failSecondProvider answers the first summarization call and refuses the rest.
type failSecondProvider struct {
	compactCannedProvider
}

func (p *failSecondProvider) Complete(ctx context.Context, messages []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	if len(p.requests) >= 1 {
		p.requests = append(p.requests, messages)
		return nil, fmt.Errorf("503 Service Unavailable")
	}
	return p.compactCannedProvider.Complete(ctx, messages, tools)
}

// chainTokens is what the summary rows of the window take, in estimate tokens.
func chainTokens(st *session.State) int {
	n := 0
	for _, m := range windowOf(st) {
		if m.CompactionSummary {
			n += session.EstimateContextTokens(m.Content)
		}
	}
	return n
}

// One long turn folded again and again keeps its chain within its share of the
// window. Its own folds are all it has to merge, so they are merged too, into a
// chain whose anchor keeps the turn's prompt in front: the model still reads the prompt
// exactly once, and the turn can go on folding on a small window (#490).
func TestALongTurnFoldedManyTimesKeepsItsChainWithinItsShare(t *testing.T) {
	const prompt = "UNIQUE-REQUEST-TEXT: audit every module and report."
	const window = 30000
	st := inTurnSession(t, prompt, 6)
	provider := &compactCannedProvider{t: t, summary: "WORK " + strings.Repeat("x", 1500*3)}
	ag := compactTestAgent(t, st, config.Compaction{}, provider)
	ag.cfg.Models[0].MaxContextTokens = window
	share := window * compactionChainSharePercent / 100

	merged := 0
	for fold := 1; fold <= 20; fold++ {
		if fold > 1 {
			for _, m := range steps(fmt.Sprintf("f%d_", fold), 6) {
				st.AddMessage(m)
			}
		}
		res, err := ag.CompactSession(context.Background(), CompactOptions{InTurn: true})
		if err != nil {
			t.Fatalf("fold %d: %v", fold, err)
		}
		merged += res.MergedSummaries
		if got := chainTokens(st); got > share {
			t.Fatalf("fold %d: the chain takes %d tokens, over its share of %d", fold, got, share)
		}
		window := windowOf(st)
		if got := strings.Count(transcriptText(window), prompt); got != 1 {
			t.Fatalf("fold %d: the window holds the prompt %d times, want once", fold, got)
		}
		if !strings.HasPrefix(window[0].Content, prompt+"\n\n") {
			t.Fatalf("fold %d: the window does not open with the prompt: %q", fold, firstChars(window[0].Content, 120))
		}
		if issues := session.ValidateToolPairing(window); len(issues) > 0 {
			t.Fatalf("fold %d: malformed tool-call history: %v", fold, issues)
		}
	}
	if merged == 0 {
		t.Fatal("twenty folds of one turn never merged its rows")
	}
}

// A summarizer with a smaller window than the session's (compaction.model)
// reads the earlier summaries within its own budget: the oldest of them are
// left out of its request before any pass is refused, and the compaction goes
// through the configured summarizer.
func TestEarlierSummariesFitASmallerSummarizer(t *testing.T) {
	var parts [][]llm.Message
	for i := 1; i <= 3; i++ {
		parts = append(parts,
			[]llm.Message{userText(fmt.Sprintf("question %d", i)), {Role: llm.RoleAssistant, Content: "answer"}},
			[]llm.Message{chainBlock(fmt.Sprintf("B%d", i), 3000)})
	}
	parts = append(parts, fixtureTurn("question 4", 40, 1, 1500), []llm.Message{userText("question 5"), {Role: llm.RoleAssistant, Content: "answer"}})
	st := stateOf(t, parts...)
	keep := 1
	const small = 8000
	provider := &compactShrinkingProvider{t: t, limit: small * 3, summary: "SUMMARY"}
	ag := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep, Model: "fake/small"}, provider)
	ag.cfg.Models[0].MaxContextTokens = 128000
	ag.cfg.Models = append(ag.cfg.Models, config.ModelEntry{Model: "fake/small", MaxTokens: 100, MaxContextTokens: small})

	res, err := ag.CompactSession(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("the compaction failed: %v", err)
	}
	if provider.refusals > 0 || res.Model != "fake/small" {
		t.Fatalf("%d request(s) did not fit the summarizer's window; summarized by %s", provider.refusals, res.Model)
	}
	if !strings.Contains(transcriptText(provider.requests[0]), "B3 ") {
		t.Fatal("the newest earlier summary is not in the request")
	}
}

// A session that moved to a model with a smaller window carries a chain written
// for the larger one, larger than the new window by itself. The compaction still
// goes through, and the merge after it brings the chain back within its share
// of the window the session works with now.
func TestAChainLargerThanANewWindowIsMergedAfterTheCompaction(t *testing.T) {
	var parts [][]llm.Message
	for i := 1; i <= 12; i++ {
		parts = append(parts,
			[]llm.Message{userText(fmt.Sprintf("question %d", i)), {Role: llm.RoleAssistant, Content: "answer"}},
			[]llm.Message{chainBlock(fmt.Sprintf("B%d", i), 3000)})
	}
	parts = append(parts,
		[]llm.Message{userText("question 13"), {Role: llm.RoleAssistant, Content: "answer"}},
		[]llm.Message{userText("question 14"), {Role: llm.RoleAssistant, Content: "answer"}})
	st := stateOf(t, parts...)
	keep := 1
	const window = 32000
	provider := &compactShrinkingProvider{t: t, limit: window * 3, summary: "SUMMARY"}
	ag := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep}, provider)
	ag.cfg.Models[0].MaxContextTokens = window

	res, err := ag.CompactSession(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("the compaction failed: %v", err)
	}
	if provider.refusals > 0 {
		t.Fatalf("%d request(s) did not fit the summarizer's window", provider.refusals)
	}
	if res.MergedSummaries == 0 || res.MergeError != "" {
		t.Fatalf("result = %+v, want the chain merged", res)
	}
	if got, share := chainTokens(st), window*compactionChainSharePercent/100; got > share {
		t.Fatalf("the chain takes %d tokens after the merge, over its share of %d", got, share)
	}
}

// Every accepted merge shortens the chain even when the equal-depth run cannot
// bring the whole chain down to the aim in one step. The request asks the
// summarizer for no more than the longest input summary.
func TestAMergeLeavesRoomForTheNextBlocks(t *testing.T) {
	st := seededCompactState(t, 2)
	keep := 1
	provider := &compactCannedProvider{t: t, summary: "S " + strings.Repeat("x", 1000*3)}
	ag := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep}, provider)
	const window = 30000
	ag.cfg.Models[0].MaxContextTokens = window
	aim := window * compactionChainSharePercent / 100 * compactionChainAimPercent / 100

	var merges []int
	belowAim := false
	for i := 1; i <= 25; i++ {
		before := chainTokens(st)
		res, err := ag.CompactSession(context.Background(), CompactOptions{})
		if err != nil {
			t.Fatalf("compaction %d: %v", i, err)
		}
		if res.MergedSummaries > 0 {
			added := session.EstimateContextTokens(session.NewCompactionBlockMessage(provider.summary, "", true).Content)
			if got := chainTokens(st); got >= before+added {
				t.Fatalf("compaction %d did not shorten the chain: got %d, before merge %d", i, got, before+added)
			}
			belowAim = belowAim || chainTokens(st) <= aim
			merges = append(merges, i)
			if req := transcriptText(provider.requests[len(provider.requests)-1]); !strings.Contains(req, "no longer than the longest") {
				t.Fatalf("the merge request does not bound the merged row:\n%s", firstChars(req, 400))
			}
		}
		st.AddMessage(userText(fmt.Sprintf("question %d", i+2)))
		st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "answer"})
	}
	if len(merges) < 2 {
		t.Fatalf("merges at compactions %v, want the chain merged more than once over 25 compactions", merges)
	}
	if !belowAim {
		t.Fatalf("no merge reached the chain aim of %d", aim)
	}
}

// The anchor carries the turn's prompt unchanged and its full size is charged
// to the merge budget, so a long prompt still leaves the chain within the aim.
func TestAMergeOfTheTurnsRowsCountsItsPrompt(t *testing.T) {
	prompt := "AUDIT-REQUEST " + strings.Repeat("p", 2500*3)
	first := session.NewInTurnCompactionSummaryMessage(prompt, "first steps "+strings.Repeat("s", 100*3), "m")
	first.CompactionBlock = true
	parts := [][]llm.Message{{userText(prompt)}, steps("a", 1), {first}}
	for i := 2; i <= 14; i++ {
		parts = append(parts, steps(fmt.Sprintf("b%d_", i), 1), []llm.Message{chainBlock(fmt.Sprintf("B%d", i), 600)})
	}
	parts = append(parts, steps("c", 1), []llm.Message{chainBlock("NEW", 100)})
	st := stateOf(t, parts...)
	// The summarizer writes the merged summary as long as the longest row it
	// retells, the most it is asked for.
	provider := &compactCannedProvider{t: t, summary: "MERGED " + strings.Repeat("m", 600*3)}
	ag := compactTestAgent(t, st, config.Compaction{}, provider)
	const window = 30000
	ag.cfg.Models[0].MaxContextTokens = window
	chain, err := ag.compactionChain("", "")
	if err != nil {
		t.Fatal(err)
	}

	k, err := ag.mergeChain(context.Background(), chain, "", "", nil)
	if err != nil || k == 0 {
		t.Fatalf("merge = %d, %v; want a merge", k, err)
	}
	if aim := window * compactionChainSharePercent / 100 * compactionChainAimPercent / 100; chainTokens(st) > aim {
		t.Fatalf("the merge of %d rows left the chain at %d tokens, over the aim of %d", k, chainTokens(st), aim)
	}
	if got := strings.Count(transcriptText(windowOf(st)), "AUDIT-REQUEST"); got != 1 {
		t.Fatalf("the window holds the prompt %d times, want once", got)
	}
}

func TestMergeKeepsAnchorAndNewestOfFour(t *testing.T) {
	rows := []llm.Message{chainBlock("B1", 4000), chainBlock("B2", 4000), chainBlock("B3", 4000), chainBlock("B4", 1000)}
	st := stateOf(t, rows)
	provider := &compactCannedProvider{t: t, summary: "M23"}
	ag := compactTestAgent(t, st, config.Compaction{}, provider)
	ag.cfg.Models[0].MaxContextTokens = 30000
	chain, err := ag.compactionChain("", "")
	if err != nil {
		t.Fatal(err)
	}
	k, err := ag.mergeChain(t.Context(), chain, "", "", nil)
	if err != nil || k != 2 {
		t.Fatalf("merge = %d, %v; want two rows", k, err)
	}
	window := windowOf(st)
	if len(window) != 3 || window[0].Content != rows[0].Content || window[2].Content != rows[3].Content || window[1].CompactionKeepFirst || !window[1].CompactionBlock || window[1].CompactionDepth != 1 || !strings.HasSuffix(window[1].Content, "M23") {
		t.Fatalf("unexpected active chain of %d rows", len(window))
	}
	if raw := st.GetMessages(); raw[3].CompactionParents != 2 || raw[3].CompactionDepth != 1 {
		t.Fatalf("wrong raw merge metadata: %+v", raw[3])
	}
}
