package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func measuredReads(t *testing.T, n int) (*Agent, []llm.Message) {
	t.Helper()
	st := seededCompactState(t, 0)
	ag := compactTestAgent(t, st, config.Compaction{}, &compactCannedProvider{t: t})
	ag.cfg.Models[0].MaxContextTokens = 10000
	msgs := []llm.Message{{Role: llm.RoleSystem, Content: "Review the archive."}}
	for i := 0; i < n; i++ {
		msgs = appendMeasuredRead(msgs, i)
	}
	at := ag.evictionEstimate(msgs)
	ag.setContextBreakdown(&session.ContextBreakdown{Conversation: at}, false)
	tr := llmTransport{model: "fake/model", evictionWindow: 10000}
	projected, aged := ag.codexProjection(t.Context(), nil, tr, msgs, 0)
	ag.noteTurnSend(tr, projected, nil, "agent", session.AuxiliaryProvenance{}, aged)
	ag.recordProviderInputTokens(6185, at)
	return ag, msgs
}

func appendMeasuredRead(msgs []llm.Message, i int) []llm.Message {
	id := fmt.Sprintf("r%d", i)
	call := asstRead(id, id, 0, 0, false)
	if i == 1 {
		call = asstGrep(id, "archive", "src", false)
	}
	return append(msgs, llm.Message{Role: llm.RoleUser, Content: strings.Repeat("x", 2440)}, call, toolResult(id, strings.Repeat("y", 3440)))
}

func checkMeasuredBatch(t *testing.T, n int) {
	ag, prev := measuredReads(t, n)
	msgs := appendMeasuredRead(prev, n)
	got := ag.prunedForLLM(msgs)
	for i, m := range prev {
		if !sameSentMessage(got[i], m) {
			t.Fatalf("message %d changed at first batch: %.90s", i, got[i].Content)
		}
	}
	tr := llmTransport{model: "fake/model", evictionWindow: 10000}
	ag.noteTurnSend(tr, got, nil, "agent", session.AuxiliaryProvenance{}, false)
	send, _ := ag.turnSend()
	req := ag.cachedCompactionRequest(send, cachedFoldSpec{Window: msgs[1:], Cut: len(prev) - 1})
	if len(req) != len(prev)+1 {
		t.Fatalf("cached fold length %d, want %d", len(req), len(prev)+1)
	}
	for i, m := range prev {
		if !sameSentMessage(req[i], m) {
			t.Fatalf("summary prefix changed at %d", i)
		}
	}
	for i := n + 1; i < 10; i++ {
		msgs = appendMeasuredRead(msgs, i)
	}
	got = ag.prunedForLLM(msgs)
	if !evicted(contentByID(got, "r7")) || evicted(contentByID(got, "r8")) {
		t.Fatal("second batch did not catch up")
	}
}

func TestPromptCacheMeasuredEvictionGuards(t *testing.T) {
	for _, tc := range []string{"forced", "eager", "unknown window", "auto disabled", "responses", "fallback", "other model", "no measurement", "already evicted", "room before local fold", "stale",
		"explicit keep", "explicit gate", "other summarizer", "no send", "below half", "at fold", "accurate", "previous responses", "window changed"} {
		t.Run(tc, func(t *testing.T) {
			ag, prev := measuredReads(t, 5)
			msgs := appendMeasuredRead(prev, 5)
			tr := llmTransport{model: "fake/model", evictionWindow: 10000}
			ag.evictionTransport = &tr
			switch tc {
			case "forced":
				ag.evictionForced = true
			case "eager":
				ag.cfg.Compaction.ResultEviction.StartPercent = new(int)
			case "unknown window":
				tr.evictionWindow = 0
			case "auto disabled":
				ag.cfg.Compaction.AutoEnabled = new(bool)
			case "responses":
				b := ag.lastContextBreakdown()
				b.ResponsesEstimate = true
				ag.setContextBreakdown(b, false)
			case "fallback":
				tr.mayFallback = true
			case "other model":
				tr.model = "other"
			case "no measurement":
				ag.clearProviderInputTokens()
			case "already evicted":
				ag.evictionForced = true
				projected, aged := ag.codexProjection(t.Context(), nil, tr, msgs, 0)
				ag.noteTurnSend(tr, projected, nil, "agent", session.AuxiliaryProvenance{}, aged)
				ag.recordProviderInputTokens(6100, 10000)
				ag.evictionForced = false
			case "explicit keep":
				k := 2
				ag.cfg.Compaction.ResultEviction.KeepRecent = &k
			case "explicit gate":
				start := 50
				ag.cfg.Compaction.ResultEviction.StartPercent = &start
			case "other summarizer":
				ag.cfg.Compaction.Model = "fake/summarizer"
			case "no send":
				ag.state.(*session.State).ClearTurnSend()
			case "previous responses":
				send, _ := ag.turnSend()
				send.AppendOnlyRuntime = true
				ag.state.(*session.State).SetTurnSend(send)
			case "window changed":
				tr.evictionWindow = 9900
			case "below half":
				ag.recordProviderInputTokens(4999, 10000)
			case "at fold":
				ag.recordProviderInputTokens(9500, 10000)
			case "accurate":
				ag.recordProviderInputTokens(8500, 8500)
			case "room before local fold":
				ag.recordProviderInputTokens(7000, 9499)
			case "stale":
				msgs = append(msgs, asstWrite("w", "write", "r0"), toolResult("w", "ok"))
			}
			got := ag.prunedForLLM(msgs)
			if !evicted(contentByID(got, "r0")) {
				t.Fatal("first read kept")
			}
			if tc == "stale" && (!strings.Contains(contentByID(got, "r0"), "modified") || evicted(contentByID(got, "r1"))) {
				t.Fatal("write must invalidate only the matching result")
			}
		})
	}
}

