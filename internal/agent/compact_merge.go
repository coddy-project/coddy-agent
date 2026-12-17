package agent

// Merging the earliest summaries of the chain.
//
// A compaction adds a block after the summary rows before it and leaves them as
// they were written (issue #361), so the provider's cached prefix holds up to
// the end of the last of them and no detail is retold away at every fold. The
// price is a chain that grows by a row per compaction and, in a session long
// enough, would fill the window by itself.
//
// So once the chain passes compactionChainSharePercent of the session's window,
// its earliest rows are retold as one summary row that starts the chain anew: a
// row without the block mark, inserted right after the last row it retells, so
// the chain reads from it on (session.LLMWindow) and the transcript keeps every
// row it replaced. A merge aims to bring the chain, the merged row included, down to
// compactionChainAimPercent of that share. The distance
// between the two is the point: a merge rewrites the prefix the provider
// cached, and a chain merged down to the threshold would be merged again at the
// next compaction.
//
// The row the compaction just wrote is never merged: no merge could make it
// smaller. The rows of the turn in progress go last, and only when the earlier
// ones are not enough, which is the case of one long turn folded again and
// again. The first of them carries the turn's prompt verbatim in front of its
// summary; a merge that takes it puts the prompt in front of the merged row the
// same way, so the model still reads the prompt once.

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	// compactionChainSharePercent is how much of the session's window the chain
	// of summary rows may take before its earliest rows are merged. It is the
	// session's window, not the summarizer's: the chain is part of every request
	// the session's model is sent.
	compactionChainSharePercent = 33
	// compactionChainAimPercent is the target share after a merge, not a hard limit.
	compactionChainAimPercent = 50
	// compactionChainMinMerge is the fewest rows a merge retells: one row
	// retold alone is the same row in other words.
	compactionChainMinMerge = 2
)

type chainMergePlan struct {
	blocks               []int
	before, rest, target int
	promptAt             int
	prompt, summary      string
}

// Count the merged row as long as the longest summary it retells, plus
// the prompt when it takes the row that carries it. Even all eligible rows
// may not suffice, so also compute what the model can spend on its answer.
func planChainMerge(msgs []llm.Message, window int) (chainMergePlan, bool) {
	if window <= 0 {
		window = config.DefaultContextWindowTokens
	}
	blocks, _ := session.LLMWindow(msgs)
	at, prompt, summary := turnPromptRow(msgs, blocks)
	sizes := make([]int, len(blocks))
	total := 0
	for i, idx := range blocks {
		sizes[i] = session.EstimateContextTokens(msgs[idx].Content)
		total += sizes[i]
	}
	share := window * compactionChainSharePercent / 100
	if total <= share {
		return chainMergePlan{}, false
	}
	aim := share * compactionChainAimPercent / 100
	k, rest, longest, carried := 0, total, 0, 0
	// The newest row is never merged.
	for k < len(blocks)-1 && (k < compactionChainMinMerge || rest+longest+carried > aim) {
		retold := sizes[k]
		if k == at {
			retold = session.EstimateContextTokens(summary)
			carried = sizes[k] - retold
		}
		rest -= sizes[k]
		longest = max(longest, retold)
		k++
	}
	if k < compactionChainMinMerge {
		return chainMergePlan{}, false
	}
	if at >= k || at < 0 {
		prompt = ""
	}
	plan := chainMergePlan{blocks: blocks[:k], before: total, rest: rest, promptAt: at, prompt: prompt, summary: summary}
	// Charge the exact row header, including the verbatim prompt, just once.
	plan.target = max(0, aim-rest-session.EstimateContextTokens(plan.row("", "").Content))
	return plan, true
}

// turnPromptRow finds the row of the chain (blocks, as session.LLMWindow gives
// them) that carries the prompt of the turn in progress in front of its
// summary: the first row after the turn's opening prompt that
// session.SplitInTurnSummary splits. It returns its position in blocks and the
// two parts, or -1 when the chain has no such row.
func turnPromptRow(msgs []llm.Message, blocks []int) (at int, prompt, summary string) {
	open, ok := session.OpeningPromptIndex(msgs)
	if !ok {
		return -1, "", ""
	}
	for i, idx := range blocks {
		if idx <= open {
			continue
		}
		if p, s, ok := session.SplitInTurnSummary(msgs[idx].Content); ok {
			return i, p, s
		}
	}
	return -1, "", ""
}

