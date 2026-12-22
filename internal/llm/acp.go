package llm

// The acp provider: a local Agent Client Protocol agent (claude-agent-acp,
// codex-acp, opencode acp, coddy acp, ...) served as a model. The agent is a
// whole agent: it brings its own instructions and tools and runs them in the
// session's workspace; Coddy sees a model that answers with text and never
// calls a Coddy tool. Design: docs/plans/acp-provider.md.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acpcursor"

	acpsdk "github.com/coder/acp-go-sdk"
)

const (
	// acpDefaultModel keeps the agent's own model.
	acpDefaultModel = "default"
	// acpCloseTimeout bounds closing a session.
	acpCloseTimeout = 5 * time.Second
	// acpEmptyAnswer is the answer of a prompt that completed with no text.
	// Without it the loop would take the step for an empty answer and send
	// the agent the same prompt again.
	acpEmptyAnswer = "(the agent finished without a message)"
)

// Bounds of a prompt, variables so the tests can shorten them.
var (
	// acpSessionNewTimeout bounds opening the diagnostic session a levels
	// fetch needs. The process start has its own longer bound; a silent RPC
	// must not hold the HTTP request indefinitely.
	acpSessionNewTimeout = 30 * time.Second
	// acpCancelWait is how long a cancelled prompt waits for the agent to
	// confirm the cancellation before the prompt is abandoned.
	acpCancelWait = 10 * time.Second
	// acpAbandonWait is how long an abandoned prompt may still take to end
	// before its agent process is killed; the conversation stays locked
	// until then, so no retry runs next to it.
	acpAbandonWait = 20 * time.Second
	// acpSilence is how long a prompt may send nothing (time waiting on a
	// person not counted) before it is taken for stuck.
	acpSilence = 30 * time.Minute
)

type acpProvider struct {
	in ProviderInput
}

func newACPProvider(in ProviderInput) *acpProvider { return &acpProvider{in: in} }

// Complete runs the prompt and returns the whole answer.
func (p *acpProvider) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	return p.Stream(ctx, messages, tools, nil)
}

// Stream sends the agent what its session does not hold yet and streams the
// answer. tools is ignored: the agent has its own.
func (p *acpProvider) Stream(ctx context.Context, messages []Message, _ []ToolDefinition, onChunk func(StreamChunk)) (*Response, error) {
	conv := ConversationFrom(ctx)
	if err := p.admit(conv); err != nil {
		return nil, err
	}
	spec, err := resolveACPSpec(p.in, conv.SessionID, conv.CWD)
	if err != nil {
		return nil, err
	}
	if p.in.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.in.Timeout)
		defer cancel()
	}
	sessionCWD := spec.sessionCWD
	if strings.TrimSpace(conv.CWD) != "" && strings.TrimSpace(p.in.ACP.CWD) == "" {
		sessionCWD = conv.CWD
	}
	if abs, err := filepath.Abs(sessionCWD); err == nil {
		sessionCWD = abs
	}
	history, ephemeral := acpHistory(messages)

	convKey := conv.SessionID + "\x00" + sessionCWD
	if conv.SessionDir != "" {
		convKey += "\x00" + filepath.Clean(conv.SessionDir)
	}
	entry, release, c, err := p.lockConversation(ctx, spec, convKey)
	if err != nil {
		return nil, err
	}
	defer release()
	proc := entry.proc
	unlock := true
	defer func() {
		if unlock {
			c.lastUsed = time.Now()
			c.unlock()
		}
	}()

	systemPrompt := p.in.ACP.SystemPrompt
	if systemPrompt != "" && !proc.systemPrompt {
		return nil, &ACPError{Kind: ACPErrorConfig, Agent: spec.label(), Message: "acp.system_prompt requires the agent to advertise sessionCapabilities.systemPrompt"}
	}
	journalPath, unlockJournal, err := openACPJournal(conv.SessionDir)
	if err != nil {
		return nil, acpJournalError(spec, err)
	}
	defer func() {
		if unlock {
			unlockJournal()
		}
	}()
	journal, err := readACPJournal(journalPath)
	if err != nil {
		return nil, acpJournalError(spec, err)
	}
	permissionPolicy := p.acpLivePermissionPolicy(conv)
	// The on-disk binding already hashes the provider config. A live
	// binding also needs to distinguish prompt changes, even without a journal.
	livePolicy := permissionPolicy
	if systemPrompt != "" {
		livePolicy = acpPersistDigest([]string{permissionPolicy, systemPrompt})
	}
	var owner, binding, coddyID, transport string
	var identity acpHistoryIdentity
	if journalPath != "" {
		owner = acpJournalOwner(conv)
		coddyID = acpPersistDigest(conv.SessionID)
		transport = acpPersistDigest([]string{spec.key, p.in.Type})
		binding = p.acpJournalBinding(spec, conv, sessionCWD, permissionPolicy)
		prefixLen := -1
		if journal != nil && journal.CoddyID == coddyID {
			prefixLen = journal.HistoryLen
		} else {
			journal = nil // a copied bundle with a different Coddy session id
		}
		identity, err = identifyACPHistory(history, prefixLen)
		if err != nil {
			return nil, acpJournalError(spec, err)
		}
	}

	staleJournal := c.journaled && (journal == nil || journal.Transport != transport || journal.SessionID != c.sessionID ||
		journal.Generation == "" || journal.Generation != c.journalGeneration)
	if c.sessionID != "" && (c.permissionPolicy != livePolicy || staleJournal) {
		// Another holder advanced the journal, or the permission policy or
		// system prompt changed. Don't close a shared ID.
		proc.retireACPBinding(c.sessionID, c.journaled)
		c.reset()
	}
	// The exact disk record is restored only on a proven pre-action refusal.
	previousJournal := journal
	if journal != nil {
		working := *journal
		working.Omissions = append([]string(nil), journal.Omissions...)
		journal = &working
	}

	// A prompt whose outcome is unknown and whose session is gone with it (an
	// abandoned prompt, a process that died after the agent acted) is still
	// never sent again, though no binding remembers it.
	lostKey := spec.name + "\x00" + convKey
	if c.sessionID == "" && acpAgents.lostUncertain(lostKey, history) {
		return nil, acpUncertainPrompt(spec)
	}

	plan, ok, err := c.planPrompt(history)
	if err != nil {
		return nil, err
	}
	if ok && !proc.hasSession(c.sessionID) {
		ok = false
	}
	sessionID := c.sessionID
	uncertainPrior := false
	if journal != nil {
		replyInHistory := journal.replyIn(history, identity)
		// The live session can still receive a recovery nudge after Stop;
		// this is not a replay of any message the stopped prompt carried.
		liveNudge := ok && c.uncertain && sessionID == journal.SessionID &&
			binding != "" && journal.Binding == binding && len(plan.send) == 0 && len(ephemeral) > 0
		// Allow a live regenerate after this process saw the terminal answer.
		// After restart the same transcript could be a crash before saving.
		liveCompleted := journal.Reply != "" && !c.uncertain && sessionID != "" &&
			sessionID == journal.SessionID && journal.Owner == owner &&
			(identity.full == journal.History || identity.prefix == journal.History)
		uncertainPrior = !replyInHistory && !liveCompleted
		if !liveCompleted && journal.mayRepeat(history, identity, uncertainPrior) && !liveNudge {
			return nil, acpUncertainPrompt(spec)
		}
		if !ok && sessionID == "" && replyInHistory && journal.Owner == owner &&
			binding != "" && journal.Binding == binding {
			held := journal.HistoryLen + 1
			if len(history) == held+1 && history[held].Role == RoleUser {
				restored, err := proc.restoreSession(ctx, sessionCWD, systemPrompt, journal)
				if err != nil && !acpSessionReplacementAllowed(err) {
					return nil, err
				}
				if restored {
					sessionID = journal.SessionID
					c.record = make([]acpRecordEntry, 0, held)
					for _, m := range history[:journal.HistoryLen] {
						c.record = append(c.record, acpRecordEntry{digest: acpMessageDigest(m)})
					}
					c.record = append(c.record, acpRecordEntry{ownReply: true})
					c.sessionID = sessionID
					plan, ok = acpPromptPlan{send: history[held:]}, true
				} else if err != nil {
					proc.log.Debug("acp session could not be restored; starting a new one", "agent", spec.label())
				}
			}
		}
	}
	if ok {
		if err := p.applySelection(ctx, proc, sessionID, conv); err != nil {
			var acpErr *ACPError
			if !errors.As(err, &acpErr) || (acpErr.Kind != ACPErrorSelect && acpErr.Kind != ACPErrorRPC) {
				// A cancellation or a dead agent is not the session's fault.
				return nil, err
			}
			// A session that cannot be brought back to the wanted state is
			// replaced by a new one.
			proc.log.Debug("acp session left for a new one", "agent", spec.label(), "error", err)
			ok = false
		}
	}
	if conv.CompactAgent && (!ok || c.uncertain || len(plan.send) != 1 || plan.send[0].Role != RoleUser) {
		return nil, errACPCompactSession
	}
	if !ok {
		if c.sessionID != "" {
			proc.retireACPBinding(c.sessionID, journalPath != "")
		}
		c.reset()
		sessionID, err = proc.newSessionWithSystemPrompt(ctx, sessionCWD, systemPrompt)
		if err != nil {
			return nil, err
		}
		plan = acpPromptPlan{send: history, fresh: true}
		if err := p.applySelection(ctx, proc, sessionID, conv); err != nil {
			proc.retireACPBinding(sessionID, journalPath != "")
			return nil, err
		}
	}
	c.sessionID = sessionID
	c.journaled = journalPath != ""
	c.permissionPolicy = livePolicy

	if conv.PlanContext != "" {
		ephemeral = append(ephemeral, Message{Role: RoleUser, Content: conv.PlanContext, Ephemeral: true})
	}
	wirePlan := plan
	if journal != nil {
		if uncertainPrior {
			journal.rememberOmissions()
		}
		wirePlan = journal.omitUncertainHistory(wirePlan)
	}
	abandon := func(out acpPromptOutcome) {
		unlock = false
		go func() {
			defer unlockJournal()
			defer func() {
				c.lastUsed = time.Now()
				c.unlock()
			}()
			select {
			case <-out.response:
			case <-proc.done:
			case <-time.After(acpAbandonWait):
				proc.log.Warn("acp agent did not end a cancelled prompt; stopping it", "agent", spec.label(), "provider", spec.name)
				acpAgents.kill(entry)
			}
		}()
	}
	var blocks []acpContentBlock
	if !plan.fresh && !c.uncertain && len(plan.send) > 0 {
		compact, err := proc.prepareCompact(ctx, sessionID, conv)
		if err != nil {
			return nil, err
		}
		if compact {
			blocks = []acpContentBlock{{Type: "text", Text: "/compact"}}
			if !conv.CompactAgent {
				// The question is still unsent. Neither its dispatch callback nor
				// its durable in-flight marker belongs to this maintenance prompt.
				maintenance := Conversation{CompactAgent: true, UsageUpdate: conv.UsageUpdate}
				result := p.runPrompt(withoutModelRequestDispatch(ctx), proc, sessionID, blocks, &maintenance, nil)
				if result.abandoned {
					proc.retireACPBinding(sessionID, journalPath != "")
					c.reset()
					abandon(result)
				}
				if result.err != nil {
					return nil, fmt.Errorf("ACP auto-compaction before sending the message: %w", result.err)
				}
				if conv.AfterCompact != nil {
					conv.AfterCompact(ctx, false, result.resp.Content)
				}
				if err := p.applySelection(ctx, proc, sessionID, conv); err != nil {
					return nil, err
				}
			}
		}
	}
	if !conv.CompactAgent {
		blocks = acpPromptBlocks(wirePlan, ephemeral, proc.init.AgentCapabilities.PromptCapabilities.Image)
	}
	if journalPath != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next := &acpJournal{
			Version: acpJournalVersion, Owner: owner, CoddyID: coddyID, Binding: binding, Transport: transport, SessionID: sessionID,
			Defaults: acpJournalDefaults(proc.defaultsOf(sessionID)), HistoryLen: len(history), History: identity.full,
			UserCount: identity.userCount, LastUser: identity.lastUser,
		}
		if journal != nil {
			next.Omissions, next.OmitAll = journal.Omissions, journal.OmitAll
		}
		next.Thought, next.ThoughtSet = proc.checkpointACPThought(sessionID)
		next.beginPrompt(wirePlan)
		journal = next
		if err := writeACPJournal(journalPath, journal); err != nil {
			return nil, acpJournalError(spec, err)
		}
		c.journalGeneration = journal.Generation
	}
	out := p.runPrompt(ctx, proc, sessionID, blocks, conv, onChunk)
	switch {
	case out.err == nil:
		if conv.CompactAgent && conv.AfterCompact != nil {
			conv.AfterCompact(ctx, true, out.resp.Content)
		}
		c.commit(plan, true)
		acpAgents.clearUncertain(lostKey)
		if journal != nil && out.resp != nil {
			journal.Reply = acpJournalReply(out.resp.Content)
			if err := writeACPJournal(journalPath, journal); err != nil {
				// Return the completed result. The pre-dispatch record, or
				// the completed record if only directory sync failed, stays.
				proc.log.Warn("could not record completed ACP prompt", "agent", spec.label(), "error", err)
			}
		}
	case out.abandoned:
		// The agent did not confirm the cancellation: the session is given
		// up, and the conversation stays locked until the prompt ends or
		// its process is killed.
		proc.retireACPBinding(sessionID, journalPath != "")
		c.reset()
		acpAgents.markUncertain(lostKey, history)
		abandon(out)
	case out.updated:
		// The agent reported something before the prompt failed: it may
		// have acted on the message. It is recorded, never sent again.
		if errors.Is(out.err, context.Canceled) {
			// The person stopped it: the answer so far is the agent's own.
			c.commitStopped(plan)
		} else {
			c.commit(plan, false)
		}
		// The binding may go later (a sweep, an idle stop, a crash): the pool
		// remembers.
		acpAgents.markUncertain(lostKey, history)
	default:
		// Only a protocol-level refusal proves the request did not execute.
		// Missing updates are not evidence after a write or transport failure.
		if journal != nil && acpPromptRefusedBeforeAction(out) {
			if err := rollbackACPJournal(journalPath, previousJournal); err != nil {
				proc.log.Warn("could not restore ACP journal after refusal", "agent", spec.label(), "error", err)
			}
		}
		proc.retireACPBinding(sessionID, journalPath != "")
		c.reset()
	}
	return out.resp, out.err
}

