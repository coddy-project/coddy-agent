package agent

// Context overflow protection: prune superseded tool results from the LLM
// projection. This is a projection over the message slice sent to the model -
// the persisted session transcript is never rewritten. Three families go through
// it:
//
//   - read pages and grep results survive only while they are "fresh" (inside the
//     recent working window of results), were marked useful (keep:true on the
//     call, or a keep_result pin), and have not been made stale by a later write
//     to a file they covered;
//   - the listings of glob, print_tree, websearch and webfetch survive only
//     inside the last listingKeepRecentSteps steps that hold one - a step is the
//     assistant message that issued a batch of calls with every result of that
//     batch, so a fan-out of ten parallel calls is one step - and, for glob and
//     print_tree, until a write lands under the folder they listed. They have no
//     pins;
//   - large command outputs can be restored by reference, never by rerunning.
//
// Everything else collapses to a short placeholder that keeps the
// tool_call/tool_result pairing valid for the provider: role, tool call id and
// position of every message stay as they were, only the text of the result moves.

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

// listingTools are the read-only listing tools whose results are evicted
// besides read and grep. A result of theirs can be asked for again by repeating
// the call and says nothing the call does not. run_command and MCP tools are
// deliberately not here: a shell command or a remote server may not give the
// same answer twice, or may have changed something by running, so a placeholder
// would withhold what cannot be fetched again.
var listingTools = map[string]bool{"glob": true, "print_tree": true, "websearch": true, "webfetch": true}

// listingKeepRecentSteps is how many of the latest steps that hold a listing
// result keep all of those results intact. Counting steps rather than results
// keeps one fan-out of parallel calls from filling the window by itself.
const listingKeepRecentSteps = 3

const (
	commandMinBytes  = 8 << 10
	commandKeepSteps = 2
)

// resultEvictionBatch is how many results leave the working window at once.
// Collapsing one result per step rewrites the replayed history at every step,
// and a provider caches a request by its prefix: each collapse costs the cached
// copy of everything behind it, which is the whole working window the model is
// reasoning in. Candidates therefore leave in batches, and between two
// boundaries the projection is the same bytes, so the only thing a batch costs
// is up to this many results carried a little longer than the window asks.
const resultEvictionBatch = 4

// resultEvictionOptions configures pruneToolResults.
type resultEvictionOptions struct {
	Enabled        bool
	KeepRecent     int // most recent evictable read/grep results left intact (working window)
	MinResultBytes int // results at or below this size are never candidates
	CWD            string
	// ListingTools names the read-only listing tools evicted besides read and
	// grep (listingTools). Empty evicts read and grep only.
	ListingTools map[string]bool
	// KeepRecentSteps is how many of the latest steps that hold a listing
	// result keep all of those results intact (listingKeepRecentSteps). A value
	// below 1 behaves as 1: the latest such step always keeps its results, so a
	// listing the model has just asked for reaches it instead of being collapsed
	// in the next request and asked for again.
	KeepRecentSteps int
	// Batch is how many candidates leave the working window at once
	// (resultEvictionBatch, which is what the agent asks for). Below 2 every
	// candidate leaves on its own, which is the window taken literally and what
	// a test of the window alone wants.
	Batch int
	// StaleReadGrepOnly skips age eviction of reads and greps and requires
	// recorded paths for both the observation and the write. It does not
	// change the separate listing policy.
	StaleReadGrepOnly bool
	commandRecovery   bool
	deferFirstBatch   bool
	counts            *evictionCounts
}

// evictionOptions reads the effective result-eviction settings for this agent.
func (a *Agent) evictionOptions() resultEvictionOptions {
	re := &a.cfg.Compaction.ResultEviction
	return resultEvictionOptions{
		Enabled:         re.IsEnabled(),
		KeepRecent:      re.EffectiveKeepRecent(),
		MinResultBytes:  re.EffectiveMinResultBytes(),
		CWD:             a.state.GetCWD(),
		ListingTools:    listingTools,
		KeepRecentSteps: listingKeepRecentSteps,
		Batch:           resultEvictionBatch,
	}
}

// prunedForLLM applies eviction only to the provider-visible replay. Stale
// reads and greps collapse immediately after a write. Age eviction waits when
// there is room, since rewriting an old result invalidates the cached prefix
// from that point onward.
func (a *Agent) prunedForLLM(msgs []llm.Message) []llm.Message {
	return a.projectToolResults(msgs, nil, nil)
}

