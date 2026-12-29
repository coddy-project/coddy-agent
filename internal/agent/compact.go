package agent

// Context compaction: summarize older conversation history with an LLM call
// and insert the summary into the transcript so later prompts replay only the
// summary plus the most recent turns (see session.MessagesForLLM).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/prompts"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// ErrNothingToCompact is returned when the history has no full user turn to
// fold away before the keep-recent boundary.
var ErrNothingToCompact = errors.New("nothing to compact")

// ErrCompactionBlocked wraps the reason a PreCompact hook vetoed a compaction.
var ErrCompactionBlocked = errors.New("compaction blocked by hook")

// Triggers of the compaction hooks: what the matcher is compared with.
const (
	compactTriggerManual = "manual"
	compactTriggerAuto   = "auto"
)

// ErrCompactionDisabled is returned when compaction.enable is false.
var ErrCompactionDisabled = errors.New("compaction is disabled (compaction.enable)")

// ErrCompactionModel wraps why the summarizer a caller asked for by name cannot
// be used: nothing configured matches it, or more than one model does. A
// compaction asked to run on a named model never quietly runs on another.
var ErrCompactionModel = errors.New("compaction model")

// CompactOptions is one compaction request.
type CompactOptions struct {
	// Instructions optionally augments the summarization request (the words
	// after /compact, the tool's instructions argument).
	Instructions string
	// Model names the summarizer for this one compaction: a models[].model or a
	// substring naming exactly one (config.MatchModelID). Empty follows the
	// configuration. The configured chain stays behind it as the fallback.
	Model string
	// Reasoning is the reasoning level the summarizer runs at for this one
	// compaction: a level its model offers, "default" or empty for the
	// model's own.
	Reasoning string
	// Force is a manual compaction: it folds whatever exists, down to keeping
	// no turn verbatim. The automatic trigger passes false.
	Force bool
	// FromTool marks a compaction the model asked for in the middle of its own
	// turn: the assistant message carrying that tool call is never folded.
	FromTool bool
	// InTurn folds the earlier steps of the turn being answered instead of
	// earlier turns: the cut is a step boundary, the latest steps stay verbatim
	// (inTurnKeepRecentSteps at most, fewer when they would not
	// fit the budget), and the summary row begins with the prompt. It is the
	// automatic trigger's fallback when the window holds no earlier turn, and
	// the recovery from a request the provider refused as too large
	// (compact_in_turn.go). Hooks see it as an automatic compaction.
	InTurn bool
	// Recovery marks an InTurn compaction made after the provider refused a
	// request: it goes down to keeping no step, and prefers the regular split
	// while the turn in progress fits.
	Recovery bool
	// LimitTokens is the size, in Coddy's estimate units, the next request has to
	// fit under. Unset, it is the session's context window. Only InTurn reads it.
	LimitTokens int
	// The route's input-token scale for an automatic in-turn fold.
	providerScale float64
}

// CompactionResult reports what a successful compaction did.
type CompactionResult struct {
	// Summary is the generated summary text (without the transcript preamble).
	Summary string
	// CompactedMessages is how many history messages were folded into the summary.
	CompactedMessages int
	// KeptMessages is how many messages after the summary stayed verbatim.
	KeptMessages int
	// Model is the models[].model that produced the summary.
	Model string
	// Steps is how many summarization calls the fold took: one while the
	// history fits a single request, more when it had to be folded in passes
	// (compact_fold.go).
	Steps int
	// InTurn is true when the fold cut inside the turn being answered: the
	// summary row begins with the prompt and the steps after the cut stay. A
	// compaction asked for as InTurn that found earlier turns to fold instead
	// (a recovery) reports false.
	InTurn bool
	// KeptSteps is how many steps of the turn stayed verbatim after an in-turn
	// cut.
	KeptSteps int
	// MergedSummaries counts adjacent rows replaced by one summary between
	// the first and newest active blocks (compact_merge.go).
	MergedSummaries int
	// MergeError is why a merge that was due did not happen. The compaction
	// itself is done: its block is in the transcript.
	MergeError string
}

// compactionSystemPrompt instructs the summarizer model.
const compactionSystemPrompt = `You are compacting the conversation history of a coding agent so the session can continue in a smaller context window.

Write a dense summary of the transcript you are given. Preserve, in this order:
1. The user's goals, requirements, and constraints (including exact wording of still-relevant instructions).
2. Decisions made and their reasons; approaches that were rejected.
3. Current state of the work: what is done, what is in progress, what failed.
4. Exact file paths, function/type names, commands, and configuration values that matter for continuing.
5. Unresolved questions and concrete next steps.

Output plain markdown, no preamble and no closing remarks. Do not invent facts that are not in the transcript.`

// Keep absolute positions for writes without copying rows covered by summaries.
// The tool guard also looks for calls outside the visible window.
func (a *Agent) compactionSnapshot(fromTool bool) ([]llm.Message, []int, int) {
	if st := sessionStatePtr(a.state); st != nil && !fromTool {
		return st.CompactionSnapshot()
	}
	msgs := a.state.GetMessages()
	blocks, _ := session.LLMWindow(msgs)
	return msgs, blocks, 0
}