// lockConversation acquires the agent of spec and the conversation key of
// it. A call that waited for the conversation may find the agent gone - the
// watcher of an abandoned prompt killed it - and then takes the new one.
func (p *acpProvider) lockConversation(ctx context.Context, spec acpSpec, key string) (*acpPoolEntry, func(), *acpConversation, error) {
	for {
		entry, release, err := acpAgents.acquire(ctx, spec)
		if err != nil {
			return nil, nil, nil, err
		}
		c := entry.conversation(key)
		if err := c.lock(ctx); err != nil {
			release()
			return nil, nil, nil, err
		}
		entry.convMu.Lock()
		current := entry.conversations[key] == c
		entry.convMu.Unlock()
		if !current {
			// A sweep released the binding between the lookup and the lock.
			c.unlock()
			release()
			continue
		}
		if entry.proc.alive() {
			return entry, release, c, nil
		}
		c.unlock()
		release()
		select {
		case <-entry.proc.done:
		case <-ctx.Done():
			return nil, nil, nil, ctx.Err()
		}
	}
}

// admit refuses the calls an acp model does not serve.
func (p *acpProvider) admit(conv *Conversation) error {
	if p.in.ACP == nil {
		return &ACPError{Kind: ACPErrorConfig, Agent: p.in.Name, Message: "acp.command is not set"}
	}
	if conv == nil || conv.SessionID == "" {
		return &ACPError{Kind: ACPErrorUnsupported, Agent: p.in.Name, Message: "an acp model answers inside a session only; this call (compaction, a title, the goal check, a direct completion) needs a model of another type"}
	}
	if conv.Restricted {
		return &ACPError{Kind: ACPErrorUnsupported, Agent: p.in.Name, Message: "an acp model is not available on a restricted turn: its agent's own tools are not held by the restriction"}
	}
	if conv.Mode == "plan" || conv.Mode == "ask" {
		if p.in.ACP.Modes.For(conv.Mode) == "" {
			return &ACPError{Kind: ACPErrorConfig, Agent: p.in.Name, Message: fmt.Sprintf("acp.modes.%s of provider %q is not set: in %s mode the agent would run in its own default mode, which may write without asking. Set it to a read-only mode of the agent (claude-agent-acp: plan, codex-acp: read-only, opencode: plan, coddy: ask, zcode: plan)", conv.Mode, p.in.Name, conv.Mode)}
		}
	}
	return nil
}

// acpPromptOutcome is how one prompt ended.
type acpPromptOutcome struct {
	resp *Response
	err  error
	// updated: the agent reported anything for the prompt.
	updated bool
	// abandoned: the prompt did not end when cancelled; response yields its
	// answer if it ever comes.
	abandoned bool
	response  <-chan acpMessage
}