func (a *Agent) projectToolResults(msgs []llm.Message, diag *evictionProjection, replay *session.TurnSend) []llm.Message {
	opt := a.evictionOptions()
	if !opt.Enabled {
		if diag != nil {
			diag.readGrep.record(false, "disabled", 0, "")
			diag.listing.record(false, "disabled", 0, "")
		}
		return msgs
	}
	if diag == nil {
		opt.StaleReadGrepOnly = !a.evictionDue(msgs)
	} else {
		opt.StaleReadGrepOnly = !a.readGrepEvictionDue(msgs, &diag.readGrep)
		opt.counts = &diag.counts
	}
	if !opt.StaleReadGrepOnly {
		opt.deferFirstBatch = a.deferFirstResultBatch(replay)
	}
	var listing *evictionGate
	if diag != nil {
		listing = &diag.listing
	}
	if !a.listingEvictionGate(msgs, listing) {
		opt.ListingTools = nil
	} else if replay != nil {
		opt.commandRecovery = offersTool(replay.Tools, "keep_result")
	} else if t := a.evictionTransport; t != nil {
		opt.commandRecovery = t.commandRecovery
	}
	return pruneToolResults(msgs, opt)
}

// A conservative local estimate can already be past the fold threshold while
// the measured prefix still fits. Give that prefix one batch to reach a cached
// fold instead of invalidating it twice. Never enlarge subsequent batches.
func (a *Agent) deferFirstResultBatch(replay *session.TurnSend) bool {
	c := &a.cfg.Compaction
	if a.evictionForced || !c.IsAutoEnabled() || c.ResultEviction.KeepRecent != nil || c.ResultEviction.StartPercent != nil {
		return false
	}
	model := a.state.EffectiveModelID(a.cfg)
	if model == "" || c.Model != "" && c.Model != model {
		return false
	}
	if t := a.evictionTransport; t != nil && (t.mayFallback || t.model != model || llm.SupportsAppendOnlyResponses(t.provider)) {
		return false
	}
	window := a.resultEvictionWindow()
	var input, estimate int
	if replay != nil {
		// The reply can cross the fold threshold. Rebuild the summary with
		// the measurement available before that request, not after it.
		if replay.EvictedResults || replay.AppendOnlyRuntime || replay.ResponsesProjection.Valid() || window <= 0 {
			return false
		}
		input, estimate = replay.PreviousInputTokens, replay.PreviousEstimateTokens
	} else if b := a.previousPrefixMeasurement(model, window); b != nil {
		input, estimate = b.ProviderInputTokens, b.ProviderEstimateTokens
	}
	limit := (window*c.EffectiveThresholdPercent() + 99) / 100
	return input > 0 && input >= (window+1)/2 && estimate >= limit && input < limit
}

// listingEvictionDue retains the listing policy: measure against the ordinary
// resolved window (including its default), even when that window is not
// reliable enough to defer age eviction of reads and greps.
func (a *Agent) listingEvictionDue(msgs []llm.Message) bool {
	return a.listingEvictionGate(msgs, nil)
}

func (a *Agent) listingEvictionGate(msgs []llm.Message, diag *evictionGate) bool {
	if a.evictionForced {
		return diag.record(true, "forced", 0, "")
	}
	start := a.cfg.Compaction.ResultEviction.EffectiveStartPercent()
	if start <= 0 {
		return diag.record(true, "eager", 0, "")
	}
	window, source := a.contextWindow()
	return a.evictionThreshold(msgs, diag, start, window, source)
}

// evictionEstimate measures the unpruned conversation plus the last known
// overhead. The send boundary prepends the system prompt, which that overhead
// already counts; the compaction helper projects history without it.
func (a *Agent) evictionEstimate(msgs []llm.Message) int {
	if len(msgs) > 0 && msgs[0].Role == llm.RoleSystem {
		msgs = msgs[1:]
	}
	readsImages := a.modelReadsImages()
	if t := a.evictionTransport; t != nil {
		readsImages = a.acceptedModelReadsImages(t.model)
	}
	return a.requestOverhead() + conversationTokens(msgs, readsImages)
}

// evictionDue reports whether the conversation has grown far enough into the
// model's context window for eviction to be worth the cache it costs. It is
// measured on the unpruned messages so eviction itself cannot push the estimate
// back below the threshold and restore an evicted result in the next request.
func (a *Agent) evictionDue(msgs []llm.Message) bool {
	return a.readGrepEvictionDue(msgs, nil)
}