// CompactSession summarizes history older than the keep-recent boundary and
// inserts the summary row at that boundary.
//
// When the configured keep-recent window covers every user turn there is, it
// retries with progressively fewer kept turns. force (manual /compact) goes
// down to zero, so even a very short conversation compacts. Auto-compaction
// passes force=false and stops at one: the prompt being answered always stays
// verbatim, and with a single user turn there is nothing to fold. A session of
// a few long agent turns is what that fallback is for: without it, a window of
// keep_recent_turns turns would grow past the threshold and never compact.
//
// opts.InTurn cuts inside the turn being answered instead (compact_in_turn.go).
// Either way the cut is decided before the PreCompact hooks run, so a call with
// nothing to fold answers ErrNothingToCompact without waking them.
func (a *Agent) CompactSession(ctx context.Context, opts CompactOptions) (*CompactionResult, error) {
	if !a.cfg.Compaction.IsEnabled() {
		return nil, ErrCompactionDisabled
	}
	instructions, force := opts.Instructions, opts.Force
	// A summarizer named for this call is resolved before anything runs: a name
	// that matches nothing is an answer to give, not a reason to fall through to
	// the configured chain.
	override := ""
	if strings.TrimSpace(opts.Model) != "" {
		id, err := a.cfg.MatchModelID(opts.Model)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrCompactionModel, err)
		}
		override = id
	}
	reasoning, err := a.compactionReasoning(override, opts.Reasoning)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCompactionModel, err)
	}
	// What is folded is decided before anything runs, hooks included: a
	// compaction with nothing to fold must not tell a PreCompact hook one is
	// about to start (an over-threshold step with nothing earlier to fold used
	// to run them every time, only to find that out afterwards).
	msgs, _, archiveOffset := a.compactionSnapshot(opts.FromTool)
	// The window is the chain of summary rows earlier compactions inserted, then
	// the verbatim tail after the last of them. Only the tail is folded: the
	// summaries stay as they were written and the new one goes after them
	// (issue #361).
	blocks, tailStart := session.LLMWindow(msgs)
	visible := session.MessagesForLLM(msgs)
	// viewOffset maps the tail into the window: msgs[i] is visible[i-viewOffset]
	// for every i from tailStart on (the chain's rows sit in front of the tail).
	viewOffset := tailStart - len(blocks)
	var splitIdx int
	var plan *inTurnPlan
	// The projection the fold summarizes, built once and only when something
	// needs it: an in-turn cut measures the kept tail on it, and the fold reads
	// the head off it.
	var projected []llm.Message
	project := func() []llm.Message {
		if projected == nil {
			// Analyze the full visible window before selecting the compacted
			// head: pins and writes in the kept tail can change whether an older
			// result is useful or stale, even though the tail itself is not sent
			// to the summarizer.
			projected = a.prunedForLLM(visible)
		}
		return projected
	}
	if opts.InTurn {
		var planErr error
		if plan, planErr = a.planInTurn(opts, msgs, viewOffset, project()); planErr != nil {
			return nil, planErr
		}
		splitIdx = plan.idx
	} else {
		keep := a.cfg.Compaction.EffectiveKeepRecentTurns()
		// The floor holds for the configured value too, not only for the
		// retries below it: keep_recent_turns: 0 means "summarize everything",
		// which is a thing to ask of /compact and never of the automatic
		// trigger - folding the prompt being answered would send the model a
		// turn with no prompt in it.
		minKeep := 1
		if force {
			minKeep = 0
		}
		if keep < minKeep {
			keep = minKeep
		}
		// The automatic split cuts at user turns, and the follow-ups the user sent
		// during the turn in progress are not turns of their own: a cut at one
		// would fold the opening prompt into a plain summary. Only the user
		// messages up to the opening prompt are boundaries. A manual compaction
		// keeps every user message as a boundary - it folds the prompt on purpose.
		last := len(msgs) - 1
		if !force {
			if open, found := session.OpeningPromptIndex(msgs); found {
				last = open
			}
		}
		idx, ok := session.CompactionSplitIndexUpTo(msgs, keep, last)
		for k := keep - 1; !ok && k >= minKeep; k-- {
			idx, ok = session.CompactionSplitIndexUpTo(msgs, k, last)
		}
		if !ok {
			return nil, ErrNothingToCompact
		}
		splitIdx = idx
	}
	if opts.FromTool {
		// The call being executed sits in the last assistant message, and its
		// result is appended after this returns. Folding that message would
		// leave the result answering a call the provider never sees.
		if i := lastToolCallMessageIndex(msgs); i >= 0 && splitIdx > i {
			splitIdx = i
		}
	}
	if splitIdx > len(msgs) {
		return nil, fmt.Errorf("invalid compaction boundary %d for the tail %d..%d", splitIdx, tailStart, len(msgs))
	}
	// A boundary at the start of the tail or before it leaves nothing to fold:
	// the history up to there is in the chain already. It is where a turn whose
	// prompt an in-turn fold took away is counted from (the last block), and
	// where a second /compact with nothing said since the first one cuts.
	// Nor does a head of nothing but /compact commands and their answers, the
	// rows a /compact typed into the chat leaves after its own summary: folding
	// them would add a block that summarizes a command.
	if splitIdx <= tailStart || onlyCompactCommands(msgs[tailStart:splitIdx]) {
		return nil, ErrNothingToCompact
	}
	// What goes in front of the summary when an in-turn fold takes the turn's
	// opening prompt out of the window.
	prefix := ""
	if plan != nil {
		prefix = plan.prompt
	}

	// PreCompact hooks see the trigger and may veto: the manual command
	// reports the veto, an automatic compaction is skipped for this check. An
	// in-turn fold and the recovery from a refused request are automatic.
	trigger := compactTriggerAuto
	if force {
		trigger = compactTriggerManual
	}
	mode := a.state.EffectiveMode()
	if reason, vetoed := a.runPreCompactHooks(ctx, mode, trigger, instructions); vetoed {
		return nil, fmt.Errorf("%w: %s", ErrCompactionBlocked, reason)
	}
	// Keep PreCompact's custom_instructions scoped to this invocation. The
	// fold and any subsequent merge read the same standing preferences.
	if standing := strings.TrimSpace(a.cfg.Compaction.Instructions); standing != "" {
		if once := strings.TrimSpace(instructions); once != "" {
			instructions = standing + "\n\nFor this compaction specifically:\n" + once
		} else {
			instructions = standing
		}
	}
	// An active session goal is what the turns after this one work toward:
	// the summary keeps the progress on it in the goal's own terms, so the
	// supervisor's next continuation and the model read the same story. Added
	// after the hooks, which see the operator's own words only.
	instructions = withGoalSummaryInstructions(a.state, instructions)
	// A merge of the chain keeps the operator's and the goal's notes, not the
	// in-turn one: the rows it retells are summaries, not work in progress.
	mergeInstructions := instructions
	// A cut inside the turn tells the summarizer the work is still going on and
	// that the request stays ahead of its summary: in front of it on the first
	// fold of the turn, in the row of that fold on a later one.
	if plan != nil && !plan.regular {
		instructions = withInTurnSummaryInstructions(instructions)
	}

	head := project()[len(blocks) : splitIdx-viewOffset]

	chain, err := a.compactionChain(override, reasoning)
	if err != nil {
		return nil, fmt.Errorf("compaction model: %w", err)
	}

	row := a.newCompactionRow()

	// The summarizer that is the session's own model reads the conversation as
	// the turn sent it, so the provider serves the whole head out of the prompt
	// cache it has just written (compact_cached.go). Nothing is deduplicated on
	// that path and no pass is planned: rewriting the head would cost the cache
	// the very bytes this exists to reuse, and a head that is the beginning of a
	// request the provider accepted fits one request by construction.
	summary, modelID, cached := a.cachedFold(ctx, chain, cachedFoldSpec{
		Window:           visible,
		Cut:              splitIdx - viewOffset,
		Instructions:     instructions,
		EarlierSummaries: len(blocks) > 0,
		Reasoning:        reasoning,
	})
	steps := 1
	if !cached {
		// A cancelled call answers like any other that did not produce a
		// summary, and the flattened fold would pay for the dedupe and one more
		// provider call before it reported the same cancellation.
		if err := ctx.Err(); err != nil {
			row.failed(err)
			return nil, err
		}
		summary, modelID, steps, err = a.foldFlattened(ctx, chain, visible[:len(blocks)], head, instructions, row.step)
		if err != nil {
			row.failed(err)
			return nil, err
		}
	}
	a.compactionOutcomeLog(cached, modelID, steps)

	// A cut inside the turn takes the prompt out of the window with the steps,
	// so the row that replaces them begins with it (the prompt's pictures stay
	// in the transcript; they are not copied onto the row).
	summaryRow := session.NewCompactionBlockMessage(summary, modelID, len(blocks) > 0)
	if prefix != "" {
		summaryRow = session.NewInTurnCompactionSummaryMessage(prefix, summary, modelID)
		summaryRow.CompactionBlock = true
	}
	a.state.InsertCompactionSummary(splitIdx+archiveOffset, summaryRow)
	// The chain grows by a row per compaction; one that outgrew its share of the
	// window keeps its first row and merges the next ones. Failure leaves the
	// chain as it was and the compaction done.
	merged, mergeErr := a.mergeChain(ctx, chain, mergeInstructions, reasoning, row)
	if mergeErr != nil {
		a.log.Warn("compaction could not merge summaries after the first; the chain stays as it is", "error", mergeErr)
	}
	// The history the provider had cached changes from the new block on, which
	// makes this the moment to read the standing rules again: an AGENTS.md or
	// a rule file edited since the session started reaches the next system
	// prompt, and a rule the summary folded away comes back with the next
	// tool call or mention that matches it.
	a.rereadRules()
	a.clearProviderInputTokens()
	a.refreshConversationContextUsage(true)
	a.runPostCompactHooks(ctx, mode, trigger, summary)

	res := &CompactionResult{
		Summary:           summary,
		CompactedMessages: len(head),
		KeptMessages:      len(msgs) - splitIdx,
		Model:             modelID,
		Steps:             steps,
	}
	if plan != nil && !plan.regular {
		res.InTurn, res.KeptSteps = true, plan.keptSteps
	}
	res.MergedSummaries = merged
	if mergeErr != nil {
		res.MergeError = mergeErr.Error()
	}
	row.done(compactionOutcomeText(res))
	return res, nil
}