// runPrompt sends one session/prompt and turns what the agent reports into
// chunks until the prompt's response arrives.
func (p *acpProvider) runPrompt(ctx context.Context, proc *acpProcess, sessionID string, blocks []acpContentBlock, conv *Conversation, onChunk func(StreamChunk)) acpPromptOutcome {
	sink := newACPSink()
	detach := proc.attach(sessionID, sink)
	defer func() {
		detach()
		// A permission or a Cursor request queued behind the prompt's
		// response is still owed an answer: the protocol wants cancelled.
		for _, ev := range sink.drain() {
			ev.refuse()
		}
	}()
	respCh, err := proc.startPrompt(ctx, acpsdk.PromptRequest{SessionId: acpsdk.SessionId(sessionID), Prompt: acpSDKBlocks(blocks)})
	if err != nil {
		// The line may have gone out before the write failed: what the agent
		// already reported for the prompt says whether it acted on it.
		updated := false
		for _, ev := range sink.drain() {
			if ev.actedOn(conv.CompactAgent) {
				updated = true
			}
			ev.refuse()
		}
		return acpPromptOutcome{err: withUpdated(err, updated), updated: updated}
	}

	st := newACPStreamState(onChunk)
	st.cwd = conv.CWD
	if conv.ToolCompleted != nil {
		st.completed = func(call AgentToolCall) { conv.ToolCompleted(ctx, call) }
	}
	perms := newACPPermissions(proc)
	defer perms.cancelAll()
	var cursor *cursorRequests
	var cursorSettled <-chan struct{}
	if proc.spec.cursor {
		// Use the sink so the prompt goroutine remains the only stream writer.
		cursor = newCursorRequests(ctx, &acpcursor.Handler{
			Session: conv.Cursor,
			ShowTool: func(row acpcursor.Tool) {
				sink.push(acpEvent{chunk: &StreamChunk{AgentTool: &AgentToolCall{
					ID: row.ID, Title: row.Title, ToolName: row.Name, Kind: "other",
					Status: "completed", Input: row.Input, Output: row.Output,
				}}})
			},
			ShowImage: func(id, data string) bool {
				img, err := decodeGeneratedImage(id, data)
				if err != nil {
					return false
				}
				sink.push(acpEvent{chunk: &StreamChunk{GeneratedImage: &img}})
				return true
			},
		})
		cursorSettled = cursor.settled
		defer cursor.cancelAll()
	}
	var exitPlan string
	handle := func(events []acpEvent) {
		for _, ev := range events {
			if conv.CompactAgent && (ev.permission != nil || ev.cursor != nil) {
				ev.refuse()
				continue
			}
			if ev.actedOn(conv.CompactAgent) {
				st.updated = true
			}
			switch {
			case ev.update != nil:
				st.update(*ev.update)
				if u := ev.update; u.SessionUpdate == "plan" && !conv.CompactAgent && u.Entries != nil && conv.UpdatePlan != nil && ctx.Err() == nil {
					conv.UpdatePlan(u.Entries)
				}
				if u := ev.update; u.SessionUpdate == "usage_update" && u.Used != nil && conv.UsageUpdate != nil && ctx.Err() == nil {
					conv.UsageUpdate(AgentUsageUpdate{Used: *u.Used, Size: u.Size})
				}
			case ev.permission != nil:
				req := st.mergedPermission(*ev.permission)
				if conv.Mode == "plan" || conv.Mode == "ask" {
					// These modes always refuse. Only a valid refusal carrying a
					// plan can explain the agent's subsequent cancellation.
					out := p.decidePermission(ctx, conv, req)
					answer(ev.reply, out)
					if req.ToolCall.Kind == "switch_mode" {
						exitPlan = ""
						if out.Outcome == "selected" && req.ToolCall.ToolCallID != "" {
							exitPlan = acpSwitchPlan(req.ToolCall)
						}
					}
					continue
				}
				perms.handle(ctx, ev.reply, func(pctx context.Context) acpPermissionOutcome {
					return p.decidePermission(pctx, conv, req)
				})
			case ev.cursor != nil:
				cursor.handle(ev.cursor)
			case ev.chunk != nil:
				st.show(*ev.chunk)
			}
		}
	}
	// done ends a prompt the agent answered. The Cursor requests it sent
	// right before its answer are let run out first, and what they show is
	// part of the answer; anything else that came after the answer is not.
	done := func(res acpsdk.PromptResponse) acpPromptOutcome {
		if cursor != nil {
			cursor.finish(cursorRequestGrace)
		}
		for _, ev := range sink.drain() {
			if ev.chunk != nil {
				st.show(*ev.chunk)
			}
			ev.refuse()
		}
		return acpPromptOutcome{resp: st.finish(res), updated: st.updated}
	}
	fail := func(err error) acpPromptOutcome {
		return acpPromptOutcome{resp: st.partial(), err: withUpdated(err, st.updated), updated: st.updated}
	}

	silence := time.NewTimer(acpSilence)
	defer silence.Stop()
	quiet := func() {
		if !silence.Stop() {
			select {
			case <-silence.C:
			default:
			}
		}
		silence.Reset(acpSilence)
	}
	// The agent may exit immediately after replying. Interpret the reply
	// identically whether it came from the SDK or the router's saved copy.
	answered := func(m acpMessage) acpPromptOutcome {
		if m.Error != nil {
			return fail(proc.rpcError("session/prompt", m.Error))
		}
		var res acpsdk.PromptResponse
		if err := json.Unmarshal(m.Result, &res); err != nil {
			return fail(fmt.Errorf("decode ACP prompt response: %w", err))
		}
		if res.StopReason == acpsdk.StopReasonCancelled {
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
			if exitPlan == "" {
				return fail(&ACPError{Kind: ACPErrorCancelled, Agent: proc.spec.label()})
			}
			// Some agents send the plan only with the request to leave read-only
			// mode and cancel when refused. Never approve the switch to get it.
			if !strings.HasSuffix(strings.TrimSpace(st.text.String()), exitPlan) {
				st.textBroken = true
				st.addText(exitPlan)
			}
			if conv.Mode == "plan" && conv.Cursor.ApplyPlan != nil && ctx.Err() == nil {
				result, err := conv.Cursor.ApplyPlan(ctx, acpcursor.PlanApplyRequest{Plan: exitPlan})
				if err != nil || result.Outcome != "accepted" {
					proc.log.Warn("could not save ACP plan document", "error", err, "reason", result.Reason)
					st.addText("\n\n(The plan document could not be saved.)")
				}
			}
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
		}
		if conv.CompactAgent && res.StopReason != acpsdk.StopReasonEndTurn {
			return fail(fmt.Errorf("ACP /compact stopped with %q", res.StopReason))
		}
		return done(res)
	}
	var cancelErr error
	for cancelErr == nil {
		select {
		case m, ok := <-respCh:
			// Everything the agent sent before its response is queued by now.
			handle(sink.drain())
			if !ok {
				return fail(proc.exitError())
			}
			return answered(m)
		case <-sink.signal:
			handle(sink.drain())
			quiet()
		case <-perms.settled:
			// A person answered: the silence bound starts over.
			quiet()
		case <-cursorSettled:
			quiet()
		case <-proc.done:
			handle(sink.drain())
			// The router read every line of the agent's before the
			// connection ended: an answer it kept stands at once, whether
			// or not startPrompt's goroutine is through the SDK yet (on a
			// loaded machine it may not be for a while).
			if m, ok := proc.keptAnswer(sessionID); ok {
				return answered(m)
			}
			// Else startPrompt's goroutine has its outcome, or is about to:
			// the SDK's answer, else a closed channel. It is waited for,
			// bounded in case the SDK never lets go.
			wait := time.NewTimer(acpTermGrace)
			defer wait.Stop()
			select {
			case m, ok := <-respCh:
				if ok {
					return answered(m)
				}
			case <-wait.C:
			}
			return fail(proc.exitError())
		case <-silence.C:
			if perms.waiting() || (cursor != nil && cursor.waitingOnPerson()) {
				quiet()
				continue
			}
			cancelErr = &ACPError{Kind: ACPErrorStalled, Agent: proc.spec.label(), Message: fmt.Sprintf("the agent sent nothing for %s", acpSilence)}
		case <-ctx.Done():
			cancelErr = ctx.Err()
		}
	}

	// The protocol's cancellation: session/cancel, every pending permission
	// request answered cancelled, then the agent's cancelled response,
	// waited for a bounded time.
	proc.notify("session/cancel", acpsdk.CancelNotification{SessionId: acpsdk.SessionId(sessionID)})
	perms.cancelAll()
	if cursor != nil {
		cursor.cancelAll()
	}
	deadline := time.NewTimer(acpCancelWait)
	defer deadline.Stop()
	// A write hanging for longer than the grace - the cancellation itself, a
	// permission answer - means the agent does not read its input, and
	// waiting out the cancellation would wait on nothing. Checked until the
	// prompt ends.
	stuck := time.NewTimer(acpWriteGrace / 4)
	defer stuck.Stop()
	// Late updates are not shown, the caller stopped reading, but what they
	// say about the prompt counts.
	settle := func() {
		for _, ev := range sink.drain() {
			if ev.actedOn(conv.CompactAgent) {
				st.updated = true
			}
			ev.refuse()
		}
	}
	for {
		select {
		case <-respCh:
			settle()
			return fail(cancelErr)
		case <-sink.signal:
			settle()
		case <-proc.done:
			settle()
			return fail(cancelErr)
		case <-stuck.C:
			if proc.writeStuck(acpWriteGrace) {
				proc.log.Warn("acp agent does not read its input; stopping it", "agent", proc.spec.label())
				go proc.stop()
				settle()
				return fail(cancelErr)
			}
			stuck.Reset(acpWriteGrace / 4)
		case <-deadline.C:
			settle()
			out := fail(cancelErr)
			out.abandoned = true
			out.response = respCh
			return out
		}
	}
}

// acpToolState is what the agent reported about one of its tool calls.
type acpToolState struct {
	id    string
	n     int
	title string
	// name is the programmatic tool name the agent reported, "" when it sent
	// none. It titles a call whose own title is bare ("read", "bash").
	name      string
	kind      string
	status    string
	content   []json.RawMessage
	rawInput  json.RawMessage
	locations []acpToolLocation
	// shown is the title the surfaces know the call by, once they were told
	// of it; sent is the call as they last heard of it.
	shown string
	sent  AgentToolCall
}

// acpStreamState gathers the answer of one prompt.
type acpStreamState struct {
	completed func(AgentToolCall)
	onChunk   func(StreamChunk)
	// cwd is the session's workspace: a tool line names a file in it by
	// its path there.
	cwd       string
	text      strings.Builder
	reasoning strings.Builder
	tools     map[string]*acpToolState
	updated   bool
	// textBroken: the agent did other work (a thought, a tool call) since
	// its last text, so its next text starts a paragraph of its own.
	textBroken bool
}

func newACPStreamState(onChunk func(StreamChunk)) *acpStreamState {
	return &acpStreamState{onChunk: onChunk, tools: map[string]*acpToolState{}}
}

func (s *acpStreamState) emit(c StreamChunk) {
	if s.onChunk != nil {
		s.onChunk(c)
	}
}

// show puts a row or an image from Cursor into the stream: like a tool
// call of the agent's, it parts the text before it from the text after.
func (s *acpStreamState) show(c StreamChunk) {
	s.textBroken = true
	s.emit(c)
}

func (s *acpStreamState) addText(t string) {
	if t == "" {
		return
	}
	if s.textBroken && s.text.Len() > 0 {
		// An agent sends the parts of an answer it interrupted to think or
		// to run a tool as chunks of one message: without a break the last
		// sentence of one part runs into the first of the next.
		t = paragraphBreak(s.text.String(), t) + t
	}
	s.textBroken = false
	s.text.WriteString(t)
	s.emit(StreamChunk{TextDelta: t})
}

// paragraphBreak is what goes between before and next for next to start a
// paragraph of its own in Markdown: nothing when one of them already holds
// the blank line.
func paragraphBreak(before, next string) string {
	switch {
	case strings.HasSuffix(before, "\n\n"), strings.HasPrefix(next, "\n\n"):
		return ""
	case strings.HasSuffix(before, "\n") || strings.HasPrefix(next, "\n"):
		return "\n"
	}
	return "\n\n"
}

func (s *acpStreamState) addReasoning(t string) {
	if t == "" {
		return
	}
	s.textBroken = true
	s.reasoning.WriteString(t)
	s.emit(StreamChunk{ReasoningDelta: t})
}

func (s *acpStreamState) update(u acpSessionUpdate) {
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if acpContentType(u.Content) == "reasoning" {
			// Coddy's own ACP server (coddy acp as the agent) streams its
			// reasoning this way.
			s.addReasoning(acpContentText(u.Content))
			return
		}
		s.addText(acpContentText(u.Content))
	case "agent_thought_chunk":
		s.addReasoning(acpContentText(u.Content))
	case "tool_call", "tool_call_update":
		s.tool(u)
	}
}

