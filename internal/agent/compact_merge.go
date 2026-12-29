package agent

// Merging summaries after the first row of the chain.
//
// A compaction adds a block after the summary rows before it and leaves them as
// they were written (issue #361), so the provider's cached prefix holds up to
// the end of the last of them and no detail is retold away at every fold. The
// price is a chain that grows by a row per compaction and, in a session long
// enough, would fill the window by itself.
//
// Keep the first and newest rows. A merge consumes a consecutive run at one
// depth and writes a single parent after its last child. A parent waits for a
// peer before it can be retold, so its depth d covers at least 2^d new leaves
// (counting each imported legacy summary as a subtree of unknown depth).
// If the group owns the current turn's prompt, carry it verbatim exactly once.

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	// compactionChainSharePercent is how much of the session's window the chain
	// of summary rows may take before a balanced group is merged. It is the
	// session's window, not the summarizer's: the chain is part of every request
	// the session's model is sent.
	compactionChainSharePercent = 33
	// compactionChainAimPercent is the target share after a merge, not a hard limit.
	compactionChainAimPercent = 50
	// compactionChainMinMerge is the fewest rows a merge retells: one row
	// retold alone is the same row in other words.
	compactionChainMinMerge = 2
	// A cache hit saves input work, not generation time. The target is a
	// request, so bound the entire optional merge even on providers without
	// an output limit. The new block has already been written.
	mergeTimeout = 3 * time.Minute
	// The last attempt can jump straight to the pair for very long chains.
	mergeAttempts    = 4
	mergeMaxCooldown = 4
)

type chainMergePlan struct {
	blocks               []int
	start, depth         int // zero-based active position and depth of the new parent
	before, rest, target int
	promptAt             int
	prompt, summary      string
	blockSizes           []int
	aim                  int
}

func summaryDepth(m llm.Message) int {
	// Legacy anchored replacements already contain a generation of merges.
	if m.CompactionKeepFirst && !m.CompactionBlock {
		return 1
	}
	return max(0, m.CompactionDepth)
}

func planChainMerge(msgs []llm.Message, window int) (chainMergePlan, bool) {
	if window <= 0 {
		window = config.DefaultContextWindowTokens
	}
	blocks, _ := session.LLMWindow(msgs)
	if len(blocks) < compactionChainMinMerge+2 {
		return chainMergePlan{}, false
	}
	total := 0
	for _, idx := range blocks {
		total += session.EstimateContextTokens(msgs[idx].Content)
	}
	share := window * compactionChainSharePercent / 100
	if total <= share {
		return chainMergePlan{}, false
	}
	// Runs are contiguous in the active chain, not in the persisted transcript.
	for start := 1; start < len(blocks)-2; {
		depth := summaryDepth(msgs[blocks[start]])
		end := start + 1
		for end < len(blocks)-1 && summaryDepth(msgs[blocks[end]]) == depth {
			end++
		}
		if end-start >= compactionChainMinMerge && depth < 63 {
			return planChainGroup(msgs, blocks, start, end, total, share*compactionChainAimPercent/100, depth+1), true
		}
		start = end
	}
	return chainMergePlan{}, false
}

// The aim includes every untouched row, on both sides of the group. Estimate
// the replacement by the longest body, with the opening prompt charged once.
func planChainGroup(msgs []llm.Message, blocks []int, start, end, total, aim, depth int) chainMergePlan {
	at, prompt, summary := turnPromptRow(msgs, blocks)
	at -= start
	group := blocks[start:end]
	sizes := make([]int, 0, len(group))
	rest, longest, carried := total, 0, 0
	for k, idx := range group {
		if k >= compactionChainMinMerge && rest+longest+carried <= aim {
			break
		}
		size := session.EstimateContextTokens(msgs[idx].Content)
		sizes = append(sizes, size)
		rest -= size
		if k == at {
			body := session.EstimateContextTokens(summary)
			carried = size - body
			size = body
		}
		longest = max(longest, size)
	}
	plan := chainMergePlan{start: start, depth: depth, blocks: group[:len(sizes)], before: total, rest: rest, promptAt: at, prompt: prompt, summary: summary, blockSizes: sizes, aim: aim}
	return plan.prefix(len(sizes))
}