// compactionOutcomeText is the one line every surface says about a finished
// compaction: the transcript row, the /compact answer and the compact_context
// tool result.
func compactionOutcomeText(res *CompactionResult) string {
	if res == nil {
		return ""
	}
	text := fmt.Sprintf("Context compacted: %d message(s) summarized, %d kept verbatim.",
		res.CompactedMessages, res.KeptMessages)
	if res.InTurn {
		text = fmt.Sprintf("Context compacted inside the current turn: %d message(s) summarized, %d kept verbatim. The request being answered starts the summary.",
			res.CompactedMessages, res.KeptMessages)
	}
	if res.Model != "" {
		text += fmt.Sprintf(" Summarizer: %s.", res.Model)
	}
	if res.Steps > 1 {
		text += fmt.Sprintf(" The history did not fit one summarization request, so it was folded in %d passes.", res.Steps)
	}
	if res.MergedSummaries > 0 {
		text += fmt.Sprintf(" %d adjacent summaries were merged into one.", res.MergedSummaries)
	}
	if res.MergeError != "" {
		text += " The selected summaries remain separate because the merge failed: " + res.MergeError
	}
	return text
}

// compactFromTool is the Env.CompactSession hook behind the compact_context
// tool. The model asking for a compaction is a manual one: it asked for the
// history it can see to be folded, so the fold goes as far as /compact does.
func (a *Agent) compactFromTool(ctx context.Context, req tooling.CompactRequest) (string, error) {
	res, err := a.CompactSession(ctx, CompactOptions{
		Instructions: req.Instructions,
		Model:        req.Model,
		Force:        true,
		FromTool:     true,
	})
	switch {
	case errors.Is(err, ErrNothingToCompact):
		return "Nothing to compact: there is no earlier conversation to summarize yet, or nothing new since the last compaction.", nil
	case errors.Is(err, ErrCompactionDisabled):
		return "", err
	case err != nil:
		return "", err
	}
	return compactionOutcomeText(res), nil
}