func (a *Agent) readGrepEvictionDue(msgs []llm.Message, diag *evictionGate) bool {
	re := &a.cfg.Compaction.ResultEviction
	if !re.IsEnabled() {
		return diag.record(false, "disabled", 0, "")
	}
	if a.evictionForced {
		// The provider refused this turn's request as too large: the cache the
		// gate protects is moot (react.go, recoverFromContextOverflow).
		return diag.record(true, "forced", 0, "")
	}
	start := re.EffectiveStartPercent()
	if start <= 0 {
		return diag.record(true, "eager", 0, "")
	}
	window := a.resultEvictionWindow()
	source := ""
	if window > 0 {
		source = session.ContextWindowFromConfig
	}
	return a.evictionThreshold(msgs, diag, start, window, source)
}

func (a *Agent) resultEvictionWindow() int {
	if t := a.evictionTransport; t != nil {
		return t.evictionWindow
	}
	// Projections outside a live turn are estimates, not a send boundary.
	if ent := a.cfg.FindModelEntry(a.state.EffectiveModelID(a.cfg)); ent != nil {
		return ent.MaxContextTokens
	}
	return 0
}

// evReadResult is a read tool result eligible for eviction.
type evReadResult struct {
	msgIdx        int
	path          string // absolute
	observedPaths *[]string
	start         int  // effective 1-based start line
	end           int  // inclusive end line; 0 means to EOF (no limit)
	ranged        bool // the call passed offset/limit (a windowed page)
	keep          bool
}

// evListing is a glob, print_tree, websearch or webfetch result eligible for
// eviction.
type evListing struct {
	msgIdx int
	step   int    // position of the assistant message that issued the call
	tool   string // the tool's name
	// root is the absolute folder a glob or print_tree listed; a write at or
	// around it makes the listing stale. Empty for the web tools: what a search
	// or a page said does not change with the workspace.
	root  string
	label string // glob pattern, search query or URL, for the placeholder
	lines int    // lines in the original result
}

// pendingCall is a tool call whose result has not been read yet, with the
// position of the assistant message that issued it: that message is its step.
type pendingCall struct {
	call llm.ToolCall
	step int
}

// listingLabelMax caps the pattern, query or URL a placeholder repeats, so
// replacing a result never costs a result of its own.
const listingLabelMax = 80

// evGrepResult is a grep tool result eligible for eviction.
type evGrepResult struct {
	msgIdx        int
	pattern       string
	searchPath    string // absolute; the search root
	keep          bool
	observedPaths *[]string
	outPaths      map[string]struct{} // absolute paths appearing in the output
}

type evReadPin struct {
	msgIdx int
	path   string
	start  int
	end    int
	whole  bool // no range: pins the whole file
}

type evGrepPin struct {
	msgIdx     int
	pattern    string
	searchPath string // "" matches any search path
}

type evWrite struct {
	msgIdx   int
	path     string // absolute
	observed bool
}

// grepLineRe captures the leading "path:line:" of a grep record. The non-greedy
// path group tolerates Windows drive letters ("C:\x:12:content").
var grepLineRe = regexp.MustCompile(`(?m)^(.+?):(\d+):`)

// pinCommandResult only records a pin for an active, previously produced row.
// A pin never fetches a transcript by ID, reads a file or executes a command.
func (a *Agent) pinCommandResult(id string) error {
	if id == "" {
		return fmt.Errorf("keep_result: missing command_id")
	}
	msgs := a.state.GetMessages()
	_, tail := session.LLMWindow(msgs)
	// A previous pin can itself survive the fold that removed its target.
	// Only accept a result paired with an earlier run_command call.
	pending := make(map[string]bool)
	for i := tail; i < len(msgs); i++ {
		m := &msgs[i]
		if m.Role == llm.RoleAssistant {
			for _, tc := range m.ToolCalls {
				pending[tc.ID] = tc.Name == "run_command"
			}
		}
		if m.Role != llm.RoleTool {
			continue
		}
		if pending[m.ToolCallID] && m.CommandResultID == id && len(m.Content) >= commandMinBytes && len(m.ImageParts) == 0 {
			a.callCommandPin = id
			return nil
		}
		delete(pending, m.ToolCallID)
	}
	return fmt.Errorf("keep_result: unknown or expired command_id in this session")
}