// tool keeps what the agent reports about one of its tool calls and tells
// the surfaces of it (StreamChunk.AgentTool): a call of the agent's own,
// drawn as a tool row, never a tool call of Coddy's that a surface could take
// for one to run.
func (s *acpStreamState) tool(u acpSessionUpdate) {
	s.textBroken = true
	t := s.toolOf(u.ToolCallID)
	wasEnded := acpToolEnded(t.status)
	if v := strings.TrimSpace(u.Title); v != "" {
		t.title = v
		// OpenCode can send just the path at completion. Retain the
		// action and workspace-relative subject in that case.
		if t.shown != "" && strings.Contains(v, " ") && !acpBareToolName(v, u.Kind) {
			t.shown = v
		}
	}
	if v := strings.TrimSpace(u.Name); v != "" {
		t.name = v
	}
	if u.Kind != "" {
		t.kind = u.Kind
	}
	if u.Status != "" {
		t.status = u.Status
	}
	if items := u.toolContent(); len(items) > 0 {
		t.content = items
	}
	if len(u.RawInput) > 0 && string(u.RawInput) != "null" {
		t.rawInput = u.RawInput
	}
	if len(u.Locations) > 0 {
		t.locations = u.Locations
	}
	s.report(t, false)
	if !wasEnded && u.Status == "completed" && t.id != "" && s.completed != nil {
		s.completed(t.sent)
	}
}

// toolOf returns the state of the call id, creating it.
func (s *acpStreamState) toolOf(id string) *acpToolState {
	t := s.tools[id]
	if t == nil {
		t = &acpToolState{id: id, n: len(s.tools) + 1}
		s.tools[id] = t
	}
	return t
}

// report tells the surfaces about a call once it says what it works on, or
// ends, or force says so (a permission request about it), and then of every
// change. An agent may announce a call by the tool's bare name with an empty
// input and name what it works on only in a later update (OpenCode: "read",
// then the file): its row waits for that, so it is titled by what it works
// on from the start.
func (s *acpStreamState) report(t *acpToolState, force bool) {
	if t.id == "" {
		return
	}
	if t.shown == "" {
		label, telling := t.label(s.cwd)
		if !telling && !force && !acpToolEnded(t.status) {
			return
		}
		t.shown = label
	}
	call := t.call()
	if call == t.sent {
		return
	}
	t.sent = call
	s.emit(StreamChunk{AgentTool: &call})
}

// call is the call as the surfaces are told of it.
func (t *acpToolState) call() AgentToolCall {
	status := t.status
	if status == "" {
		status = "pending"
	}
	return AgentToolCall{ID: t.id, Title: t.shown, ToolName: t.name, Kind: t.kind, Status: status, Input: acpToolInput(t.rawInput), Output: acpToolOutput(t.content)}
}

// acpToolEnded reports whether a status is a call's last.
func acpToolEnded(status string) bool {
	return status == "completed" || status == "failed"
}

// endTools ends the calls the agent left open when its prompt completed, in
// the order it announced them: a call it never said more of is shown then.
func (s *acpStreamState) endTools() {
	open := make([]*acpToolState, 0, len(s.tools))
	for _, t := range s.tools {
		if !acpToolEnded(t.status) {
			open = append(open, t)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].n < open[j].n })
	for _, t := range open {
		t.status = "completed"
		s.report(t, true)
	}
}

// acpToolInputMax and acpToolOutputMax bound what a call's row carries of
// its input and output.
const (
	acpToolInputMax  = 4 << 10
	acpToolOutputMax = 256 << 10
)

// acpToolInput is a call's input as the agent reported it, compact JSON;
// empty when it reported none.
func acpToolInput(raw json.RawMessage) string {
	raw = json.RawMessage(bytes.TrimSpace(raw))
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "{}" {
		return ""
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return ""
	}
	return acpCut(b.String(), acpToolInputMax)
}

// acpToolOutput is what a call produced: the text of its content, an edit
// as the lines it takes out and puts in.
func acpToolOutput(content []json.RawMessage) string {
	return acpCut(strings.Join(acpToolContentParts(content), "\n\n"), acpToolOutputMax)
}

// acpCut cuts s to at most limit bytes, on a rune boundary, saying so.
func acpCut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n... (%d more bytes)", len(s)-cut)
}

// label names a call for its line, and says whether the name tells what
// the call works on: a title that describes the call, or a bare tool name
// with the file or the command it works on.
func (t *acpToolState) label(cwd string) (string, bool) {
	// The programmatic name is what tells one tool from another on an agent
	// whose titles are bare ("read", "bash"): the row then says which tool ran
	// instead of repeating the kind every other row shares.
	name := t.title
	if t.name != "" && acpBareToolName(t.title, t.kind) {
		name = t.name
	}
	if name == "" {
		name = t.title
	}
	if name == "" {
		name = t.kind
	}
	if name == "" {
		name = "tool"
	}
	if !acpBareToolName(t.title, t.kind) {
		return name, true
	}
	if subject := t.subject(cwd); subject != "" {
		return name + " " + subject, true
	}
	return name, false
}

// acpBareToolName reports whether a title names the tool and nothing else:
// empty, the call's kind, or one word with no path or quote in it ("read",
// "bash", "Terminal").
func acpBareToolName(title, kind string) bool {
	title = strings.TrimSpace(title)
	return title == "" || strings.EqualFold(title, kind) || !strings.ContainsAny(title, " /\\.`\"'")
}

// acpSubjectKeys are the fields of a tool's input that name what it works
// on, in the order they are looked for.
var acpSubjectKeys = []string{"command", "cmd", "filePath", "file_path", "path", "pattern", "query", "url"}

// subject is what a call works on: its first file, by its path in cwd when
// it lies there, else the first field of its input that names it, on one
// line and cut short.
func (t *acpToolState) subject(cwd string) string {
	for _, l := range t.locations {
		if p := strings.TrimSpace(l.Path); p != "" {
			return acpShortPath(p, cwd)
		}
	}
	var input map[string]json.RawMessage
	if json.Unmarshal(t.rawInput, &input) != nil {
		return ""
	}
	for _, k := range acpSubjectKeys {
		raw, ok := input[k]
		if !ok {
			continue
		}
		var v string
		if json.Unmarshal(raw, &v) != nil {
			var parts []string
			if json.Unmarshal(raw, &parts) != nil {
				continue
			}
			v = strings.Join(parts, " ")
		}
		if v = strings.Join(strings.Fields(v), " "); v == "" {
			continue
		}
		if k == "filePath" || k == "file_path" || k == "path" {
			v = acpShortPath(v, cwd)
		}
		if r := []rune(v); len(r) > acpSubjectRunes {
			v = string(r[:acpSubjectRunes]) + "..."
		}
		return v
	}
	return ""
}

// acpSubjectRunes bounds what a tool line quotes of a call's input.
const acpSubjectRunes = 100

// acpShortPath is p relative to cwd when it lies inside it, else p.
func acpShortPath(p, cwd string) string {
	if cwd == "" || !filepath.IsAbs(p) {
		return p
	}
	rel, err := filepath.Rel(cwd, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return p
	}
	return filepath.ToSlash(rel)
}

// mergedPermission fills a permission request with what earlier updates
// said about the same tool call: an agent may send the request with the
// tool call's id alone.
//
// The call is also shown before the person is asked: an editor renders a
// prompt only for a call it has seen, and the web UI puts the prompt under
// the call's row.
func (s *acpStreamState) mergedPermission(req acpPermissionRequest) acpPermissionRequest {
	if req.ToolCall.ToolCallID == "" {
		return req
	}
	t := s.toolOf(req.ToolCall.ToolCallID)
	if t.title == "" {
		t.title = strings.TrimSpace(req.ToolCall.Title)
	}
	if t.kind == "" {
		t.kind = req.ToolCall.Kind
	}
	if len(t.content) == 0 {
		t.content = req.ToolCall.Content
	}
	if len(t.rawInput) == 0 && len(req.ToolCall.RawInput) > 0 && string(req.ToolCall.RawInput) != "null" {
		t.rawInput = req.ToolCall.RawInput
	}
	if len(t.locations) == 0 {
		t.locations = req.ToolCall.Locations
	}
	s.report(t, true)
	if req.ToolCall.Name == "" {
		req.ToolCall.Name = t.name
	}
	if strings.TrimSpace(req.ToolCall.Title) == "" {
		req.ToolCall.Title = t.title
	}
	if req.ToolCall.Kind == "" {
		req.ToolCall.Kind = t.kind
	}
	if len(req.ToolCall.Content) == 0 {
		req.ToolCall.Content = t.content
	}
	if len(req.ToolCall.RawInput) == 0 || string(req.ToolCall.RawInput) == "null" {
		req.ToolCall.RawInput = t.rawInput
	}
	if len(req.ToolCall.Locations) == 0 {
		req.ToolCall.Locations = t.locations
	}
	return req
}