// CompactCommandName is the built-in slash command that triggers compaction.
const CompactCommandName = "compact"

// CompactCommandDescription is shown in slash-command catalogs.
const CompactCommandDescription = "Summarize older conversation history to free context; recent turns stay verbatim"

// compactUsage closes every reply that could not run the command as typed.
const compactUsage = "Usage: /compact --agent or /compact [-m|--model <id>] [-r|--reasoning <level>] [instructions]. --model names the summarizer " +
	"for this one compaction: a configured models[].model, or a part of one that matches exactly one model; --reasoning " +
	"the reasoning level it runs at, one its model offers (default for its own)."

// compactCommandArgs is the parsed form of one /compact invocation.
type compactCommandArgs struct {
	Agent bool
	// Model is the value of --model (-m), as typed.
	Model string
	// Reasoning is the value of --reasoning (-r), as typed.
	Reasoning string
	// ReasoningMissing reports --reasoning with no value after it.
	ReasoningMissing bool
	// Instructions is everything after the options, verbatim.
	Instructions string
	// UnknownOptions are the leading --words the command does not know.
	UnknownOptions []string
	// ModelMissing reports --model with no value after it.
	ModelMissing bool
}

// parseCompactCommand reports whether the prompt text invokes the built-in
// /compact command. Options come first: --model <id> (-m), --reasoning
// <level> (-r), each also as --name=value. The first word that is not an
// option starts the summarizer instructions, which run to the end of the
// prompt untouched, so an instruction may mention an option without being
// read as one.
func parseCompactCommand(text string) (compactCommandArgs, bool) {
	t := strings.TrimSpace(text)
	const cmd = "/" + CompactCommandName
	if t == cmd {
		return compactCommandArgs{}, true
	}
	for _, sep := range []string{" ", "\t", "\n", "\r"} {
		rest, found := strings.CutPrefix(t, cmd+sep)
		if !found {
			continue
		}
		var args compactCommandArgs
		rest = strings.TrimSpace(rest)
		for isCommandOption(rest) {
			var word string
			word, rest = cutCompactWord(rest)
			name, value, inline := strings.Cut(word, "=")
			name = commandOptionName(name)
			if name == "--agent" && !inline && !args.Agent {
				args.Agent = true
				continue
			}
			if name != "--model" && name != "--reasoning" {
				args.UnknownOptions = append(args.UnknownOptions, word)
				continue
			}
			if !inline {
				if rest == "" || isCommandOption(rest) {
					value = ""
				} else {
					value, rest = cutCompactWord(rest)
				}
			}
			if name == "--model" {
				args.Model, args.ModelMissing = value, value == ""
			} else {
				args.Reasoning, args.ReasoningMissing = value, value == ""
			}
		}
		args.Instructions = rest
		return args, true
	}
	return compactCommandArgs{}, false
}