func TestPromptCacheMeasuredBatchBounds(t *testing.T) {
	ag, prev := measuredReads(t, 5)
	tr := llmTransport{model: "fake/model", evictionWindow: 10000}
	prev[3].Content = "[evicted: literal file text]" + prev[3].Content
	projected, aged := ag.codexProjection(t.Context(), nil, tr, prev, 0)
	if aged {
		t.Fatal("file content treated as an eviction")
	}
	ag.noteTurnSend(tr, projected, nil, "agent", session.AuxiliaryProvenance{}, aged)
	for _, input := range []int{5000, 9499} {
		ag.recordProviderInputTokens(input, 9500)
		msgs := prev
		for i := 5; i < 9; i++ {
			msgs = appendMeasuredRead(msgs, i)
			out, aged := ag.codexProjection(t.Context(), nil, tr, msgs, 0)
			if aged || contentByID(out, "r0") != prev[3].Content {
				t.Fatalf("input=%d, results=%d: first batch collapsed", input, i+1)
			}
		}
	}
}

// A fold can cut before the last request. Its full input plus the output
// reserve no longer fits, but the preceding measured prefix still does.
func TestPromptCacheEarlierMeasuredFoldPrefix(t *testing.T) {
	for _, tc := range []string{"shorter prefix", "full prefix", "too much growth", "different model", "evicted", "responses", "no previous send", "after fold"} {
		t.Run(tc, func(t *testing.T) {
			ag, prev := measuredReads(t, 5)
			ag.cfg.Models[0].MaxTokens = 1800
			ag.recordProviderInputTokens(7300, 12000)
			tr := llmTransport{model: "fake/model", evictionWindow: 10000}
			if tc == "different model" {
				ag.recordRouteInputTokens("other", 7300, 12000)
			}
			if tc == "responses" {
				b := ag.lastContextBreakdown()
				b.ResponsesEstimate = true
				ag.setContextBreakdown(b, false)
			}
			if tc == "no previous send" {
				ag.state.(*session.State).ClearTurnSend()
			}
			ag.noteTurnSend(tr, prev, nil, "agent", session.AuxiliaryProvenance{}, tc == "evicted")
			ag.recordProviderInputTokens(8600, 14500)
			if tc == "after fold" {
				ag.clearProviderInputTokens()
			}
			n := 12001
			if tc == "full prefix" {
				ag.recordProviderInputTokens(8600, n)
			}
			if tc == "too much growth" {
				n = 13000
			}
			req := []llm.Message{prev[0], {Role: llm.RoleUser, Content: strings.Repeat("a", 3*n)}, {Role: llm.RoleUser, Content: strings.Repeat("b", 900), Ephemeral: true}}
			if got := ag.cachedFoldFits(tr.model, req); got != (tc == "shorter prefix") {
				t.Fatalf("cached fold fits=%v", got)
			}
		})
	}
}

func TestPromptCacheMeasuredBatchCrossesThreshold(t *testing.T) {
	ag, prev := measuredReads(t, 5)
	msgs := appendMeasuredRead(prev, 5)
	tr := llmTransport{model: "fake/model", evictionWindow: 10000}
	out, aged := ag.codexProjection(t.Context(), nil, tr, msgs, 0)
	if aged {
		t.Fatal("expected first batch to be held")
	}
	ag.noteTurnSend(tr, out, nil, "agent", session.AuxiliaryProvenance{}, aged)
	ag.recordProviderInputTokens(9600, 12100)
	send, _ := ag.turnSend()
	req := ag.cachedCompactionRequest(send, cachedFoldSpec{Window: msgs[1:], Cut: len(prev) - 1})
	if len(req) != len(prev)+1 {
		t.Fatal("missing summary request")
	}
	for i, m := range out[:len(prev)] {
		if !sameSentMessage(req[i], m) {
			t.Fatalf("summary changed held message %d: %.75s", i, req[i].Content)
		}
	}
}