// acpContentText reads the text of a content block; other kinds become a
// short note.
func acpContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var c struct {
		Type string `json:"type"`
		Text string `json:"text"`
		URI  string `json:"uri"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return ""
	}
	switch c.Type {
	case "text", "", "reasoning":
		return c.Text
	case "resource_link":
		if c.Name != "" {
			return "[" + c.Name + "](" + c.URI + ")"
		}
		return c.URI
	case "image", "audio", "resource":
		return "[" + c.Type + "]"
	default:
		// A kind this client does not know says nothing it could show.
		return ""
	}
}

// acpContentType reads the type of a content block.
func acpContentType(raw json.RawMessage) string {
	var c struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &c)
	return c.Type
}

func (s *acpStreamState) partial() *Response {
	return &Response{Content: s.text.String(), Reasoning: s.reasoning.String(), StopReason: "end_turn"}
}

// acpStopNotes say why an agent stopped short of an ordinary end. Coddy's
// own stop reasons are not used for them: max_tokens would have the loop ask
// the agent to go on in words written for a model.
var acpStopNotes = map[string]string{
	"max_tokens":        "(the agent stopped: it reached its output limit)",
	"max_turn_requests": "(the agent stopped: it reached its limit of model requests for one prompt)",
	"refusal":           "(the agent refused to continue)",
}

func (s *acpStreamState) finish(res acpsdk.PromptResponse) *Response {
	s.endTools()
	if note := acpStopNotes[string(res.StopReason)]; note != "" {
		if s.text.Len() > 0 {
			note = "\n\n" + note
		}
		s.addText(note)
	}
	if strings.TrimSpace(s.text.String()) == "" {
		s.addText(acpEmptyAnswer)
	}
	r := s.partial()
	if u := res.Usage; u != nil {
		r.InputTokens = u.InputTokens
		r.OutputTokens = u.OutputTokens
		if u.CachedReadTokens != nil {
			r.CachedInputTokens = *u.CachedReadTokens
		}
		if u.ThoughtTokens != nil {
			r.ReasoningTokens = *u.ThoughtTokens
		}
	}
	return r
}

// applySelection brings the session to the model, mode and reasoning level
// the call asks for; what the call does not name goes back to what the
// session started with, so a choice of an earlier turn never sticks.
func (p *acpProvider) applySelection(ctx context.Context, proc *acpProcess, sessionID string, conv *Conversation) error {
	def := proc.defaultsOf(sessionID)
	model := strings.TrimSpace(p.in.Model)
	if model == "" || model == acpDefaultModel {
		model = def.model
	}
	if model != "" {
		if err := proc.selectModel(ctx, sessionID, model); err != nil {
			return err
		}
	}
	mode := p.in.ACP.Modes.For(conv.Mode)
	if mode == "" {
		mode = def.mode
	}
	if mode != "" {
		if err := proc.selectMode(ctx, sessionID, mode); err != nil {
			return err
		}
	}
	// The reasoning level is a preference, not a guarantee: a mode change
	// may move it on the agent's side, and some agents refuse a level a
	// mode does not take. A level this call does not ask for undoes only a
	// level an earlier call set; a refusal leaves the agent's own.
	thought, asked := proc.offeredThought(sessionID, p.in.ReasoningEffort)
	undo := false
	if !asked {
		thought, undo = proc.thoughtToUndo(sessionID)
	}
	if thought.value != "" {
		var err error
		if asked {
			err = proc.selectThought(ctx, sessionID, thought)
		} else if undo {
			err = proc.undoThought(ctx, sessionID, thought)
		}
		if err != nil {
			var acpErr *ACPError
			if !errors.As(err, &acpErr) || (acpErr.Kind != ACPErrorSelect && acpErr.Kind != ACPErrorRPC) {
				return err
			}
			proc.log.Debug("acp agent kept its own reasoning level", "agent", proc.spec.label(), "level", thought.value, "error", err)
		}
	}
	return nil
}

// decidePermission answers the agent's request to run one of its tools.
func (p *acpProvider) decidePermission(ctx context.Context, conv *Conversation, req acpPermissionRequest) acpPermissionOutcome {
	seen := make(map[string]bool, len(req.Options))
	for _, option := range req.Options {
		if option.OptionID == "" || seen[option.OptionID] {
			return acpPermissionOutcome{Outcome: "cancelled"}
		}
		seen[option.OptionID] = true
	}
	policy := p.in.ACP.EffectivePermissions()
	if conv.Mode == "plan" || conv.Mode == "ask" || policy == config.ACPPermissionsDeny {
		return acpAnswer(req.Options, "reject_once", "reject_always")
	}
	tc := req.ToolCall
	name := tc.Name
	if name == "" {
		name = tc.Meta.ClaudeCode.ToolName
	}
	prompt := PermissionRequest{
		ToolCallID: tc.ToolCallID, Title: tc.Title, Kind: tc.Kind, ToolName: name,
		InputJSON: string(tc.RawInput), Command: acpPermissionCommand(tc),
	}
	var guard PermissionGuard
	if conv.GuardPermission != nil {
		var err error
		guard, err = conv.GuardPermission(ctx, prompt)
		if err != nil || guard.Decision == "deny" {
			return acpAnswer(req.Options, "reject_once", "reject_always")
		}
	}
	if ctx.Err() != nil {
		return acpPermissionOutcome{Outcome: "cancelled"}
	}
	// An agent's permanent mode choice can discard history or authorize
	// future calls without consulting Coddy. Require a one-time decision.
	prompt.Forced = guard.Decision == "ask" || tc.Kind == "switch_mode"
	auto := guard.Decision == "allow" || policy == config.ACPPermissionsAllow ||
		conv.PermissionMode == config.PermModeBypass || (conv.PermissionMode == config.PermModeAcceptEdits && tc.Kind == "edit")
	if !conv.AskEveryTime && !prompt.Forced && auto {
		return acpAnswer(req.Options, "allow_once")
	}
	if conv.AskPermission == nil {
		return acpAnswer(req.Options, "reject_once", "reject_always")
	}
	prompt.Body = acpPermissionBody(tc)
	if guard.Reason != "" {
		prompt.Body = guard.Reason + "\n\n" + prompt.Body
	}
	prompt.GrantScope, prompt.GrantDescription = p.acpGrantScope(conv, prompt.Command)
	options, back := acpPromptOptions(req.Options)
	if prompt.Forced || (tc.Kind == "execute" && prompt.GrantScope == "") {
		filtered := options[:0]
		for _, opt := range options {
			if opt.Kind != "allow_always" {
				filtered = append(filtered, opt)
			}
		}
		options = filtered
		delete(back, coddyOptionAllowAlways)
	}
	prompt.Options = options
	answer, err := conv.AskPermission(ctx, prompt)
	if ctx.Err() != nil {
		// The prompt was cancelled while the person decided.
		return acpPermissionOutcome{Outcome: "cancelled"}
	}
	if err == nil && !answer.Cancelled {
		if id, ok := back[answer.OptionID]; ok {
			return acpPermissionOutcome{Outcome: "selected", OptionID: id}
		}
	}
	// A refusal, a dismissed prompt or nobody to answer: the agent is told
	// no, not that the turn ended.
	return acpAnswer(req.Options, "reject_once", "reject_always")
}

// acpAnswer selects the agent's first option of the kinds, in order; with
// none of them offered the request is answered cancelled.
func acpAnswer(options []acpPermissionOption, kinds ...string) acpPermissionOutcome {
	for _, k := range kinds {
		for _, o := range options {
			if o.Kind == k {
				return acpPermissionOutcome{Outcome: "selected", OptionID: o.OptionID}
			}
		}
	}
	return acpPermissionOutcome{Outcome: "cancelled"}
}

// The option ids of Coddy's own permission prompts (internal/permission):
// every surface knows them, a surface's shortcut answers (bypass, a refusal
// nobody saw) use them, and the web UI draws the reject button by its id.
const (
	coddyOptionAllow       = "allow"
	coddyOptionAllowAlways = "allow_always"
	coddyOptionReject      = "reject"
)

// acpPromptOptions turns the agent's options into the options of Coddy's
// prompt - allow, allow always when the agent offers it, reject - and the
// map back to the agent's option ids.
func acpPromptOptions(agent []acpPermissionOption) ([]PermissionOption, map[string]string) {
	first := func(kinds ...string) (acpPermissionOption, bool) {
		for _, k := range kinds {
			for _, o := range agent {
				if o.Kind == k {
					return o, true
				}
			}
		}
		return acpPermissionOption{}, false
	}
	var out []PermissionOption
	back := map[string]string{}
	add := func(id, name, kind string, o acpPermissionOption) {
		label := strings.TrimSpace(o.Name)
		if label == "" {
			label = name
		}
		out = append(out, PermissionOption{ID: id, Name: label, Kind: kind})
		back[id] = o.OptionID
	}
	if o, ok := first("allow_once"); ok {
		add(coddyOptionAllow, "Allow", o.Kind, o)
	}
	if o, ok := first("allow_always"); ok && back[coddyOptionAllow] != o.OptionID {
		add(coddyOptionAllowAlways, "Allow always", "allow_always", o)
	}
	if o, ok := first("reject_once", "reject_always"); ok {
		add(coddyOptionReject, "Reject", o.Kind, o)
	} else {
		// The person can always say no; the agent then hears cancelled.
		out = append(out, PermissionOption{ID: coddyOptionReject, Name: "Reject", Kind: "reject_once"})
	}
	return out, back
}

// acpPermissionCommand is the shell command a permission request asks to
// run: the command (or cmd) an execute call carries in its input, the field
// agents name it by. A request of another kind, or one whose input names no
// command as a string, is about no command Coddy could tell from another.
func acpPermissionCommand(tc acpPermissionToolCall) string {
	if tc.Kind != "execute" {
		return ""
	}
	dec := json.NewDecoder(bytes.NewReader(tc.RawInput))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') || !dec.More() {
		return ""
	}
	key, err := dec.Token()
	if err != nil || (key != "command" && key != "cmd") {
		return ""
	}
	var command string
	if dec.Decode(&command) != nil || strings.TrimSpace(command) == "" || dec.More() {
		return ""
	}
	if _, err = dec.Token(); err != nil {
		return ""
	}
	if _, err = dec.Token(); err != io.EOF {
		return ""
	}
	return command
}

func (p *acpProvider) acpGrantScope(conv *Conversation, command string) (string, string) {
	if command == "" || strings.TrimSpace(p.in.Name) == "" || conv.SessionID == "" || !filepath.IsAbs(conv.CWD) {
		return "", ""
	}
	spec, err := resolveACPSpec(p.in, conv.SessionID, conv.CWD)
	if err != nil {
		return "", ""
	}
	cwd := conv.CWD
	if spec.dir != "" {
		cwd = spec.dir
	}
	if !filepath.IsAbs(cwd) {
		return "", ""
	}
	cwd = filepath.Clean(cwd)
	processDir := spec.dir
	if processDir == "" {
		processDir = spec.sessionCWD
	}
	if !filepath.IsAbs(processDir) {
		return "", ""
	}
	processDir = filepath.Clean(processDir)
	key, err := json.Marshal(append([]string{spec.key, cwd, processDir, command}, spec.env...))
	if err != nil {
		return "", ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(key)), "ACP row " + strconv.Quote(p.in.Name) + "; session directory " + strconv.Quote(cwd) + "; process directory " + strconv.Quote(processDir) + "; exact command " + strconv.Quote(command) + ". The ACP agent may separately remember its own always option."
}

// acpSwitchPlan accepts only plan text, never an edit, resource link or
// arbitrary raw permission payload.
func acpSwitchPlan(tc acpPermissionToolCall) string {
	if tc.Kind != "switch_mode" {
		return ""
	}
	var input struct {
		Plan string `json:"plan"`
	}
	if json.Unmarshal(tc.RawInput, &input) == nil && strings.TrimSpace(input.Plan) != "" {
		return strings.TrimSpace(input.Plan)
	}
	var text []string
	for _, raw := range tc.Content {
		var item struct {
			Type    string
			Content struct{ Type, Text string }
		}
		if json.Unmarshal(raw, &item) == nil && item.Type == "content" && item.Content.Type == "text" {
			text = append(text, item.Content.Text)
		}
	}
	return strings.TrimSpace(strings.Join(text, "\n\n"))
}

// acpPermissionBody renders a tool call's content for the permission prompt.
func acpPermissionBody(tc acpPermissionToolCall) string {
	if plan := acpSwitchPlan(tc); plan != "" {
		return plan
	}
	parts := acpToolContentParts(tc.Content)
	if len(parts) == 0 && len(tc.RawInput) > 0 && string(tc.RawInput) != "null" {
		parts = append(parts, truncateForLog(string(tc.RawInput), 4000))
	}
	var paths []string
	for _, l := range tc.Locations {
		if l.Path != "" {
			paths = append(paths, l.Path)
		}
	}
	if len(paths) > 0 {
		parts = append(parts, "Paths: "+strings.Join(paths, ", "))
	}
	return strings.Join(parts, "\n\n")
}

// acpToolContentParts renders the content items of a tool call: a text as
// itself, an edit as the lines it takes out and puts in. A terminal of the
// client's is not shown: Coddy offers none.
func acpToolContentParts(content []json.RawMessage) []string {
	var parts []string
	for _, raw := range content {
		var item struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
			Path    string          `json:"path"`
			OldText *string         `json:"oldText"`
			NewText string          `json:"newText"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		switch item.Type {
		case "content":
			if t := acpContentText(item.Content); strings.TrimSpace(t) != "" {
				parts = append(parts, t)
			}
		case "diff":
			var b strings.Builder
			fmt.Fprintf(&b, "Edit %s\n", item.Path)
			if item.OldText != nil {
				for _, l := range strings.Split(*item.OldText, "\n") {
					b.WriteString("- " + l + "\n")
				}
			}
			for _, l := range strings.Split(item.NewText, "\n") {
				b.WriteString("+ " + l + "\n")
			}
			parts = append(parts, strings.TrimRight(b.String(), "\n"))
		}
	}
	return parts
}

