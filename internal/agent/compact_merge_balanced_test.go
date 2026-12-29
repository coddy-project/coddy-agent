package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestBalancedMergeDepth(t *testing.T) {
	// Keep the chain above the trigger throughout, even for the first pair.
	anchor := session.NewCompactionSummaryMessage("anchor", "test")
	tail := session.NewCompactionBlockMessage("tail", "test", true)
	rows := []llm.Message{anchor, tail}
	var leaves []string
	for i := range 51 {
		leaf := session.NewCompactionBlockMessage(fmt.Sprint(i), "test", true)
		leaves = append(leaves, leaf.Content)
		rows = slices.Insert(rows, len(rows)-1, leaf)
		for {
			p, ok := planChainMerge(rows, 1)
			if !ok {
				break
			}
			indexes, _ := session.LLMWindow(rows)
			if len(p.blocks) != 2 || !slices.Equal(p.blocks, indexes[p.start:p.start+2]) || p.start < 1 || p.start+2 >= len(indexes) {
				t.Fatalf("invalid group %+v", p)
			}
			left, right := rows[p.blocks[0]], rows[p.blocks[1]]
			if left.CompactionDepth != right.CompactionDepth || p.depth != left.CompactionDepth+1 {
				t.Fatalf("unbalanced subtree at %d: %+v", i, p)
			}
			row := p.row("", "test")
			row.Content = left.Content + right.Content
			rows = slices.Insert(rows, p.blocks[1]+1, row)
		}
		active := session.MessagesForLLM(rows)
		var joined strings.Builder
		for _, row := range active[1 : len(active)-1] {
			joined.WriteString(row.Content)
		}
		if joined.String() != strings.Join(leaves, "") || active[0].Content != anchor.Content || active[len(active)-1].Content != tail.Content {
			t.Fatalf("missing, reordered or repeated leaves at %d", i)
		}
	}
	var depths []int
	for _, m := range session.MessagesForLLM(rows) {
		depths = append(depths, m.CompactionDepth)
	}
	if !slices.Equal(depths, []int{0, 5, 4, 1, 0, 0}) || len(rows) != 100 {
		t.Fatalf("depths %v, archive %d", depths, len(rows))
	}
}

func TestBalancedMergeWaitsForPeer(t *testing.T) {
	rows := make([]llm.Message, 5)
	for i, d := range []int{2, 2, 1, 0, 0} {
		rows[i] = session.NewCompactionBlockMessage("summary", "model", true)
		rows[i].CompactionDepth = d
	}
	if _, ok := planChainMerge(rows, 1); ok {
		t.Fatal("merged unequal depths or a protected boundary")
	}
}

func TestBalancedMergeStopsInsideRun(t *testing.T) {
	_, st, _ := mergeBudgetSession(t, false, 100, 1800, 1800, 1800, 1800, 1800, 1800, 100)
	p, ok := planChainMerge(st.GetMessages(), 30000)
	if !ok || !slices.Equal(p.blocks, []int{1, 2, 3, 4, 5}) || p.rest != 2000 || p.aim != 4950 {
		t.Fatalf("expected five of six peers, got %+v", p)
	}
}

func TestBalancedMergeOneParentPerFold(t *testing.T) {
	ag, st, provider := mergeBudgetSession(t, true, 100, 1800, 1800, 1800, 1800, 1800, 1800)
	provider.summary = strings.Repeat("n", 5400)
	provider.reply.Content = strings.Repeat("p", 4500)
	for i := range 24 {
		before := summaryRowsOf(st)
		provider.requests = nil
		pcRecordTurnSend(st, "fake/model")
		ag.noteAcceptedChainPrefix(windowOf(st))
		res, err := ag.CompactSession(t.Context(), CompactOptions{})
		if err != nil || res.MergeError != "" {
			t.Fatalf("fold %d: %+v %v", i, res, err)
		}
		added := summaryRowsOf(st) - before
		if added != 1 && added != 2 || (added == 2) != (res.MergedSummaries > 0) || i == 0 && added != 2 {
			t.Fatalf("fold %d: added %d rows, merged %d", i, added, res.MergedSummaries)
		}
		st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "done"})
		st.AddMessage(userText(fmt.Sprintf("next %d", i)))
	}
}

func TestBalancedMergeOutcome(t *testing.T) {
	if got := compactionOutcomeText(&CompactionResult{MergedSummaries: 2}); !strings.Contains(got, "2 adjacent summaries were merged") {
		t.Errorf("unexpected merge outcome: %s", got)
	}
	if got := compactionOutcomeText(&CompactionResult{MergeError: "timeout"}); !strings.Contains(got, "selected summaries") || !strings.HasSuffix(got, "timeout") {
		t.Errorf("unexpected merge failure: %s", got)
	}
}