func (p chainMergePlan) prefix(k int) chainMergePlan {
	for _, size := range p.blockSizes[k:] {
		p.rest += size
	}
	p.blocks = p.blocks[:k]
	p.blockSizes = p.blockSizes[:k]
	if p.promptAt >= k || p.promptAt < 0 {
		p.prompt = ""
	}
	// Charge the exact row header, including the verbatim prompt, just once.
	p.target = max(0, p.aim-p.rest-session.EstimateContextTokens(p.row("", "").Content))
	return p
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

const chainMergeLead = "Merge these consecutive summaries"

// withChainMergeInstructions tells the summarizer the transcript it reads is a
// run of summaries, and what the one it writes replaces.
func withChainMergeInstructions(instructions string, target int) string {
	// Keep this brief within the previous byte allowance so adding a target
	// cannot turn a fitting canonical prefix into a flattened request.
	note := chainMergeLead + " into one standalone record. No references to replaced rows. Preserve exact requirements, reasons, " +
		"decisions, rejections, paths, commands, values and open work. Latest wins. " +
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
	var row llm.Message
	if p.prompt != "" {
		row = session.NewInTurnCompactionSummaryMessage(p.prompt, summary, model)
	} else {
		row = session.NewCompactionSummaryMessage(summary, model)
	}
	row.CompactionBlock = true
	row.CompactionParents = len(p.blocks)
	row.CompactionDepth = p.depth
	return row
}

// A cut pass cannot be carried forward. Record the terminal error so the
// cached path cannot retry the same merge as a flattened transcript.
type mergeRun struct {
	calls int
	err   error
}

var errMergeOutputLimit = errors.New("the output limit cut off the merged summary")

func (m *mergeRun) record(ctx context.Context, resp *llm.Response, callErr error) error {
	if m == nil {
		return nil
	}
	m.calls++
	if err := ctx.Err(); err != nil {
		m.err = err
	} else if callErr == nil && resp != nil && resp.StopReason == "max_tokens" {
		m.err = errMergeOutputLimit
	}
	return m.err
}

// Some surfaces create a new Agent for every turn. Keep feedback with the live
// session without keeping the session itself alive or persisting tuning data.
var chainMergeFeedbackBySession sync.Map // weak.Pointer[session.State] -> *chainMergeFeedback

type chainMergeFeedback struct {
	limit, successes, cooldown, pairFailures int
	// A replacement was inserted since the last accepted main request. Unlike
	// append-only Responses, a canonical replay has no wire-prefix proof.
	awaitingMain atomic.Bool
}

func (a *Agent) chainMergeFeedback(create bool) *chainMergeFeedback {
	st := sessionStatePtr(a.state)
	if st == nil {
		return &a.localChainMergeFeedback
	}
	key := weak.Make(st)
	if v, ok := chainMergeFeedbackBySession.Load(key); ok {
		return v.(*chainMergeFeedback)
	}
	if !create {
		return nil
	}
	v, loaded := chainMergeFeedbackBySession.LoadOrStore(key, &chainMergeFeedback{})
	if !loaded {
		runtime.AddCleanup(st, forgetChainMergeFeedback, key)
	}
	return v.(*chainMergeFeedback)
}

func forgetChainMergeFeedback(key weak.Pointer[session.State]) {
	chainMergeFeedbackBySession.Delete(key)
}

func (f *chainMergeFeedback) rejected(k, next int) {
	f.limit, f.successes = next, 0
	if k == compactionChainMinMerge {
		f.pairFailures = min(f.pairFailures+1, 3)
		f.cooldown = min(1<<(f.pairFailures-1), mergeMaxCooldown)
	}
}

func (a *Agent) noteAcceptedChainPrefix(messages []llm.Message) {
	f := a.chainMergeFeedback(false)
	if f == nil || !f.awaitingMain.Load() {
		return
	}
	rows, blocks, _ := a.compactionSnapshot(false)
	if len(blocks) == 0 {
		return
	}
	window := session.MessagesForLLM(rows)
	matched := 0
	for _, m := range messages {
		if !m.CompactionSummary {
			continue
		}
		if matched >= len(window) || !window[matched].CompactionSummary || m.Content != window[matched].Content {
			return
		}
		matched++
	}
	if matched == len(blocks) {
		f.awaitingMain.Store(false)
	}
}

func (f *chainMergeFeedback) accepted(k int) {
	f.pairFailures = 0
	f.awaitingMain.Store(true)
	if f.limit != 0 && k == f.limit {
		f.successes++
		if f.successes == 2 {
			f.limit, f.successes = k+1, 0
		}
	}
}

// mergeChain leaves the newly written block in place even when the merge fails.
func (a *Agent) mergeChain(ctx context.Context, chain []compactionCandidate, instructions, reasoning string, progress *compactionRow) (int, error) {
	msgs, originalBlocks, _ := a.compactionSnapshot(false)
	window, _ := a.contextWindow()
	plan, ok := planChainMerge(msgs, window)
	if !ok {
		return 0, nil
	}
	feedback := a.chainMergeFeedback(true)
	if feedback.cooldown > 0 {
		feedback.cooldown--
		return 0, nil
	}
	k := len(plan.blocks)
	if feedback.limit > 0 {
		k = min(k, feedback.limit)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	run := &mergeRun{}
	after, target := plan.before, plan.target
	defer func() {
		a.log.Info("compaction summary merge", "session", a.state.GetID(), "rows", k,
			"beforeTokens", plan.before, "afterTokens", after, "targetBodyTokens", target,
			"calls", run.calls, "elapsedMs", time.Since(start).Milliseconds())
	}()
	progress.merging(0, 0)
	chain = slices.Clone(chain)
	for i := range chain {
		chain[i].merge = run
	}
	var lastErr error
	for attempt := 1; attempt <= mergeAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		candidate := plan.prefix(k)
		target = candidate.target
		run.err = nil
		row, err := a.mergeChainPrefix(ctx, chain, msgs, candidate, instructions, reasoning, progress)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if err == nil {
			size := candidate.rest + session.EstimateContextTokens(row.Content)
			if size < candidate.before {
				// Map the last child back through the sparse snapshot.
				a.state.InsertCompactionSummary(originalBlocks[candidate.start+k-1]+1, row)
				feedback.accepted(k)
				after = size
				return k, nil
			}
			err = fmt.Errorf("merging would not shorten the chain (%d to %d estimated tokens)", candidate.before, size)
		} else if !errors.Is(err, errMergeOutputLimit) {
			return 0, err
		}
		lastErr = err
		next := max(compactionChainMinMerge, k/2)
		if attempt == mergeAttempts-1 {
			next = compactionChainMinMerge
		}
		feedback.rejected(k, next)
		if k == compactionChainMinMerge || attempt == mergeAttempts {
			break
		}
		k = next
	}
	return 0, lastErr
}

func (a *Agent) mergeChainPrefix(ctx context.Context, chain []compactionCandidate, msgs []llm.Message, plan chainMergePlan, instructions, reasoning string, progress *compactionRow) (llm.Message, error) {
	k := len(plan.blocks)
	instructions = withChainMergeInstructions(instructions, plan.target)
	var summary, modelID string
	var cached bool
	// Removing the turn's prompt would change the cached prefix.
	if plan.prompt == "" {
		summary, modelID, cached = a.cachedFold(ctx, chain, cachedFoldSpec{
			Window: session.MessagesForLLM(msgs), Cut: plan.start + k, MergeCount: k, Instructions: instructions, Merge: true, Reasoning: reasoning,
		})
		if err := chain[0].merge.err; err != nil {
			return llm.Message{}, err
		}
	}
	steps := 1
	if !cached {
		if err := ctx.Err(); err != nil {
			return llm.Message{}, err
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
			return llm.Message{}, err
		}
	}
	a.compactionOutcomeLog(cached, modelID, steps)
	return plan.row(summary, modelID), nil
}