// acpPermissions answers the permission requests of one prompt, each in a
// goroutine of its own so the stream keeps flowing while a person decides.
type acpPermissions struct {
	proc    *acpProcess
	mu      sync.Mutex
	pending map[chan<- acpPermissionOutcome]context.CancelFunc
	closed  bool
	// settled is signalled when a request is answered.
	settled chan struct{}
}

func newACPPermissions(proc *acpProcess) *acpPermissions {
	return &acpPermissions{proc: proc, pending: map[chan<- acpPermissionOutcome]context.CancelFunc{}, settled: make(chan struct{}, 1)}
}

// waiting reports whether a request waits for its answer.
func (a *acpPermissions) waiting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pending) > 0
}

func (a *acpPermissions) handle(ctx context.Context, reply chan<- acpPermissionOutcome, decide func(context.Context) acpPermissionOutcome) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		answer(reply, acpPermissionOutcome{Outcome: "cancelled"})
		return
	}
	pctx, cancel := context.WithCancel(ctx)
	a.pending[reply] = cancel
	a.mu.Unlock()
	go func() {
		outcome := decide(pctx)
		a.mu.Lock()
		_, still := a.pending[reply]
		delete(a.pending, reply)
		a.mu.Unlock()
		cancel()
		if still {
			// Not taken by cancelAll in the meantime: once a prompt is
			// cancelled, every request it held is answered cancelled.
			answer(reply, outcome)
		}
		select {
		case a.settled <- struct{}{}:
		default:
		}
	}()
}

// cancelAll answers every pending request cancelled, as the protocol asks of
// a client that cancels the prompt, and refuses any later one.
func (a *acpPermissions) cancelAll() {
	a.mu.Lock()
	a.closed = true
	pending := a.pending
	a.pending = map[chan<- acpPermissionOutcome]context.CancelFunc{}
	a.mu.Unlock()
	for reply, cancel := range pending {
		cancel()
		answer(reply, acpPermissionOutcome{Outcome: "cancelled"})
	}
}

// canClose reports whether the agent supports session/close.
func (p *acpProcess) canClose() bool {
	return p.init.AgentCapabilities.SessionCapabilities.Close != nil
}

// newSession opens an ACP discovery session without operator instructions.
func (p *acpProcess) newSession(ctx context.Context, cwd string) (string, error) {
	return p.newSessionWithSystemPrompt(ctx, cwd, "")
}

func (p *acpProcess) newSessionWithSystemPrompt(ctx context.Context, cwd, prompt string) (string, error) {
	defer p.beginSetup("")()
	var st acpSessionState
	if err := p.callSessionSetup(ctx, "session/new", cwd, "", prompt, &st); err != nil {
		return "", err
	}
	if st.SessionID == "" {
		return "", &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: "session/new", Message: "no sessionId in the result"}
	}
	if !p.rememberSession(st) {
		return "", &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: "session/new", Message: "sessionId is already in use"}
	}
	return st.SessionID, nil
}

func (p *acpProcess) rememberSession(st acpSessionState) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.states[st.SessionID] != nil {
		return false
	}
	p.opened.Add(1)
	if early := p.opening[st.SessionID]; early != nil {
		st.compact = *early
		st.compact.model = acpDefaults(st).model
		delete(p.opening, st.SessionID)
	}
	p.states[st.SessionID] = &st
	p.defaults[st.SessionID] = acpDefaults(st)
	return true
}

func acpDefaults(st acpSessionState) acpSessionDefaults {
	var def acpSessionDefaults
	if opt, ok := optionOf(st.ConfigOptions, "model"); ok {
		def.model = opt.current()
	} else if st.Models != nil {
		def.model = st.Models.CurrentModelID
	}
	if opt, ok := optionOf(st.ConfigOptions, "mode"); ok {
		def.mode = opt.current()
	} else if st.Modes != nil {
		def.mode = st.Modes.CurrentModeID
	}
	return def
}

// hasSession reports whether this process opened the session and did not
// close it.
func (p *acpProcess) hasSession(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.states[id]
	return ok
}

func (p *acpProcess) defaultsOf(id string) acpSessionDefaults {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.defaults[id]
}

// closeSession forgets a session and, when the agent supports it, closes it
// in the background.
func (p *acpProcess) closeSession(id string) {
	p.retireACPBinding(id, false)
}

// An ID in a journal may already be in use by another process.
func (p *acpProcess) retireACPBinding(id string, journaled bool) {
	if id == "" {
		return
	}
	p.mu.Lock()
	delete(p.states, id)
	delete(p.defaults, id)
	delete(p.thoughtSet, id)
	p.mu.Unlock()
	caps := p.init.AgentCapabilities
	if !p.canClose() || !p.alive() || (journaled && (caps.LoadSession || caps.SessionCapabilities.Resume != nil)) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), acpCloseTimeout)
		defer cancel()
		_ = p.call(ctx, "session/close", acpsdk.CloseSessionRequest{SessionId: acpsdk.SessionId(id)}, nil)
	}()
}

// stateOf returns a copy of what the agent last reported about a session.
func (p *acpProcess) stateOf(id string) acpSessionState {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.states[id]
	if st == nil {
		return acpSessionState{SessionID: id}
	}
	out := *st
	out.ConfigOptions = append([]acpConfigOption(nil), st.ConfigOptions...)
	if st.Modes != nil {
		m := *st.Modes
		out.Modes = &m
	}
	if st.Models != nil {
		m := *st.Models
		out.Models = &m
	}
	return out
}

func (p *acpProcess) storeOptions(id string, opts []acpConfigOption) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// The result of session/set_config_option carries the complete list, so
	// a non-nil empty one is the agent reporting that no options remain, not
	// the absence of a list: applying it is what invalidates a reasoning
	// override whose option just went away.
	if st := p.states[id]; st != nil && opts != nil {
		st.ConfigOptions = opts
		p.dropMovedThoughtLocked(id, opts)
	}
}

// dropMovedThoughtLocked forgets a reasoning override once the agent's own
// options no longer show it standing. If the same value later comes back, it
// is the agent's value again, not the rest of the override. The caller holds
// p.mu.
func (p *acpProcess) dropMovedThoughtLocked(id string, opts []acpConfigOption) {
	ownership, ok := p.thoughtSet[id]
	if !ok || ownership.optionID == "" || ownership.value == "" {
		return
	}
	opt, ok := configOptionByID(opts, ownership.optionID)
	if !ok || opt.current() != ownership.value {
		delete(p.thoughtSet, id)
	}
}

// optionOf returns the first select config option of a category (or,
// failing that, with that id).
func optionOf(opts []acpConfigOption, category string) (acpConfigOption, bool) {
	if i := optionIndex(opts, category); i >= 0 {
		return opts[i], true
	}
	return acpConfigOption{}, false
}

// optionIndex is the position of the select option of category: the one the
// agent puts in that category, or else the one whose id is its name.
func optionIndex(opts []acpConfigOption, category string) int {
	for i, o := range opts {
		if o.Category == category && (o.Type == "" || o.Type == "select") {
			return i
		}
	}
	for i, o := range opts {
		if o.ID == category && (o.Type == "" || o.Type == "select") {
			return i
		}
	}
	return -1
}

// thoughtLevelOptionOf returns the option Coddy treats as the reasoning
// level selector. Some agents put a boolean thinking toggle into the same
// category before the option that carries the levels; the toggle's false and
// true are not levels, so the first option with other values wins. When every
// candidate is boolean-shaped the first one keeps the category's ordinary
// ordering, which also lets an agent whose only thought control is such a
// toggle keep working.
func thoughtLevelOptionOf(opts []acpConfigOption) (acpConfigOption, bool) {
	indexes := optionIndexes(opts, "thought_level")
	if len(indexes) == 0 {
		return acpConfigOption{}, false
	}
	for _, i := range indexes {
		if !acpBooleanSelect(opts[i]) {
			return opts[i], true
		}
	}
	return opts[indexes[0]], true
}