// isCommandOption reports whether text starts with an option word of a
// built-in command: a --word, or the short -m and -r (alone or as -m=value).
// A lone dash or any other -word is text: an instruction may be a list.
func isCommandOption(text string) bool {
	if strings.HasPrefix(text, "--") {
		return true
	}
	word, _ := cutCompactWord(text)
	name, _, _ := strings.Cut(word, "=")
	return name == "-m" || name == "-r"
}

// commandOptionName spells a short option out: -m is --model, -r --reasoning.
func commandOptionName(name string) string {
	switch name {
	case "-m":
		return "--model"
	case "-r":
		return "--reasoning"
	}
	return name
}

// cutCompactWord splits s at its first run of whitespace: the word before it
// and the text after it, trimmed.
func cutCompactWord(s string) (word, rest string) {
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// runCompactCommand executes the built-in /compact command for a prompt turn.
// Manual compaction is forced (folds whatever exists, even a short chat). The
// command text is persisted as a user message so it shows in the transcript; the
// outcome is streamed as one agent message chunk and stored as an assistant
// message. The generated summary is inserted as a compaction row, which the UI
// renders as its own foldout ("what is now in context").
func (a *Agent) runCompactCommand(ctx context.Context, args compactCommandArgs, rawCommand string) (string, error) {
	var res *CompactionResult
	var err error
	usageErr := compactArgsProblem(args)
	var text string
	if usageErr == "" && args.Agent {
		text, err = a.compactACPAgent(ctx, rawCommand)
		if err != nil && !errors.Is(err, ErrCompactionDisabled) {
			return string(acp.StopReasonRefused), err
		}
	} else if usageErr == "" {
		res, err = a.CompactSession(ctx, CompactOptions{Instructions: args.Instructions, Model: args.Model, Reasoning: args.Reasoning, Force: true})
	}
	// An unavailable native command returned above: adding it would change
	// the history the still-live ACP session must match.
	a.addUserCommandMessage(rawCommand)
	switch {
	case usageErr != "":
		text = usageErr + " " + compactUsage
	case errors.Is(err, ErrCompactionModel):
		// A name that matches no model, or several: say which models there
		// are. Nothing was compacted and nothing failed, so the turn ends.
		text = "Nothing was compacted: " + strings.TrimPrefix(err.Error(), ErrCompactionModel.Error()+": ") + ". " + compactUsage
	case errors.Is(err, ErrNothingToCompact):
		text = "Nothing to compact: there is no earlier conversation to summarize yet, or nothing new since the last compaction."
	case errors.Is(err, ErrCompactionDisabled):
		text = "Compaction is disabled in the configuration (compaction.enable: false)."
	case err != nil:
		return string(acp.StopReasonRefused), err
	case !args.Agent:
		text = compactionOutcomeText(res)
	}
	_ = a.server.SendSessionUpdate(a.state.GetID(), acp.MessageChunkUpdate{
		SessionUpdate: acp.UpdateTypeAgentMessageChunk,
		Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: text},
	})
	a.state.AddMessage(llm.Message{
		Role:      llm.RoleAssistant,
		Content:   text,
		Model:     a.state.EffectiveModelID(a.cfg),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	if !args.Agent {
		a.refreshConversationContextUsage(true)
	}
	return string(acp.StopReasonEndTurn), nil
}

// compactACPAgent uses the normal ACP session and journal. No fallback
// provider or local summarizer should interpret the command as a task.
func (a *Agent) compactACPAgent(ctx context.Context, rawCommand string) (string, error) {
	if !a.cfg.Compaction.IsEnabled() {
		return "", ErrCompactionDisabled
	}
	mode := a.state.EffectiveMode()
	transport, err := a.getProvider(mode)
	if err != nil {
		return "", err
	}
	if !transport.agent || transport.mayFallback {
		return "", fmt.Errorf("/compact --agent requires an ACP model without fallback")
	}
	conv := a.providerConversation(mode, nil)
	conv.CompactAgent = true
	messages := append(a.buildMessages(""), llm.Message{Role: llm.RoleUser, Content: rawCommand})
	result, err := transport.provider.Complete(llm.WithConversation(ctx, conv), messages, nil)
	if err != nil {
		return "", err
	}
	return result.Content, nil
}

// compactArgsProblem is what is wrong with the options of a /compact as typed,
// or the empty string.
func compactArgsProblem(args compactCommandArgs) string {
	var problems []string
	if args.Agent && (args.Model != "" || args.Reasoning != "" || args.Instructions != "") {
		problems = append(problems, "--agent takes no other options or instructions.")
	}
	if len(args.UnknownOptions) > 0 {
		problems = append(problems, "Unknown option: "+strings.Join(args.UnknownOptions, ", ")+".")
	}
	if args.ModelMissing {
		problems = append(problems, "--model needs a model id.")
	}
	if args.ReasoningMissing {
		problems = append(problems, "--reasoning needs a level.")
	}
	return strings.Join(problems, " ")
}

// addUserCommandMessage persists the raw text of a built-in slash command
// (/compact, /plugin, /export) as a user message so it appears in the transcript like any
// other user input, instead of vanishing when the client reconciles with the
// server snapshot.
func (a *Agent) addUserCommandMessage(text string) {
	a.state.AddMessage(llm.Message{
		Role:      llm.RoleUser,
		Content:   text,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

// onlyCompactCommands reports a run of rows that holds nothing but /compact
// commands, each followed by its one-line answer (runCompactCommand).
func onlyCompactCommands(rows []llm.Message) bool {
	if len(rows) == 0 {
		return false
	}
	for i := 0; i < len(rows); i++ {
		if rows[i].Role != llm.RoleUser {
			return false
		}
		if _, ok := parseCompactCommand(rows[i].Content); !ok {
			return false
		}
		if i+1 < len(rows) && rows[i+1].Role == llm.RoleAssistant && len(rows[i+1].ToolCalls) == 0 {
			i++
		}
	}
	return true
}

// maybeAutoCompact runs compaction when the estimated context usage reached
// compaction.threshold_percent of the session's context window (contextWindow:
// max_context_tokens, the provider's reported window, or the default - the
// window the web UI ring shows). It is fail-open: any error (including
// nothing-to-compact right after a previous compaction) leaves the turn
// running uncompacted. Returns true when history was compacted and the
// outgoing message slice must be rebuilt.
func (a *Agent) maybeAutoCompact(ctx context.Context, afterProjection ...func() int) bool {
	rs, ok := a.state.(rulesState)
	if !ok {
		return false
	}
	b := rs.GetLastContextBreakdown()
	if b == nil || b.EstimatedTotal <= 0 {
		return false
	}
	model := a.state.EffectiveModelID(a.cfg)
	return a.maybeAutoCompactRoute(ctx, model, routeContextTokens(b, model), afterProjection...)
}

// For canonical input, the previous measurement is useful only on the same
// model and wire shape. An append-only projection is its own estimate.
func routeContextTokens(b *session.ContextBreakdown, model string) int {
	return b.WindowUsage(model)
}

func (a *Agent) autoCompactLimit(model string) (window int, source string, limit int) {
	if !a.cfg.Compaction.IsAutoEnabled() || a.cfg.ModelRunsACPAgent(model) {
		return 0, "", 0 // ACP uses usage_update, not the local context estimate.
	}
	window, source = a.contextWindowFor(model)
	return window, source, (window*a.cfg.Compaction.EffectiveThresholdPercent() + 99) / 100
}

func (a *Agent) maybeAutoCompactRoute(ctx context.Context, model string, used int, afterProjection ...func() int) bool {
	window, source, limit := a.autoCompactLimit(model)
	if limit <= 0 || used < limit {
		return false
	}
	comp := &a.cfg.Compaction
	scale := a.providerScaleFor(model)
	res, err := a.CompactSession(ctx, CompactOptions{})
	if errors.Is(err, ErrNothingToCompact) && !a.inTurnFoldSpent {
		// No earlier turn to fold: the window holds the turn being answered and
		// nothing else, so the turn's own earlier steps are what there is.
		res, err = a.CompactSession(ctx, CompactOptions{InTurn: true, LimitTokens: window, providerScale: scale})
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrNothingToCompact):
			// Over the threshold with only the prompt being answered and its
			// latest step in the window: said once per turn, not before every
			// step of it.
			if !a.autoCompactSkipLogged {
				a.autoCompactSkipLogged = true
				a.log.Info("auto-compaction skipped: no earlier turn and no earlier step of this turn to fold, the prompt being answered and its latest step stay verbatim",
					"contextTokens", used,
					"contextWindow", window,
					"contextWindowSource", source,
					"thresholdPercent", comp.EffectiveThresholdPercent())
			}
		case errors.Is(err, ErrCompactionBlocked):
			a.log.Info("auto-compaction vetoed by a hook; continuing uncompacted", "error", err)
		default:
			a.log.Warn("auto-compaction failed; continuing uncompacted", "error", err)
		}
		return false
	}
	after := 0
	if len(afterProjection) != 0 {
		after = afterProjection[0]()
	}
	if res.InTurn {
		if after <= 0 {
			after = a.inTurnRequestTokens(scale)
		}
		a.log.Info("auto-compacted the turn in progress",
			"contextTokens", used,
			"contextWindow", window,
			"contextWindowSource", source,
			"thresholdPercent", comp.EffectiveThresholdPercent(),
			"keptSteps", res.KeptSteps,
			"compactedMessages", res.CompactedMessages,
			"keptMessages", res.KeptMessages,
			"requestTokensAfter", after)
		if after*100 >= comp.EffectiveThresholdPercent()*window {
			// The fold could not bring the request under the threshold (what
			// every request carries besides the conversation, or the latest
			// step, is too large for the window): the next step would fold
			// again, a summarizer call per step. The rest of the turn is left
			// to the recovery from a refused request.
			a.inTurnFoldSpent = true
			a.log.Info("in-turn compaction left the request over the threshold; no more automatic folds this turn",
				"requestTokensAfter", after,
				"thresholdPercent", comp.EffectiveThresholdPercent(),
				"contextWindow", window)
		}
		return true
	}
	a.log.Info("auto-compacted session context",
		"contextTokens", used,
		"contextWindow", window,
		"contextWindowSource", source,
		"thresholdPercent", comp.EffectiveThresholdPercent(),
		"compactedMessages", res.CompactedMessages,
		"keptMessages", res.KeptMessages)
	return true
}

// compactionCandidate is one summarizer of the chain a compaction may use.
type compactionCandidate struct {
	provider llm.Provider
	modelID  string
	merge    *mergeRun // shared across passes and fallback models of a merge only
}

// compactionChain is the summarizers a compaction tries, in order: the model
// named for this one call (override, already resolved to a models[].model),
// compaction.model (or the session's model when it is unset), then
// compaction.fallback_models, then the session's own model as the last resort.
// A model that names nothing configured, or whose provider cannot be built, is
// left out rather than failing the chain - a compaction is what a session out
// of room has left, and one bad entry must not be the end of it (issue #247).
// The error is returned only when nothing in the chain resolves.
func (a *Agent) compactionChain(override, reasoning string) ([]compactionCandidate, error) {
	sessionModel := a.state.EffectiveModelID(a.cfg)
	configured := strings.TrimSpace(a.cfg.Compaction.Model)
	if configured == "" {
		configured = sessionModel
	}
	wanted := []string{override, configured}
	for _, m := range a.cfg.Compaction.FallbackModels {
		wanted = append(wanted, strings.TrimSpace(m))
	}
	wanted = append(wanted, sessionModel)

	mk := a.providerFactory
	if mk == nil {
		mk = llm.NewProvider
	}
	var out []compactionCandidate
	seen := make(map[string]bool, len(wanted))
	var firstErr error
	for _, modelID := range wanted {
		if modelID == "" || seen[modelID] {
			continue
		}
		seen[modelID] = true
		rm, err := a.cfg.ResolveLLM(modelID)
		if err == nil && (rm.ProviderType == "acp" || rm.ProviderType == config.CursorProviderType) {
			// A local ACP agent answers inside a session only and would run
			// the summary request as a task with its own tools.
			err = fmt.Errorf("model %q runs an acp agent, which cannot summarize; set compaction.model to a model of another type", modelID)
		}
		if err == nil {
			in := a.llmProviderInput(rm)
			if in.Type == "codex" || (in.Type == "openai" && in.Responses.UseAPI) {
				// The flattened transcript is not a continuation of the turn.
				// cachedFold instead rebuilds from the saved turn input.
				in.SessionID = ""
			}
			// The level asked for goes to every model of the chain that
			// offers it; a fallback that does not runs at its own.
			if reasoning != "" && offersReasoning(a.cfg, modelID, reasoning) {
				in.ReasoningEffort = reasoning
			}
			var provider llm.Provider
			provider, err = mk(in)
			if err == nil {
				out = append(out, compactionCandidate{provider: provider, modelID: modelID})
				continue
			}
		}
		if firstErr == nil {
			firstErr = err
		}
		a.log.Warn("compaction summarizer unavailable; trying the next one", "model", modelID, "error", err)
	}
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("no model configured: set agent.model in config.yaml or pass a model explicitly")
	}
	return out, nil
}

// lastToolCallMessageIndex is the index of the last assistant message that
// carries tool calls, or -1.
func lastToolCallMessageIndex(msgs []llm.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == llm.RoleAssistant && len(msgs[i].ToolCalls) > 0 {
			return i
		}
	}
	return -1
}

// renderCompactionMessage is one transcript entry as the summarizer reads it.
// Tool calls are rendered as labeled lines so it sees what happened without
// replaying structured calls. The empty string is an entry that carries
// nothing to summarize.
func renderCompactionMessage(m llm.Message, evidence *llm.AgentEvidenceBudget) string {
	if m.PlanDocument != nil && strings.TrimSpace(m.Content) == "" && len(m.ToolCalls) == 0 && len(m.AgentTools) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(string(m.Role))
	if m.CompactionSummary {
		b.WriteString(" (earlier summary)")
	}
	b.WriteString(":\n")
	if strings.TrimSpace(m.Content) != "" {
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	for _, tc := range m.ToolCalls {
		fmt.Fprintf(&b, "[tool call] %s %s\n", tc.Name, tc.InputJSON)
	}
	evidence.Write(&b, m.AgentTools)
	b.WriteString("\n")
	return b.String()
}

// earlierSummariesCutMarker stands in for the oldest summary rows the
// summarizer's request has no room for; its one verb is how many were left out.
const earlierSummariesCutMarker = "[%d earlier summaries left out of this request for room]"

// renderEarlierSummaries is the text of the summary rows of the chain, oldest
// first, as the summarizer reads them ahead of the transcript it folds, within
// maxTokens: the newest rows in a row, as many as fit whole, the rest left out
// (a later row may correct an earlier one, so none is skipped over), and a
// newest row larger than maxTokens on its own cut in the middle. The chain
// itself is not touched.
func renderEarlierSummaries(rows []llm.Message, maxTokens int) string {
	var parts []string
	used, left := 0, 0
	for i := len(rows) - 1; i >= 0; i-- {
		s := strings.TrimSpace(rows[i].Content)
		if s == "" {
			continue
		}
		n := session.EstimateContextTokens(s)
		switch {
		case left > 0:
			left++
		case used+n <= maxTokens:
			parts = append(parts, s)
			used += n
		case len(parts) == 0:
			parts = append(parts, elideToTokens(s, maxTokens))
			used = maxTokens
		default:
			left++
		}
	}
	if left > 0 {
		parts = append(parts, fmt.Sprintf(earlierSummariesCutMarker, left))
	}
	slices.Reverse(parts)
	return strings.Join(parts, "\n\n---\n\n")
}

// renderCompactionTranscript is the whole run of messages the summarizer reads
// in one call.
func renderCompactionTranscript(msgs []llm.Message) string {
	var b strings.Builder
	var evidence llm.AgentEvidenceBudget
	for _, m := range msgs {
		b.WriteString(renderCompactionMessage(m, &evidence))
	}
	return b.String()
}

// buildCompactionRequest flattens the head of the conversation into a single
// summarization request.
func buildCompactionRequest(head []llm.Message, instructions string) []llm.Message {
	return compactionRequest("", "", renderCompactionTranscript(head), instructions)
}

// compactionRequest is one summarization call: the summary of everything
// folded so far (empty on a single-pass compaction and on the first pass of a
// multi-step one) followed by the next run of transcript. carry travels as
// part of the same user message so a provider that caches by prefix is not
// asked to keep a message that changes every pass.
func compactionRequest(earlier, carry, body, instructions string) []llm.Message {
	var b strings.Builder
	if strings.TrimSpace(earlier) != "" {
		b.WriteString("The conversation was compacted before. The summaries written then stay in the context as they are, ")
		b.WriteString("and the summary you write is read after them. They are here for reference only: do not repeat what they say, ")
		b.WriteString("summarize only the transcript below, and refer to them where the transcript builds on them.\n\n<earlier-summaries>\n")
		b.WriteString(earlier)
		b.WriteString("\n</earlier-summaries>\n\n")
	}
	if strings.TrimSpace(carry) != "" {
		b.WriteString("This conversation is being summarized in several passes because it does not fit one request. ")
		b.WriteString("Below is the summary of everything before this point, then the next part of the transcript. ")
		b.WriteString("Answer with one summary that covers both, in the same format.\n\n<summary-so-far>\n")
		b.WriteString(carry)
		b.WriteString("\n</summary-so-far>\n\n<transcript>\n")
	} else {
		b.WriteString("Summarize the following conversation transcript.\n\n<transcript>\n")
	}
	b.WriteString(body)
	b.WriteString("</transcript>")
	if s := strings.TrimSpace(instructions); s != "" {
		b.WriteString("\n\nAdditional instructions from the user for this summary:\n")
		b.WriteString(s)
	}
	return []llm.Message{
		{Role: llm.RoleSystem, Content: prompts.WithIdentity(compactionSystemPrompt)},
		{Role: llm.RoleUser, Content: b.String()},
	}
}

// withGoalSummaryInstructions adds the session's active goal to what the
// summarizer is asked to keep.
func withGoalSummaryInstructions(state SessionState, instructions string) string {
	st := sessionStatePtr(state)
	if st == nil {
		return instructions
	}
	goal := st.GetGoal()
	if !goal.Active() {
		return instructions
	}
	note := "The session has an active goal the next turns keep working toward: " + goal.Objective +
		"\nKeep in the summary, under its own heading, what has been done toward that goal (with the evidence: files, commands and their results), what is still open, and what failed and why."
	if strings.TrimSpace(instructions) == "" {
		return note
	}
	return instructions + "\n\n" + note
}

func (a *Agent) compactionReasoning(override, level string) (string, error) {
	return CompactionReasoning(a.cfg, a.state, override, level)
}

// CompactionReasoning checks the --reasoning of a /compact against the model
// that writes the summary: override (a configured models[].model, already
// matched), else compaction.model, else the session's. "default" and empty
// leave the model at its own level. The HTTP endpoint calls it to refuse a
// level before it admits the session, with st nil while override or
// compaction.model names the summarizer.
func CompactionReasoning(cfg *config.Config, st SessionState, override, level string) (string, error) {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" || level == config.ReasoningDefault {
		return "", nil
	}
	model := override
	if model == "" {
		model = strings.TrimSpace(cfg.Compaction.Model)
	}
	if model == "" && st != nil {
		model = st.EffectiveModelID(cfg)
	}
	choices := cfg.ReasoningChoicesFor(cfg.FindModelEntry(model))
	if len(choices) == 0 {
		return "", fmt.Errorf("model %q offers no reasoning levels", model)
	}
	if !offersReasoning(cfg, model, level) {
		return "", fmt.Errorf("reasoning %q is not offered by model %q (offered: %s, default)", level, model, strings.Join(choices, ", "))
	}
	return level, nil
}

// offersReasoning reports whether model offers level.
func offersReasoning(cfg *config.Config, model, level string) bool {
	for _, c := range cfg.ReasoningChoicesFor(cfg.FindModelEntry(model)) {
		if c == level {
			return true
		}
	}
	return false
}