// withChainMergeInstructions tells the summarizer the transcript it reads is a
// run of summaries, and what the one it writes replaces.
func withChainMergeInstructions(instructions string, target int) string {
	// Keep this brief within the previous byte allowance so adding a target
	// cannot turn a fitting canonical prefix into a flattened request.
	note := "Merge these consecutive summaries (oldest first) into one. Keep user requirements, decisions, rejected approaches, " +
		"exact paths, names, commands, values and open work. Prefer later corrections. Drop duplicates. " +
		"Make it no longer than the longest input summary."
	if target > 0 {
		note += fmt.Sprintf(" Aim for at most %d estimated tokens (3 ASCII characters or 1 non-ASCII character per token).", target)
	} else {
		note += " Write the shortest useful complete summary."
	}
	if instructions == "" {
		return note
	}
	return instructions + "\n\n" + note
}

func (p chainMergePlan) row(summary, model string) llm.Message {
	if p.prompt != "" {
		return session.NewInTurnCompactionSummaryMessage(p.prompt, summary, model)
	}
	return session.NewCompactionSummaryMessage(summary, model)
}

// A cut pass cannot be carried forward. Record the terminal error so the
// cached path cannot retry the same merge as a flattened transcript.
type mergeRun struct {
	calls int
	err   error
}

func (m *mergeRun) record(ctx context.Context, resp *llm.Response) error {
	if m == nil {
		return nil
	}
	m.calls++
	if err := ctx.Err(); err != nil {
		m.err = err
	} else if resp != nil && resp.StopReason == "max_tokens" {
		m.err = fmt.Errorf("the output limit cut off the merged summary")
	}
	return m.err
}

// mergeChain leaves the newly written block in place even when the merge fails.
func (a *Agent) mergeChain(ctx context.Context, chain []compactionCandidate, instructions, reasoning string, progress *compactionRow) (int, error) {
	msgs := a.state.GetMessages()
	window, _ := a.contextWindow()
	plan, ok := planChainMerge(msgs, window)
	if !ok {
		return 0, nil
	}
	k := len(plan.blocks)
	start := time.Now()
	run := &mergeRun{}
	after := plan.before
	defer func() {
		a.log.Info("compaction summary merge", "session", a.state.GetID(), "rows", k,
			"beforeTokens", plan.before, "afterTokens", after, "targetBodyTokens", plan.target,
			"calls", run.calls, "elapsedMs", time.Since(start).Milliseconds())
	}()
	progress.merging(0, 0)
	chain = slices.Clone(chain)
	for i := range chain {
		chain[i].merge = run
	}
	instructions = withChainMergeInstructions(instructions, plan.target)
	var summary, modelID string
	var cached bool
	// Removing the turn's prompt would change the cached prefix.
	if plan.prompt == "" {
		summary, modelID, cached = a.cachedFold(ctx, chain, cachedFoldSpec{
			Window: session.MessagesForLLM(msgs), Cut: k, Instructions: instructions, Merge: true, Reasoning: reasoning,
		})
		if run.err != nil {
			return 0, run.err
		}
	}
	steps := 1
	if !cached {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		rows := make([]llm.Message, k)
		for i, idx := range plan.blocks {
			rows[i] = msgs[idx]
		}
		if plan.prompt != "" {
			rows[plan.promptAt].Content = plan.summary
			instructions = withInTurnSummaryInstructions(instructions)
		}
		var err error
		summary, modelID, steps, err = a.foldFlattened(ctx, chain, nil, rows, instructions, progress.merging)
		if err != nil {
			return 0, err
		}
	}
	a.compactionOutcomeLog(cached, modelID, steps)
	row := plan.row(summary, modelID)
	size := plan.rest + session.EstimateContextTokens(row.Content)
	if size >= plan.before {
		return 0, fmt.Errorf("merging would not shorten the chain (%d to %d estimated tokens)", plan.before, size)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	a.state.InsertCompactionSummary(plan.blocks[k-1]+1, row)
	after = size
	return k, nil
}