// optionIndexes is optionIndex with every match: first the options of the
// category in the agent's order, else the ones whose id is its name.
func optionIndexes(opts []acpConfigOption, category string) []int {
	var out []int
	for i, o := range opts {
		if o.Category == category && (o.Type == "" || o.Type == "select") {
			out = append(out, i)
		}
	}
	if len(out) > 0 {
		return out
	}
	for i, o := range opts {
		if o.ID == category && (o.Type == "" || o.Type == "select") {
			out = append(out, i)
		}
	}
	return out
}

// acpBooleanSelect reports whether every value of the option is false or
// true. Cursor exposes boolean model parameters as such select options for a
// client that does not advertise boolean config options.
func acpBooleanSelect(opt acpConfigOption) bool {
	values := opt.values()
	if len(values) == 0 {
		return false
	}
	falseSeen, trueSeen := false, false
	for _, v := range values {
		switch strings.ToLower(v.Value) {
		case "false":
			falseSeen = true
		case "true":
			trueSeen = true
		default:
			return false
		}
	}
	return falseSeen && trueSeen
}

func (p *acpProcess) setOption(ctx context.Context, sessionID, configID, value string) error {
	_, err := p.setOptionEcho(ctx, sessionID, configID, value)
	return err
}

// setOptionEcho is setOption plus whether the answer carried the complete
// option list, which is what tells a positive contradiction of the write
// (the agent reporting another current value) apart from an agent that
// answers without echoing its options at all.
func (p *acpProcess) setOptionEcho(ctx context.Context, sessionID, configID, value string) (bool, error) {
	var res acpSetConfigOptionResult
	req := acpsdk.SetSessionConfigOptionRequest{ValueId: &acpsdk.SetSessionConfigOptionValueId{SessionId: acpsdk.SessionId(sessionID), ConfigId: acpsdk.SessionConfigId(configID), Value: acpsdk.SessionConfigValueId(value)}}
	if err := p.call(ctx, "session/set_config_option", req, &res); err != nil {
		return false, err
	}
	p.storeOptions(sessionID, res.ConfigOptions)
	return res.ConfigOptions != nil, nil
}

// acpModelParameter is one parameter of a model id of the form
// base[param=value,...], the shape Cursor's variants model picker exposed.
type acpModelParameter struct {
	id    string
	value string
}

// parseACPParameterizedModelID reads base[param=value,...]. It is strict:
// malformed brackets are not a parameterized id at all, so a model an agent
// genuinely offers under such a name keeps the exact-match path above.
func parseACPParameterizedModelID(model string) (string, []acpModelParameter, bool) {
	open := strings.IndexByte(model, '[')
	if open <= 0 || !strings.HasSuffix(model, "]") {
		return "", nil, false
	}
	base := model[:open]
	inner := model[open+1 : len(model)-1]
	if strings.ContainsAny(inner, "[]") {
		return "", nil, false
	}
	if inner == "" {
		return base, nil, true
	}
	parts := strings.Split(inner, ",")
	params := make([]acpModelParameter, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		id, value, ok := strings.Cut(part, "=")
		id = strings.TrimSpace(id)
		value = strings.TrimSpace(value)
		if !ok || id == "" || value == "" || seen[id] {
			return "", nil, false
		}
		seen[id] = true
		params = append(params, acpModelParameter{id: id, value: value})
	}
	return base, params, true
}

// configOptionByID returns a select option by its unique id.
func configOptionByID(opts []acpConfigOption, id string) (acpConfigOption, bool) {
	for _, o := range opts {
		if o.ID == id && (o.Type == "" || o.Type == "select") {
			return o, true
		}
	}
	return acpConfigOption{}, false
}

// selectModel selects the model through the agent's model config option,
// else through session/set_model.
func (p *acpProcess) selectModel(ctx context.Context, sessionID, model string) error {
	st := p.stateOf(sessionID)
	if opt, ok := optionOf(st.ConfigOptions, "model"); ok {
		if opt.current() == model {
			// Already there, whether or not the agent lists it.
			return nil
		}
		values := opt.values()
		for _, v := range values {
			if v.Value == model {
				if opt.current() == model {
					return nil
				}
				return p.setOption(ctx, sessionID, opt.ID, model)
			}
		}
		if base, params, ok := parseACPParameterizedModelID(model); ok {
			return p.selectParameterizedModel(ctx, sessionID, opt.ID, model, base, params, valueIDs(values))
		}
		return p.notOffered("model", model, valueIDs(values))
	}
	if st.Models != nil {
		if st.Models.CurrentModelID == model {
			return nil
		}
		selectLegacy := func(target string) error {
			if st.Models.CurrentModelID == target {
				return nil
			}
			if err := p.call(ctx, "session/set_model", acpSetModelParams{SessionID: sessionID, ModelID: target}, nil); err != nil {
				return err
			}
			p.mu.Lock()
			if s := p.states[sessionID]; s != nil && s.Models != nil {
				s.Models.CurrentModelID = target
			}
			p.mu.Unlock()
			return nil
		}
		var ids []string
		for _, m := range st.Models.AvailableModels {
			ids = append(ids, m.ModelID)
			if m.ModelID == model {
				return selectLegacy(model)
			}
		}
		if base, params, ok := parseACPParameterizedModelID(model); ok && len(params) == 0 {
			// The legacy API has no parameter options. An empty parameter list
			// is still exact: there is nothing to apply beyond the base model,
			// which is also how a literal model named default stays selectable
			// as default[]. An exact bracketed id already won above.
			for _, m := range st.Models.AvailableModels {
				if m.ModelID == base {
					return selectLegacy(base)
				}
			}
		}
		return p.notOffered("model", model, ids)
	}
	return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: fmt.Sprintf("the agent offers no model selection; use the model %q to keep its own", acpDefaultModel)}
}

// selectParameterizedModel applies a saved variant id to an agent that now
// exposes the base model and its parameters separately. The exact model values
// were already tried by selectModel, so an agent still offering the variant id
// verbatim is untouched. The serialized parameters are the meaning of the old
// id, so they are replayed after the base model: the agent answers every set
// with the options as they stand then, and a parameter already at its value is
// not written again.
func (p *acpProcess) selectParameterizedModel(ctx context.Context, sessionID, modelOptionID, original, base string, params []acpModelParameter, offered []string) error {
	st := p.stateOf(sessionID)
	modelOption, ok := configOptionByID(st.ConfigOptions, modelOptionID)
	if !ok {
		return p.notOffered("model", original, offered)
	}
	if modelOption.current() != base {
		baseOffered := false
		for _, v := range modelOption.values() {
			if v.Value == base {
				baseOffered = true
				break
			}
		}
		if !baseOffered {
			return p.notOffered("model", original, offered)
		}
		if err := p.setOption(ctx, sessionID, modelOptionID, base); err != nil {
			return err
		}
	}
	for _, param := range params {
		if err := p.selectModelParameter(ctx, sessionID, original, param); err != nil {
			return err
		}
	}
	return nil
}

// selectModelParameter applies one parameter of a serialized variant id. The
// agent's answer to the model selection replaced the option set, so the option
// is looked up anew for every parameter. A parameter absent from that set is
// not written: the variants serialization also carried single-value parameters
// the picker has no reason to offer, and those cannot take another value.
func (p *acpProcess) selectModelParameter(ctx context.Context, sessionID, original string, param acpModelParameter) error {
	opt, ok := configOptionByID(p.stateOf(sessionID).ConfigOptions, param.id)
	if !ok {
		p.log.Debug("acp agent does not offer a serialized model parameter; keeping its own value", "agent", p.spec.label(), "parameter", param.id, "model", original)
		return nil
	}
	if opt.current() == param.value {
		p.ownedBySerializedModel(sessionID, opt)
		return nil
	}
	for _, v := range opt.values() {
		if v.Value == param.value {
			if err := p.setOption(ctx, sessionID, param.id, param.value); err != nil {
				return err
			}
			p.ownedBySerializedModel(sessionID, opt)
			return nil
		}
	}
	return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: fmt.Sprintf("the agent offers no value %q for parameter %q of the model %q; it offers: %s", param.value, param.id, original, strings.Join(valueIDs(opt.values()), ", "))}
}

// ownedBySerializedModel drops the per-turn ownership of a reasoning level the
// serialized model id just named. Otherwise a later thoughtToUndo would mistake
// that explicit part of the model for a level an earlier call had chosen and
// reset it. Other parameters have no such ownership to clear.
func (p *acpProcess) ownedBySerializedModel(sessionID string, opt acpConfigOption) {
	p.mu.Lock()
	if p.thoughtSet[sessionID].optionID == opt.ID {
		delete(p.thoughtSet, sessionID)
	}
	p.mu.Unlock()
}

// selectMode selects the mode through the agent's mode config option, else
// through session/set_mode.
func (p *acpProcess) selectMode(ctx context.Context, sessionID, mode string) error {
	st := p.stateOf(sessionID)
	if opt, ok := optionOf(st.ConfigOptions, "mode"); ok {
		if opt.current() == mode {
			return nil
		}
		values := opt.values()
		for _, v := range values {
			if v.Value == mode {
				if opt.current() == mode {
					return nil
				}
				echo, err := p.setOptionEcho(ctx, sessionID, opt.ID, mode)
				if err != nil {
					return err
				}
				if echo {
					selected, ok := configOptionByID(p.stateOf(sessionID).ConfigOptions, opt.ID)
					if !ok || selected.current() != mode {
						return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: fmt.Sprintf("the agent did not select mode %q", mode)}
					}
				}
				return nil
			}
		}
		return p.notOffered("mode", mode, valueIDs(values))
	}
	if st.Modes != nil {
		if st.Modes.CurrentModeID == mode {
			return nil
		}
		var ids []string
		for _, m := range st.Modes.AvailableModes {
			ids = append(ids, m.ID)
			if m.ID == mode {
				if st.Modes.CurrentModeID == mode {
					return nil
				}
				if err := p.call(ctx, "session/set_mode", acpsdk.SetSessionModeRequest{SessionId: acpsdk.SessionId(sessionID), ModeId: acpsdk.SessionModeId(mode)}, nil); err != nil {
					return err
				}
				p.mu.Lock()
				if s := p.states[sessionID]; s != nil && s.Modes != nil {
					s.Modes.CurrentModeID = mode
				}
				p.mu.Unlock()
				return nil
			}
		}
		return p.notOffered("mode", mode, ids)
	}
	return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: fmt.Sprintf("the agent offers no modes, so acp.modes cannot select %q", mode)}
}