// pruneToolResults returns history with superseded tool results
// collapsed to placeholders. It never mutates the input slice (copy-on-write) and
// returns it unchanged when eviction is disabled or nothing qualifies.
func pruneToolResults(history []llm.Message, opt resultEvictionOptions) []llm.Message {
	if !opt.Enabled || len(history) == 0 {
		return history
	}

	var reads []evReadResult
	var greps []evGrepResult
	var listings []evListing
	type commandResult struct{ msgIdx, step int }
	var commands []commandResult
	commandPins := make(map[string]int)
	var readPins []evReadPin
	var grepPins []evGrepPin
	var writes []evWrite
	pendingCalls := make(map[string]pendingCall)

	for i := range history {
		m := history[i]
		// Track calls in message order so providers that reuse IDs on later turns
		// cannot relabel an earlier result during projection.
		for _, tc := range m.ToolCalls {
			if id := strings.TrimSpace(tc.ID); id != "" {
				pendingCalls[id] = pendingCall{call: tc, step: i}
			}
			if tc.Name == "keep_result" {
				addKeepResultPin(i, tc.InputJSON, opt.CWD, &readPins, &grepPins)
			}
		}
		if m.Role != llm.RoleTool {
			continue
		}
		pending, ok := pendingCalls[m.ToolCallID]
		if !ok {
			continue
		}
		call := pending.call
		delete(pendingCalls, m.ToolCallID)
		directWrite := filesystemWriteTool(call.Name)
		if directWrite || call.Name == "run_evals_tool" {
			if m.FileMutationPaths != nil {
				for _, p := range *m.FileMutationPaths {
					if filepath.IsAbs(p) {
						writes = append(writes, evWrite{msgIdx: i, path: p, observed: true})
					}
				}
			} else if directWrite && (!opt.StaleReadGrepOnly || len(opt.ListingTools) != 0) && writeResultSucceeded(m.Content) {
				for _, p := range writeTargets(call.Name, call.InputJSON, opt.CWD) {
					writes = append(writes, evWrite{msgIdx: i, path: p})
				}
			}
		}
		if opt.commandRecovery && call.Name == "keep_result" && m.CommandResultID != "" {
			// Only a successful tool result carries the validated pin. A refused
			// call or a hook replacement is not evidence that the tool ran.
			commandPins[m.CommandResultID] = pending.step
		}
		// Skip tiny results: not worth a placeholder, and they do not consume the
		// working-window budget. A picture a read showed counts with its bytes:
		// its text is one line, and the picture is what fills the context.
		if resultBytes(m) <= opt.MinResultBytes {
			continue
		}
		switch call.Name {
		case "run_command":
			if opt.commandRecovery && m.CommandResultID != "" && len(m.Content) >= commandMinBytes && len(m.ImageParts) == 0 {
				commands = append(commands, commandResult{msgIdx: i, step: pending.step})
			}
		case "read":
			r := parseReadResult(i, call.InputJSON, opt.CWD)
			r.observedPaths = m.FileObservationPaths
			reads = append(reads, r)
		case "grep":
			g := parseGrepResult(i, call.InputJSON, m.Content, opt.CWD, m.FileObservationPaths)
			greps = append(greps, g)
		default:
			if opt.ListingTools[call.Name] {
				listings = append(listings, parseListingResult(i, pending.step, call, m.Content, opt.CWD))
			}
		}
	}

	if len(reads) == 0 && len(greps) == 0 && len(listings) == 0 && len(commands) == 0 {
		return history
	}

	// Working window: the most recent KeepRecent candidates (across both kinds) by
	// message position stay intact so the model is never forced to mark a result it
	// is still reasoning about. Listings are not part of it: they are judged by the
	// step window below.
	var windowIdx map[int]struct{}
	if !opt.StaleReadGrepOnly {
		keep := opt.KeepRecent
		if opt.deferFirstBatch && len(reads)+len(greps) < keep+2*opt.Batch {
			keep += opt.Batch
		}
		windowIdx = recentCandidateWindow(reads, greps, keep, opt.Batch)
	}
	listingStart := resultStepStart(listings, func(l evListing) int { return l.step }, opt.KeepRecentSteps, opt.Batch)

	out := history
	cloned := false
	evict := func(msgIdx int, placeholder string, kind evictionKind) {
		if opt.counts != nil && (history[msgIdx].Content != placeholder || len(history[msgIdx].ImageParts) != 0) {
			opt.counts[kind]++
		}
		if !cloned {
			out = append([]llm.Message(nil), history...)
			cloned = true
		}
		out[msgIdx].Content = placeholder
		// A collapsed read no longer shows the model its picture either.
		out[msgIdx].ImageParts = nil
	}

	readGrepWrites := writes
	if opt.StaleReadGrepOnly {
		readGrepWrites = slices.DeleteFunc(slices.Clone(writes), func(w evWrite) bool { return !w.observed })
	}
	for _, r := range reads {
		if opt.StaleReadGrepOnly && r.observedPaths == nil {
			continue
		}
		if w, stale := staleReadWrite(r, readGrepWrites); stale {
			evict(r.msgIdx, readStalePlaceholder(r, w, opt.CWD), readStale)
			continue
		}
		if _, inWindow := windowIdx[r.msgIdx]; opt.StaleReadGrepOnly || inWindow {
			continue
		}
		if r.keep || readPinned(r, readPins) {
			continue
		}
		evict(r.msgIdx, readEvictedPlaceholder(r, opt.CWD), readAge)
	}
	for _, g := range greps {
		if opt.StaleReadGrepOnly && g.observedPaths == nil {
			continue
		}
		if w, stale := staleGrepWrite(g, readGrepWrites); stale {
			evict(g.msgIdx, grepStalePlaceholder(g, w, opt.CWD), grepStale)
			continue
		}
		if _, inWindow := windowIdx[g.msgIdx]; opt.StaleReadGrepOnly || inWindow {
			continue
		}
		if g.keep || grepPinned(g, grepPins) {
			continue
		}
		evict(g.msgIdx, grepEvictedPlaceholder(g, opt.CWD), grepAge)
	}
	for _, l := range listings {
		if w, stale := staleListingWrite(l, writes); stale {
			evict(l.msgIdx, listingStalePlaceholder(l, w, opt.CWD), listingStale)
			continue
		}
		if l.step >= listingStart {
			continue
		}
		evict(l.msgIdx, listingEvictedPlaceholder(l, opt.CWD), listingAge)
	}
	commandStart := resultStepStart(commands, func(c commandResult) int { return c.step }, commandKeepSteps, opt.Batch)
	for _, c := range commands {
		m := &history[c.msgIdx]
		if c.step >= commandStart || commandPins[m.CommandResultID] > c.msgIdx {
			continue
		}
		evict(c.msgIdx, fmt.Sprintf(`[evicted: run_command (%d bytes); restore without rerunning: keep_result {"command_id":%q}]`, len(m.Content), m.CommandResultID), commandAge)
	}

	return out
}

