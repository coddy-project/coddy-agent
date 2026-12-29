package agent

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheSparseInTurnInsertions(t *testing.T) {
	const prompt = "keep the opening request"
	root := session.NewInTurnCompactionSummaryMessage(prompt, strings.Repeat("a", 10500), "m")
	root.CompactionBlock = true
	block := session.NewCompactionBlockMessage(strings.Repeat("b", 10500), "m", true)
	middle := session.NewCompactionBlockMessage(strings.Repeat("c", 10500), "m", true)
	follow := userText("one more constraint")
	follow.FollowUp = true
	st := stateOf(t, fixtureTurn("archived", 3, 1, 100), []llm.Message{userText(prompt)}, steps("old", 3), []llm.Message{root, block, middle}, steps("recent", 2), []llm.Message{follow}, steps("last", 5))
	before := st.GetMessages()
	_, tail := session.LLMWindow(before)
	pcRecordTurnSend(st, "fake/model")
	provider := &compactCannedProvider{t: t, summary: "progress"}
	ag := compactTestAgent(t, st, config.Compaction{}, provider)
	ag.cfg.Models[0].MaxContextTokens = 30000
	res, err := ag.CompactSession(t.Context(), CompactOptions{InTurn: true})
	if err != nil || res.MergedSummaries != 2 || res.KeptSteps != 4 {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	after := st.GetMessages()
	cut := len(before) - 8 // Each of the four retained steps has one tool result.
	if len(after) != len(before)+2 || !after[tail].CompactionBlock || !after[tail].CompactionSummary || after[tail].CompactionKeepFirst || after[tail].CompactionParents != 2 || after[tail].CompactionDepth != 1 || !after[cut+1].CompactionBlock {
		t.Fatal("wrong merge or fold position")
	}
	if active := windowOf(st); len(active) == 0 || !reflect.DeepEqual(active[0], root) {
		t.Fatal("the in-turn anchor or its exact prompt changed")
	}
	original := slices.Delete(after, cut+1, cut+2)
	original = slices.Delete(original, tail, tail+1)
	if !reflect.DeepEqual(original, before) {
		t.Fatal("compaction changed an original row")
	}
}