// acpThoughtTarget is one value of one thought_level config option.
type acpThoughtTarget struct {
	optionID string
	value    string
}

// offeredThought returns the agent's value for a reasoning level when its
// thought_level option offers it.
func (p *acpProcess) offeredThought(sessionID, level string) (acpThoughtTarget, bool) {
	level = strings.TrimSpace(level)
	if level == "" {
		return acpThoughtTarget{}, false
	}
	opt, ok := thoughtLevelOptionOf(p.stateOf(sessionID).ConfigOptions)
	if !ok {
		return acpThoughtTarget{}, false
	}
	for _, v := range opt.values() {
		if strings.EqualFold(v.Value, level) {
			return acpThoughtTarget{optionID: opt.ID, value: v.Value}, true
		}
	}
	return acpThoughtTarget{}, false
}

// selectThought selects a value of the agent's thought_level option and
// records the baseline of that same option, so a later call that names no
// level can restore it. A level already standing is not an override of this
// call: it is the agent's own value unless an earlier override put it there.
func (p *acpProcess) selectThought(ctx context.Context, sessionID string, target acpThoughtTarget) error {
	st := p.stateOf(sessionID)
	opt, ok := configOptionByID(st.ConfigOptions, target.optionID)
	if !ok {
		return nil
	}
	valid := false
	for _, v := range opt.values() {
		if v.Value == target.value {
			valid = true
			break
		}
	}
	if !valid {
		return p.notOffered("reasoning level", target.value, valueIDs(opt.values()))
	}
	if opt.current() == target.value {
		return nil
	}
	baseline := opt.current()
	p.mu.Lock()
	if previous, ok := p.thoughtSet[sessionID]; ok && previous.optionID == target.optionID && previous.value == opt.current() {
		// The standing value is the previous override, not the baseline.
		baseline = previous.baseline
	}
	p.mu.Unlock()
	echo, err := p.setOptionEcho(ctx, sessionID, target.optionID, target.value)
	if err != nil {
		return err
	}
	// An answer carrying the complete list is authoritative: when it shows a
	// current value other than the one just written, the write did not stick
	// and there is no override to own. An agent answering without its options
	// gives no such evidence, so the override is owned optimistically: undoing
	// it later writes the baseline back, which is a no-op where the write
	// never stood.
	if echo {
		opt, ok := configOptionByID(p.stateOf(sessionID).ConfigOptions, target.optionID)
		if !ok || opt.current() != target.value {
			return nil
		}
	}
	p.mu.Lock()
	p.thoughtSet[sessionID] = acpThoughtOwnership{optionID: target.optionID, value: target.value, baseline: baseline}
	p.mu.Unlock()
	return nil
}

// thoughtToUndo returns the baseline of the reasoning override a call before
// this one wrote, when that override still stands on the same option and the
// baseline is still offered. An option the agent moved, replaced or removed
// belongs to the agent again.
func (p *acpProcess) thoughtToUndo(sessionID string) (acpThoughtTarget, bool) {
	p.mu.Lock()
	ownership, ok := p.thoughtSet[sessionID]
	p.mu.Unlock()
	if !ok || ownership.optionID == "" || ownership.value == "" || ownership.baseline == "" || ownership.baseline == ownership.value {
		return acpThoughtTarget{}, false
	}
	opt, ok := configOptionByID(p.stateOf(sessionID).ConfigOptions, ownership.optionID)
	if !ok || opt.current() != ownership.value {
		p.mu.Lock()
		delete(p.thoughtSet, sessionID)
		p.mu.Unlock()
		return acpThoughtTarget{}, false
	}
	valid := false
	for _, v := range opt.values() {
		if v.Value == ownership.baseline {
			valid = true
			break
		}
	}
	if !valid {
		// The baseline is out of the option's current values: undoing now is
		// impossible, but the override still belongs to Coddy while it stands.
		return acpThoughtTarget{}, false
	}
	return acpThoughtTarget{optionID: ownership.optionID, value: ownership.baseline}, true
}

// undoThought writes the baseline of a reasoning override back to the option
// that carried the override. It records no new ownership: the restored value
// is the agent's baseline again, not another per-turn choice.
func (p *acpProcess) undoThought(ctx context.Context, sessionID string, target acpThoughtTarget) error {
	opt, ok := configOptionByID(p.stateOf(sessionID).ConfigOptions, target.optionID)
	if !ok {
		return nil
	}
	valid := false
	for _, v := range opt.values() {
		if v.Value == target.value {
			valid = true
			break
		}
	}
	if !valid {
		return p.notOffered("reasoning level", target.value, valueIDs(opt.values()))
	}
	if opt.current() != target.value {
		// Revalidate before writing: a notification landing since
		// thoughtToUndo decided can have moved the option to the agent's own
		// value, and the baseline must never overwrite that.
		p.mu.Lock()
		ownership, owned := p.thoughtSet[sessionID]
		st := p.states[sessionID]
		standing := ""
		if st != nil {
			if fresh, ok := configOptionByID(st.ConfigOptions, target.optionID); ok {
				standing = fresh.current()
			}
		}
		p.mu.Unlock()
		if !owned || ownership.optionID != target.optionID || standing != ownership.value {
			return nil
		}
		if err := p.setOption(ctx, sessionID, target.optionID, target.value); err != nil {
			return err
		}
	}
	p.mu.Lock()
	delete(p.thoughtSet, sessionID)
	p.mu.Unlock()
	return nil
}

func (p *acpProcess) notOffered(what, value string, offered []string) error {
	sort.Strings(offered)
	msg := fmt.Sprintf("the agent offers no %s %q", what, value)
	if len(offered) > 0 {
		msg += "; it offers: " + strings.Join(offered, ", ")
	}
	return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: msg}
}

// ACPParameterizedModelBase returns the base model of a serialized variant id
// of the form base[param=value,...], the shape the variants picker of some
// agents exposed as an opaque model id.
func ACPParameterizedModelBase(model string) (string, bool) {
	base, _, ok := parseACPParameterizedModelID(strings.TrimSpace(model))
	return base, ok
}

func valueIDs(values []acpConfigValue) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, v.Value)
	}
	return out
}

// listACPModels lists what an acp row can serve: default (the agent's own
// model) and every model the agent offers in a new session.
func listACPModels(ctx context.Context, in ProviderInput) ([]ModelEntry, error) {
	spec, err := resolveACPSpec(in, "", "")
	if err != nil {
		return nil, err
	}
	entry, release, err := acpAgents.acquire(ctx, spec)
	if err != nil {
		return nil, err
	}
	defer release()
	proc := entry.proc
	cwd := spec.sessionCWD
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	sessionID, err := proc.newSession(ctx, cwd)
	if err != nil {
		return nil, err
	}
	defer proc.closeSession(sessionID)
	st := proc.stateOf(sessionID)
	out := []ModelEntry{{ID: acpDefaultModel, Name: "the agent's own model"}}
	seen := map[string]bool{acpDefaultModel: true}
	add := func(id, name string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, ModelEntry{ID: id, Name: name})
	}
	if opt, ok := optionOf(st.ConfigOptions, "model"); ok {
		for _, v := range opt.values() {
			id := v.Value
			if id == acpDefaultModel {
				id = "default[]"
			}
			add(id, v.Name)
		}
	} else if st.Models != nil {
		for _, m := range st.Models.AvailableModels {
			id := m.ModelID
			if id == acpDefaultModel {
				id = "default[]"
			}
			add(id, m.Name)
		}
	}
	return out, nil
}

// acpModelOffered reports whether id is still an exact model value of the
// session. Exact ids win over the compatibility base fallback everywhere.
func acpModelOffered(st acpSessionState, id string) bool {
	if opt, ok := optionOf(st.ConfigOptions, "model"); ok {
		for _, v := range opt.values() {
			if v.Value == id {
				return true
			}
		}
	}
	if st.Models != nil {
		for _, m := range st.Models.AvailableModels {
			if m.ModelID == id {
				return true
			}
		}
	}
	return false
}

// ACPThoughtLevels returns the reasoning levels the agent offers for modelID
// when that model is the one it is currently on: the values of its
// thought_level option. Cursor files the effort under that category. The
// call does not select a model, because selecting one writes some agents'
// configuration. A different model yields a nil slice. An agent that is on
// this model and offers no such option yields an empty slice.
func ACPThoughtLevels(ctx context.Context, in ProviderInput, modelID string) ([]string, error) {
	if in.Type == config.CursorProviderType {
		in = normalizeCursorACPInput(in)
	}
	spec, err := resolveACPSpec(in, "", "")
	if err != nil {
		return nil, err
	}
	entry, release, err := acpAgents.acquire(ctx, spec)
	if err != nil {
		return nil, err
	}
	defer release()
	proc := entry.proc
	cwd := spec.sessionCWD
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	newCtx, cancel := context.WithTimeout(ctx, acpSessionNewTimeout)
	sessionID, err := proc.newSession(newCtx, cwd)
	cancel()
	if err != nil {
		return nil, err
	}
	defer proc.closeSession(sessionID)
	st := proc.stateOf(sessionID)
	current := ""
	if opt, ok := optionOf(st.ConfigOptions, "model"); ok {
		current = opt.current()
	} else if st.Models != nil {
		current = st.Models.CurrentModelID
	}
	modelID = strings.TrimSpace(modelID)
	matches := modelID == current
	if !matches {
		if base, _, ok := parseACPParameterizedModelID(modelID); ok && !acpModelOffered(st, modelID) {
			matches = base == current
		}
	}
	if modelID != "" && modelID != acpDefaultModel && !matches {
		return nil, nil
	}
	opt, ok := thoughtLevelOptionOf(st.ConfigOptions)
	if !ok {
		return []string{}, nil
	}
	levels := make([]string, 0, len(opt.values()))
	for _, v := range opt.values() {
		if v.Value != "" {
			levels = append(levels, v.Value)
		}
	}
	return levels, nil
}