// resultBytes is what a tool result costs the request: its text plus the
// pictures it carries.
func resultBytes(m llm.Message) int {
	n := len(m.Content)
	for _, p := range m.ImageParts {
		n += partBytes(p)
	}
	return n
}

func emptyFileMutationPaths(tool string) *[]string {
	if !filesystemWriteTool(tool) && tool != "run_evals_tool" {
		return nil
	}
	paths := []string{}
	return &paths
}

// writeResultSucceeded exists only for transcripts without evidence and
// does not opt reads or greps into the below-threshold invalidation path.
func writeResultSucceeded(content string) bool {
	trimmed := strings.TrimSpace(content)
	switch trimmed {
	case "", permissionDeniedByUser, toolLoopNudge, toolLoopSkippedResult, session.ToolResultCancelledBeforeRun, session.ToolResultHookChangedArguments:
		return false
	}
	for _, prefix := range []string{
		permissionNotGrantedPrefix, "error:", session.ToolResultHookBlockedPrefix,
		session.ToolResultNotExecutedPrefix, session.ToolResultArgsNotPersistedPrefix,
		"no result was recorded:", "the turn was stopped by a hook:", "tool call interrupted",
	} {
		if strings.HasPrefix(trimmed, prefix) {
			return false
		}
	}
	return true
}

func parseReadResult(msgIdx int, argsJSON, cwd string) evReadResult {
	var a struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
		Keep   bool   `json:"keep"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &a)
	start := a.Offset
	if start < 1 {
		start = 1
	}
	end := 0
	if a.Limit > 0 {
		end = start + a.Limit - 1
	}
	return evReadResult{
		msgIdx: msgIdx,
		path:   absPath(a.Path, cwd),
		start:  start,
		end:    end,
		ranged: a.Offset > 0 || a.Limit > 0,
		keep:   a.Keep,
	}
}

func parseGrepResult(msgIdx int, argsJSON, content, cwd string, observed *[]string) evGrepResult {
	var a struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
		Keep    bool   `json:"keep"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &a)
	searchPath := cwd
	if strings.TrimSpace(a.Path) != "" {
		searchPath = absPath(a.Path, cwd)
	}
	g := evGrepResult{msgIdx: msgIdx, pattern: a.Pattern, searchPath: searchPath, keep: a.Keep, observedPaths: observed}
	if observed == nil {
		// Legacy transcripts have no execution record. New results may carry
		// arbitrary hook text, which is not evidence of a match.
		g.outPaths = grepOutputPaths(content, searchPath)
	}
	return g
}

// parseListingResult reads what a placeholder and the staleness check need off a
// listing call. Arguments that do not parse leave the fields empty: the result
// is still evicted, only its label is thinner.
func parseListingResult(msgIdx, step int, call llm.ToolCall, content, cwd string) evListing {
	l := evListing{msgIdx: msgIdx, step: step, tool: call.Name, lines: countLines(content)}
	switch call.Name {
	case "glob":
		var a struct {
			Pattern string `json:"pattern"`
			Path    string `json:"path"`
		}
		_ = json.Unmarshal([]byte(call.InputJSON), &a)
		l.label = a.Pattern
		l.root = absPath(a.Path, cwd)
	case "print_tree":
		var a struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal([]byte(call.InputJSON), &a)
		l.root = absPath(a.Path, cwd)
	case "websearch":
		var a struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal([]byte(call.InputJSON), &a)
		l.label = strings.TrimSpace(a.Query)
	case "webfetch":
		var a struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal([]byte(call.InputJSON), &a)
		l.label = strings.Join(strings.Fields(a.URL), " ")
	}
	return l
}

// countLines is the number of lines in a tool result, not counting the newline
// that ends the last one.
func countLines(s string) int {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// resultStepStart is the first protected assistant step. Parallel calls take
// one place, regardless of result order. Never collapse the latest step.
func resultStepStart[T any](results []T, step func(T) int, keep, batch int) int {
	if len(results) <= max(keep, 1) {
		return 0
	}
	steps := make([]int, len(results))
	for i, r := range results {
		steps[i] = step(r)
	}
	slices.Sort(steps)
	steps = slices.Compact(steps)
	return steps[evictionWindowStart(len(steps), max(keep, 1), batch)]
}

// grepOutputPaths extracts the absolute file paths appearing as the path:line:
// prefix of grep records, used to detect a later write invalidating the results.
func grepOutputPaths(content, searchPath string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, m := range grepLineRe.FindAllStringSubmatch(content, -1) {
		p := strings.TrimSpace(m[1])
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(searchPath, p)
		}
		out[filepath.Clean(p)] = struct{}{}
	}
	return out
}

// addKeepResultPin routes a keep_result call to the read or grep pin list.
func addKeepResultPin(msgIdx int, argsJSON, cwd string, readPins *[]evReadPin, grepPins *[]evGrepPin) {
	var a struct {
		Path      string  `json:"path"`
		Offset    int     `json:"offset"`
		Limit     int     `json:"limit"`
		Pattern   string  `json:"pattern"`
		CommandID *string `json:"command_id"`
	}
	if json.Unmarshal([]byte(argsJSON), &a) != nil || a.CommandID != nil {
		return
	}
	if strings.TrimSpace(a.Pattern) != "" {
		sp := ""
		if strings.TrimSpace(a.Path) != "" {
			sp = absPath(a.Path, cwd)
		}
		*grepPins = append(*grepPins, evGrepPin{msgIdx: msgIdx, pattern: a.Pattern, searchPath: sp})
		return
	}
	if strings.TrimSpace(a.Path) == "" {
		return
	}
	start := a.Offset
	if start < 1 {
		start = 1
	}
	end := 0
	if a.Limit > 0 {
		end = start + a.Limit - 1
	}
	*readPins = append(*readPins, evReadPin{
		msgIdx: msgIdx,
		path:   absPath(a.Path, cwd),
		start:  start,
		end:    end,
		whole:  a.Offset <= 0 && a.Limit <= 0,
	})
}

// writeTargets returns the absolute path(s) a filesystem write tool modifies.
// Arg shapes mirror internal/permission WriteGrantKeys.
func writeTargets(toolName, argsJSON, cwd string) []string {
	switch toolName {
	case "mv":
		var a struct {
			Src string `json:"src"`
			Dst string `json:"dst"`
		}
		if json.Unmarshal([]byte(argsJSON), &a) != nil {
			return nil
		}
		var out []string
		if strings.TrimSpace(a.Src) != "" {
			out = append(out, absPath(a.Src, cwd))
		}
		if strings.TrimSpace(a.Dst) != "" {
			out = append(out, absPath(a.Dst, cwd))
		}
		return out
	default:
		var a struct {
			Path string `json:"path"`
		}
		if json.Unmarshal([]byte(argsJSON), &a) != nil {
			return nil
		}
		if strings.TrimSpace(a.Path) == "" {
			return nil
		}
		return []string{absPath(a.Path, cwd)}
	}
}

// recentCandidateWindow returns the message indices of the last keepRecent
// candidates (reads and greps combined), which stay intact as a working window.
func recentCandidateWindow(reads []evReadResult, greps []evGrepResult, keepRecent, batch int) map[int]struct{} {
	window := make(map[int]struct{})
	if keepRecent <= 0 {
		// keep_recent: 0 keeps none, which is what the setting says and what an
		// operator who set it asked for: there is no working window to let a
		// batch leave from.
		return window
	}
	idx := make([]int, 0, len(reads)+len(greps))
	for _, r := range reads {
		idx = append(idx, r.msgIdx)
	}
	for _, g := range greps {
		idx = append(idx, g.msgIdx)
	}
	// idx is naturally ordered by message position within each kind but not across
	// kinds; sort to take the true most-recent set.
	for i := 1; i < len(idx); i++ {
		for j := i; j > 0 && idx[j] < idx[j-1]; j-- {
			idx[j], idx[j-1] = idx[j-1], idx[j]
		}
	}
	for _, v := range idx[evictionWindowStart(len(idx), keepRecent, batch):] {
		window[v] = struct{}{}
	}
	return window
}

// evictionWindowStart is where the working window begins among n candidates
// ordered oldest first: everything before it collapses, everything from it on
// stays whole.
//
// The window never holds fewer than keepRecent, and it holds more until a whole
// batch is ready to leave. A keepRecent of zero has no window to batch from and
// does not reach this (recentCandidateWindow). Collapsing the one candidate that falls out at every
// step rewrites the replayed history at every step, and a provider caches a
// request by its prefix, so each collapse costs the cached copy of everything
// behind it - the whole working window the model is reasoning in, measured at
// about 32k tokens re-read per step against the 90 tokens a step adds. Leaving
// in batches makes the set of collapsed candidates move once every
// resultEvictionBatch, and between two boundaries the projection is the same
// bytes; the price is up to a batch of results carried longer than the window
// asks for.
func evictionWindowStart(n, keepRecent, batch int) int {
	evictable := n - keepRecent
	if evictable <= 0 {
		return 0
	}
	if batch < 2 {
		return evictable
	}
	return evictable / batch * batch
}

func readPinned(r evReadResult, pins []evReadPin) bool {
	for _, p := range pins {
		if p.msgIdx <= r.msgIdx || !pathsEqual(p.path, r.path) {
			continue
		}
		if p.whole || rangesOverlap(r.start, r.end, p.start, p.end) {
			return true
		}
	}
	return false
}

func grepPinned(g evGrepResult, pins []evGrepPin) bool {
	for _, p := range pins {
		if p.msgIdx <= g.msgIdx || p.pattern != g.pattern {
			continue
		}
		if p.searchPath == "" || pathsEqual(p.searchPath, g.searchPath) {
			return true
		}
	}
	return false
}

// rangesOverlap reports whether [aStart,aEnd] and [bStart,bEnd] overlap, treating
// end 0 as "to end of file" (unbounded).
func rangesOverlap(aStart, aEnd, bStart, bEnd int) bool {
	if aEnd == 0 {
		aEnd = int(^uint(0) >> 1)
	}
	if bEnd == 0 {
		bEnd = int(^uint(0) >> 1)
	}
	return aStart <= bEnd && bStart <= aEnd
}

func staleReadWrite(r evReadResult, writes []evWrite) (evWrite, bool) {
	for _, w := range writes {
		if w.msgIdx > r.msgIdx && observationCoversWrite(w.path, r.observedPaths, r.path) {
			return w, true
		}
	}
	return evWrite{}, false
}

func staleGrepWrite(g evGrepResult, writes []evWrite) (evWrite, bool) {
	for _, w := range writes {
		if w.msgIdx <= g.msgIdx {
			continue
		}
		if observationCoversWrite(w.path, g.observedPaths, g.searchPath) {
			return w, true
		}
		for p := range g.outPaths {
			if pathsRelated(w.path, p) {
				return w, true
			}
		}
	}
	return evWrite{}, false
}

// observationCoversWrite trusts the stored execution paths rather than
// re-resolving a link that may now point at another file. Older rows still
// use their lexical match; they cannot establish a historical alias target.
func observationCoversWrite(write string, observed *[]string, legacyPath string) bool {
	if observed == nil {
		return pathsRelated(write, legacyPath)
	}
	for _, path := range *observed {
		if filepath.IsAbs(path) && pathsRelated(write, path) {
			return true
		}
	}
	return false
}

// staleListingWrite reports the first successful write after the listing that
// touched its folder, or a folder around it: the listing may no longer match the
// disk. The web tools have no root and are never stale.
func staleListingWrite(l evListing, writes []evWrite) (evWrite, bool) {
	if l.root == "" {
		return evWrite{}, false
	}
	for _, w := range writes {
		if w.msgIdx > l.msgIdx && pathsRelated(w.path, l.root) {
			return w, true
		}
	}
	return evWrite{}, false
}

func pathsEqual(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// pathsRelated reports whether two mutation/read targets are equal or one is
// nested below the other. This invalidates directory listings and child reads
// when a directory is created, removed, or moved.
func pathsRelated(a, b string) bool {
	return pathWithin(a, b) || pathWithin(b, a)
}

func pathWithin(path, dir string) bool {
	path = filepath.Clean(path)
	dir = filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
		dir = strings.ToLower(dir)
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// absPath resolves p against cwd and returns a cleaned absolute path.
func absPath(p, cwd string) string {
	resolved := tools.ResolvePath(strings.TrimSpace(p), cwd)
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(abs)
}

// relForDisplay renders an absolute path relative to cwd for a placeholder, falling
// back to the absolute path when that is not cleaner.
func relForDisplay(abs, cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return abs
	}
	rel, err := filepath.Rel(cwd, abs)
	if err != nil || rel == "" || strings.HasPrefix(rel, "..") {
		return abs
	}
	return filepath.ToSlash(rel)
}

func readRangeLabel(r evReadResult) string {
	if !r.ranged {
		return "contents"
	}
	if r.end > 0 {
		return fmt.Sprintf("lines %d-%d", r.start, r.end)
	}
	return fmt.Sprintf("from line %d", r.start)
}

func readEvictedPlaceholder(r evReadResult, cwd string) string {
	return fmt.Sprintf("[evicted: %s %s, not marked as useful; re-read if this range is needed again]",
		relForDisplay(r.path, cwd), readRangeLabel(r))
}

func readStalePlaceholder(r evReadResult, _ evWrite, cwd string) string {
	return fmt.Sprintf("[evicted: %s was modified after this read; re-read for current contents]",
		relForDisplay(r.path, cwd))
}

func grepEvictedPlaceholder(g evGrepResult, cwd string) string {
	return fmt.Sprintf("[evicted: grep %q in %s, not marked as useful; re-run the search if needed]",
		g.pattern, relForDisplay(g.searchPath, cwd))
}

func grepStalePlaceholder(g evGrepResult, w evWrite, cwd string) string {
	if w.observed {
		// An effective target can come from a hook rewrite. Don't disclose a
		// path that was not in the original call or the search result.
		return fmt.Sprintf("[evicted: grep %q results are stale after a covered path was modified; re-run the search]", g.pattern)
	}
	return fmt.Sprintf("[evicted: grep %q results are stale after %s was modified; re-run the search]",
		g.pattern, relForDisplay(w.path, cwd))
}

// listingCall names a listing call in a placeholder: the tool, then the pattern,
// query or URL it was given, capped and quoted when quote is set. A call that
// came without one (arguments that did not parse, an empty or blank field) leaves
// that slot out, so a placeholder never prints empty quotes or a double space;
// bare is what the call is then called.
func listingCall(tool, label, bare string, quote bool) string {
	label = capRunes(strings.TrimSpace(label), listingLabelMax)
	switch {
	case label == "":
		return bare
	case quote:
		return fmt.Sprintf("%s %q", tool, label)
	default:
		return tool + " " + label
	}
}

func listingEvictedPlaceholder(l evListing, cwd string) string {
	switch l.tool {
	case "glob":
		return fmt.Sprintf("[evicted: %s in %s (%d lines); re-run if needed]",
			listingCall("glob", l.label, "glob", true), relForDisplay(l.root, cwd), l.lines)
	case "print_tree":
		return fmt.Sprintf("[evicted: print_tree of %s (%d lines); re-run if needed]",
			relForDisplay(l.root, cwd), l.lines)
	case "websearch":
		return fmt.Sprintf("[evicted: %s (%d lines); re-run if needed]",
			listingCall("websearch", l.label, "websearch result", true), l.lines)
	case "webfetch":
		return fmt.Sprintf("[evicted: %s (%d lines); re-fetch if needed]",
			listingCall("webfetch", l.label, "webfetch result", false), l.lines)
	default:
		return fmt.Sprintf("[evicted: %s result (%d lines); re-run if needed]", l.tool, l.lines)
	}
}

// listingStalePlaceholder is for the two tools that have a root: only a folder
// listing can go stale.
func listingStalePlaceholder(l evListing, w evWrite, cwd string) string {
	if w.observed {
		w.path = l.root // Do not surface a path supplied only by a hook.
	}
	if l.tool == "glob" {
		return fmt.Sprintf("[evicted: %s in %s is stale after %s was modified; re-run if needed]",
			listingCall("glob", l.label, "glob", true), relForDisplay(l.root, cwd), relForDisplay(w.path, cwd))
	}
	return fmt.Sprintf("[evicted: %s of %s is stale after %s was modified; re-run if needed]",
		l.tool, relForDisplay(l.root, cwd), relForDisplay(w.path, cwd))
}
