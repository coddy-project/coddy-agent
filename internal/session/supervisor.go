package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// GoalCheckRequest is what the supervisor's check reads: the objective, the
// requirements the previous check tracked, and the evidence digest the
// harness built from the goal's turns (goal_digest.go).
type GoalCheckRequest struct {
	Objective string
	// Implicit says there is no goal: the objective is the latest request
	// (supervisor.enable).
	Implicit  bool
	Checklist []GoalItem
	Digest    string
	// Remaining is what the check that ran before this verification found
	// open; empty for the check itself.
	Remaining []string
}

// GoalCheckResult is one verdict.
type GoalCheckResult struct {
	Verdict   GoalVerdict
	Reason    string
	Remaining []string
	Checklist []GoalItem
	// Model is the model that answered.
	Model string
	// unverified is why the verifier could not confirm a met verdict;
	// verifyRan says this check asked the verifier at all.
	unverified string
	verifyRan  bool
}

// GoalJudge checks a finished goal turn against the objective, without tools.
type GoalJudge func(ctx context.Context, cfg *config.Config, st *State, req GoalCheckRequest) (GoalCheckResult, error)

// GoalVerifier confirms a met verdict by reading the workspace: the
// goal-verifier subagent (internal/agent/goal_verifier.go).
type GoalVerifier func(ctx context.Context, st *State, req GoalCheckRequest) (GoalCheckResult, error)

// SetGoalJudge replaces the model-based check. Tests use it to drive the
// continuation policy without a model.
func (m *Manager) SetGoalJudge(judge GoalJudge) { m.goalJudge = judge }

// SetGoalVerifier installs the workspace verification of a met verdict. A
// surface that runs no subagents leaves it unset and the check's verdict
// stands alone.
func (m *Manager) SetGoalVerifier(verify GoalVerifier) { m.goalVerifier = verify }

// LoopStopError is how the agent ends a turn its own loop guard stopped: the
// model kept repeating a call or a passage after every nudge. The supervisor
// takes it for a stuck turn rather than a failure.
type LoopStopError struct{ Msg string }

func (e *LoopStopError) Error() string { return e.Msg }

// goalCheckTimeout bounds one check; goalVerifyTimeout one verification run.
const (
	goalCheckTimeout  = 90 * time.Second
	goalVerifyTimeout = 4 * time.Minute
	// goalIdleTurnsLimit is how many goal turns in a row may end without a
	// single tool call before the goal is blocked: a model that only talks
	// is not making progress the next continuation would change.
	goalIdleTurnsLimit = 2
)

// agentCommandPrompts are the built-ins Agent.Run answers without a model
// turn; there is no work in them for the supervisor to check.
var agentCommandPrompts = []string{"/compact", "/plugin", "/export", "/worktree"}

func isAgentCommandPrompt(prompt []acp.ContentBlock) bool {
	if len(prompt) != 1 || prompt[0].Type != acp.ContentTypeText {
		return false
	}
	text := strings.TrimSpace(prompt[0].Text)
	for _, command := range agentCommandPrompts {
		if text == command || strings.HasPrefix(text, command+" ") || strings.HasPrefix(text, command+"\n") {
			return true
		}
	}
	return false
}

// goalRun is one run of the supervisor over a prompt: the turns it starts,
// the recoveries it has spent and whether the wrap-up already ran.
type goalRun struct {
	m      *Manager
	st     *State
	sender acp.UpdateSender
	cfg    *config.Config
	// persist is true for the session's goal, false for the implicit goal
	// of supervisor.enable, which lives only as long as the run.
	persist  bool
	implicit GoalState
	// goalID is the goal this run works on. The operator may pause, clear
	// or replace it from another surface while a check runs, outside the
	// turn lock: the run then leaves it alone.
	goalID string
	nudges int
	idle   int
	// files is what the migration rule found after the latest turn of the
	// session's goal (gate): the check of the same step reads it.
	files goalFiles
}

// stillOurs reports whether the goal is still the one this run started on
// and still active.
func (r *goalRun) stillOurs() bool {
	if !r.persist {
		return true
	}
	g := r.st.GetGoal()
	return g.ID == r.goalID && g.Active()
}

func (r *goalRun) goal() GoalState {
	if r.persist {
		return r.st.GetGoal()
	}
	return r.implicit
}

// update changes this run's goal while it is still ours and active; a goal
// paused, cleared or replaced meanwhile is left as the operator left it.
func (r *goalRun) update(notice string, fn func(*GoalState) bool) bool {
	if r.persist {
		return r.st.UpdateGoal(notice, func(g *GoalState) bool {
			if g.ID != r.goalID || !g.Active() {
				return false
			}
			return fn(g)
		})
	}
	return fn(&r.implicit)
}

// runSupervisedTurn runs one prompt of a top-level agent session. A /goal
// command is answered here, whichever surface or queue it came from; a turn
// of a session with an active goal (or any turn, with supervisor.enable) is
// checked when it ends, and unfinished work gets bounded continuation turns.
func (m *Manager) runSupervisedTurn(ctx context.Context, st *State, prompt []acp.ContentBlock, sender acp.UpdateSender, opts *PromptRunOpts) (stop string, runErr error) {
	topLevel := st.Subagent() == nil && (opts == nil || !opts.subagentTurn)
	var first *llm.GoalTurn
	var autonomousGoal bool
	if topLevel {
		if kickoff := opts.takeGoalKickoff(); kickoff != nil {
			// The first turn of a session a goal chain opened, decided again
			// here under the turn lock: what happened while it waited for a
			// retry - the goal replaced, a person's turn that ran there first
			// - drops it.
			if !m.chainKickoffPending(st, kickoff.goalID) || st.GetMode() != string(ModeAgent) {
				return string(acp.StopReasonEndTurn), nil
			}
			first = kickoff.marker
			autonomousGoal = true
		} else if cmd, attachments, modelAuthored := goalCommandForTurn(ctx, st, prompt); cmd.Kind != GoalCommandNone && !hasQueuedPromptBatch(ctx, st.GetID()) {
			var notice string
			var err error
			prompt, first, notice, err = m.applyGoalCommand(st, cmd, attachments, opts)
			if err != nil {
				notice = err.Error()
			}
			if first == nil {
				// No turn reads the pictures the composer sent with the
				// command; left pending, they would ride with the next prompt.
				st.TakePendingImageParts()
				m.answerGoalCommand(st, sender, notice)
				return string(acp.StopReasonEndTurn), nil
			}
			if modelAuthored {
				autonomousGoal = true
				// A queued session_goal kickoff or resume is auxiliary, even
				// when its drain or interrupt inherited a user turn observer.
				var finish func()
				ctx, finish = llm.WithRequestTurn(ctx, llm.RequestTurnAuxiliary)
				defer finish()
			}
		}
		m.Attention.BeginTurn()
		defer func() {
			m.Attention.EndTurn(runErr != nil || ctx.Err() != nil || stop == string(acp.StopReasonCancelled))
		}()
	}
	agentCommand := isAgentCommandPrompt(prompt)
	var profile *HTTPWakeProfile
	// Queued input inherits the running surface, not its authority to replace
	// the wake profile: it has no HTTP profile of its own.
	if topLevel && !agentCommand && !autonomousGoal && queuedPromptOf(ctx, st.ID) == nil {
		profile = opts.httpProfile()
	}
	if !topLevel || st.GetMode() != string(ModeAgent) || agentCommand {
		return m.runner(withHTTPWakeProfile(ctx, st, profile), st, prompt, sender)
	}
	cfg := m.activeCfg()
	run := &goalRun{m: m, st: st, sender: sender, cfg: cfg, persist: true}
	if !st.GetGoal().Active() {
		woken := opts != nil && opts.BackgroundWake != nil
		objective := strings.TrimSpace(contentBlocksToPlainText(prompt))
		if !cfg.Supervisor.Enable || woken || objective == "" {
			return m.runner(withHTTPWakeProfile(ctx, st, profile), st, prompt, sender)
		}
		run.persist = false
		run.implicit = GoalState{Objective: objective, Status: GoalActive}
	}
	if c, _ := ctx.Value(interruptRunKey{}).(*queuedTurnInterrupt); c != nil {
		if previous := c.supervisor; previous != nil && previous.persist == run.persist &&
			(!previous.persist || previous.goalID == st.GetGoal().ID) {
			run = previous
		} else {
			c.supervisor = run
		}
	}
	return run.loop(ctx, prompt, first, profile)
}

func goalCommandForTurn(ctx context.Context, st *State, prompt []acp.ContentBlock) (cmd GoalCommand, attachments []acp.ContentBlock, modelAuthored bool) {
	if queued := queuedGoalCommandOf(ctx, st.GetID()); queued != nil {
		return *queued, nil, true
	}
	cmd, attachments = goalCommandOf(prompt)
	return cmd, attachments, false
}

// answerGoalCommand tells the operator what a /goal command did, on the
// surface that sent it and in the transcript's notices.
func (m *Manager) answerGoalCommand(st *State, sender acp.UpdateSender, notice string) {
	notice = strings.TrimSpace(notice)
	if notice == "" {
		return
	}
	AnnounceSettingsNotice(sender, st.ID, notice)
	st.AppendUILogNotice(CountUserTurns(st.GetMessages()), notice)
	st.setGoalCommandNotice(notice)
}

// applyGoalCommand carries out a /goal command. A command that starts work
// (set, resume) returns the prompt and the marker of the turn to run, with the
// attachments the command came with after its text; the others return only
// the notice.
func (m *Manager) applyGoalCommand(st *State, cmd GoalCommand, attachments []acp.ContentBlock, opts *PromptRunOpts) ([]acp.ContentBlock, *llm.GoalTurn, string, error) {
	prepared, err := m.prepareGoalCommand(st, cmd, opts)
	if err != nil {
		return nil, nil, "", err
	}
	cfg := m.activeCfg()
	switch cmd.Kind {
	case GoalCommandShow:
		g := st.GetGoal()
		return nil, nil, GoalStatusText(g, GoalCheckerFor(cfg, st, g), cfg.Supervisor.ContinuationLimit(), cfg.Supervisor.EffectiveTokenBudget()), nil
	case GoalCommandClear:
		return nil, nil, m.clearGoal(st), nil
	case GoalCommandPause:
		notice, err := m.pauseGoal(st, "paused by the operator")
		return nil, nil, notice, err
	case GoalCommandResume:
		if err := m.resumeGoal(st, prepared.model, prepared.reasoning); err != nil {
			return nil, nil, "", err
		}
		g := st.GetGoal()
		marker := &llm.GoalTurn{Kind: acp.GoalTurnResume, Objective: g.Objective, Limit: cfg.Supervisor.ContinuationLimit()}
		return goalPromptWithAttachments(goalResumeText(g, cfg), attachments), marker, "", nil
	case GoalCommandSet:
		goal := prepared.goal
		goal.Start = goalStartFor(st.GetCWD())
		st.SetGoalWithNotice(goal, "Goal set: "+goal.Objective)
		marker := &llm.GoalTurn{Kind: acp.GoalTurnKickoff, Objective: goal.Objective, Limit: cfg.Supervisor.ContinuationLimit()}
		return goalPromptWithAttachments(goalKickoffText(goal, cfg), attachments), marker, "", nil
	}
	return nil, nil, "", nil
}

type preparedGoalCommand struct {
	goal             GoalState
	model, reasoning string
}

// prepareGoalCommand is the shared validation of a typed /goal or a queued
// session_goal call. It never changes the goal; applyGoalCommand does that
// later, at the turn boundary.
func (m *Manager) prepareGoalCommand(st *State, cmd GoalCommand, opts *PromptRunOpts) (preparedGoalCommand, error) {
	if err := validateGoalCommandAccess(cmd, opts); err != nil {
		return preparedGoalCommand{}, err
	}
	if cmd.Err != "" {
		return preparedGoalCommand{}, fmt.Errorf("%s. %s", cmd.Err, GoalUsage)
	}
	// A goal is worked on in agent mode: setting or resuming one elsewhere
	// would start its turn unsupervised, in a mode that cannot edit.
	if (cmd.Kind == GoalCommandSet || cmd.Kind == GoalCommandResume) && st.GetMode() != string(ModeAgent) {
		return preparedGoalCommand{}, fmt.Errorf("a goal is worked on in agent mode; switch to agent mode first (/agent)")
	}
	cfg := m.activeCfg()
	switch cmd.Kind {
	case GoalCommandResume:
		g := st.GetGoal()
		if !g.Set() {
			return preparedGoalCommand{}, fmt.Errorf("no goal is set; /goal <objective> sets one")
		}
		if g.Status == GoalComplete {
			return preparedGoalCommand{}, fmt.Errorf("the goal is complete; /goal <objective> sets a new one")
		}
		model, reasoning, err := resolveGoalChecker(cfg, st, cmd, st.GetGoal())
		if err != nil {
			return preparedGoalCommand{}, fmt.Errorf("%v. %s", err, GoalUsage)
		}
		return preparedGoalCommand{model: model, reasoning: reasoning}, nil
	case GoalCommandSet:
		goal, err := NewGoal(cmd.Objective)
		if err != nil {
			return preparedGoalCommand{}, err
		}
		if goal.ThenFile = strings.TrimSpace(cmd.ThenFile); goal.ThenFile != "" {
			switch {
			case cfg.Supervisor.ChainSessionLimit() == 0:
				return preparedGoalCommand{}, fmt.Errorf("--then-file is refused: goal chains are off (supervisor.max_chain_sessions: 0)")
			case m.goalChainStart == nil:
				return preparedGoalCommand{}, fmt.Errorf("--then-file needs coddy serve: the next session of the chain starts on the server " +
					"(the web UI, a messenger bot, or a console or an editor attached with --remote)")
			}
		}
		if goal.Model, goal.Reasoning, err = resolveGoalChecker(cfg, st, cmd, GoalState{}); err != nil {
			return preparedGoalCommand{}, fmt.Errorf("%v. %s", err, GoalUsage)
		}
		return preparedGoalCommand{goal: goal}, nil
	}
	return preparedGoalCommand{}, nil
}

func validateGoalCommandAccess(cmd GoalCommand, opts *PromptRunOpts) error {
	if cmd.Kind != GoalCommandShow && opts != nil && opts.Restriction != nil {
		return fmt.Errorf("only the bot's admins can change the session goal")
	}
	return nil
}

func goalPrompt(text string) []acp.ContentBlock {
	return []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}}
}

// goalPromptWithAttachments is goalPrompt with the attachments a /goal command
// came with after its text: the model reads what the objective names in the
// turn the command starts.
func goalPromptWithAttachments(text string, attachments []acp.ContentBlock) []acp.ContentBlock {
	if len(attachments) == 0 {
		return goalPrompt(text)
	}
	blocks := make([]acp.ContentBlock, 0, 1+len(attachments))
	blocks = append(blocks, acp.ContentBlock{Type: acp.ContentTypeText, Text: text})
	return append(blocks, attachments...)
}

// loop runs prompt, checks the result and continues until the check is met,
// the goal leaves active, a person takes over or a budget runs out.
func (r *goalRun) loop(ctx context.Context, prompt []acp.ContentBlock, marker *llm.GoalTurn, profile *HTTPWakeProfile) (string, error) {
	st, cfg := r.st, r.cfg
	sup := cfg.Supervisor
	r.goalID = r.goal().ID
	for {
		// Only the first step represents the HTTP operator's prompt. A
		// continuation must not adopt its profile if that prompt was local-only.
		stop, watch, err := r.runStep(withHTTPWakeProfile(ctx, st, profile), prompt, marker)
		profile = nil
		if ctx.Err() != nil || st.IsUserCancelledTurn() || errors.Is(err, context.Canceled) && watch.cause() == "" {
			return stop, err
		}
		if !r.stillOurs() {
			// Cleared, paused or replaced while the turn ran.
			return stop, err
		}
		// The hard rules come before every other reading of the turn: a
		// wrap-up, queued messages, a recovery or a deferred check would
		// otherwise carry a destructive step on unchecked.
		if r.gate(ctx) {
			return stop, err
		}
		goal := r.goal()
		if marker != nil && marker.Kind == acp.GoalTurnWrapUp {
			// The last turn of a used-up budget: how it ended still counts -
			// a usage limit pauses the goal, an error is the run's answer.
			_, kind, fatal := r.unfinished(stop, err, watch)
			if kind == turnFatal {
				return stop, fatal
			}
			r.finish(GoalLimited, limitReason(goal, sup), "Goal stopped: "+limitReason(goal, sup))
			return string(acp.StopReasonEndTurn), nil
		}
		// What the operator wrote meanwhile goes first; the supervisor picks
		// the goal up again after it, since that prompt runs supervised too.
		if len(st.QueuedMessages()) > 0 {
			return stop, err
		}

		// A turn that did not finish. A provider that failed on the way gets a
		// recovery turn; a stuck turn - cut by the watchdog, stopped by the
		// agent's loop guard or refused - is checked first, since a worker
		// that loops is often one that needs the operator.
		reason, kind, fatal := r.unfinished(stop, err, watch)
		switch kind {
		case turnFatal:
			return stop, fatal
		case turnTransient, turnStuck:
			var remaining []string
			if kind == turnStuck {
				result, checkErr := r.check(ctx)
				if ctx.Err() != nil || st.IsUserCancelledTurn() {
					return string(acp.StopReasonCancelled), nil
				}
				if len(st.QueuedMessages()) > 0 || !r.stillOurs() {
					return string(acp.StopReasonEndTurn), nil
				}
				if checkErr == nil {
					switch result.Verdict {
					case GoalVerdictMet:
						r.complete(goal, result)
						return string(acp.StopReasonEndTurn), nil
					case GoalVerdictNeedsUser, GoalVerdictImpossible:
						question := firstNonEmpty(result.Reason, reason)
						r.finish(GoalBlocked, question, "Goal blocked: "+question)
						return string(acp.StopReasonEndTurn), nil
					}
					remaining = result.Remaining
				}
			}
			if r.nudges >= sup.NudgeLimit() {
				blocked := r.stuckReason(reason)
				r.finish(GoalBlocked, blocked, "Goal blocked: "+blocked)
				return string(acp.StopReasonEndTurn), nil
			}
			r.nudges++
			goal = r.goal()
			marker = &llm.GoalTurn{Kind: acp.GoalTurnRecover, Index: r.nudges, Limit: sup.NudgeLimit(), Objective: goal.Objective, Reason: reason, Remaining: remaining}
			prompt = goalPrompt(goalRecoveryText(goal, reason, remaining, cfg))
			continue
		}
		if awaitedBackgroundWork(st.ID) {
			// The result is not in yet: the wake that reports the work
			// starts the next supervised turn.
			r.publishNotice("Goal check deferred: background work is still running")
			return stop, nil
		}

		result, checkErr := r.check(ctx)
		if ctx.Err() != nil || st.IsUserCancelledTurn() {
			return string(acp.StopReasonCancelled), nil
		}
		if len(st.QueuedMessages()) > 0 || !r.stillOurs() {
			return stop, nil
		}
		if checkErr != nil {
			r.m.log.Warn("goal check failed", "session", st.ID, "error", checkErr)
			r.finish(GoalPaused, "the supervisor check failed: "+checkErr.Error(), "Goal paused: the supervisor check failed")
			return stop, nil
		}
		if watch.toolCalls() == 0 && result.Verdict == GoalVerdictNotMet {
			r.idle++
		} else {
			r.idle = 0
		}
		switch result.Verdict {
		case GoalVerdictMet:
			r.complete(goal, result)
			return stop, nil
		case GoalVerdictNeedsUser, GoalVerdictImpossible:
			reason := firstNonEmpty(result.Reason, "the supervisor needs your decision")
			r.finish(GoalBlocked, reason, "Goal blocked: "+reason)
			return stop, nil
		}
		if r.idle >= goalIdleTurnsLimit {
			reason := fmt.Sprintf("no progress: %d turns in a row ended without a tool call", r.idle)
			r.finish(GoalBlocked, reason, "Goal blocked: "+reason)
			return stop, nil
		}
		goal = r.goal()
		if goal.Continuations >= sup.ContinuationLimit() || overBudget(goal, sup) {
			if !r.persist {
				r.st.SetTurnStopNotice(fmt.Sprintf("Supervisor stopped after %d automatic continuations. Remaining: %s", goal.Continuations, strings.Join(result.Remaining, "; ")))
				return string(acp.StopReasonRefused), nil
			}
			marker = &llm.GoalTurn{Kind: acp.GoalTurnWrapUp, Objective: goal.Objective, Reason: limitReason(goal, sup), Remaining: result.Remaining}
			prompt = goalPrompt(goalWrapUpText(goal, result, cfg))
			continue
		}
		used := goal.Continuations + 1
		if !r.update("", func(g *GoalState) bool {
			g.Continuations = used
			return true
		}) {
			return stop, nil
		}
		marker = &llm.GoalTurn{Kind: acp.GoalTurnContinue, Index: used, Limit: sup.ContinuationLimit(), Objective: goal.Objective,
			Reason: result.Reason, Remaining: result.Remaining}
		prompt = goalPrompt(goalContinuationText(r.goal(), result, used, cfg))
	}
}

// runStep runs one turn under the watchdog and charges its time and tokens to
// the goal.
func (r *goalRun) runStep(ctx context.Context, prompt []acp.ContentBlock, marker *llm.GoalTurn) (string, *turnWatch, error) {
	sup := r.cfg.Supervisor
	stepCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	watch := newTurnWatch(r.sender, r.st, cancel, r.stallTimeout(), sup.LoopRepeatLimit())
	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		watch.run(stepCtx, done)
	}()
	r.st.SetTurnGoal(marker)
	started := time.Now()
	stop, err := r.m.runner(stepCtx, r.st, prompt, watch)
	r.st.TakeTurnGoal()
	close(done)
	cancel()
	<-watchDone
	elapsed, tokens := time.Since(started), watch.tokens()
	if r.persist {
		r.st.UpdateGoal("", func(g *GoalState) bool {
			if g.ID != r.goalID {
				return false
			}
			g.ActiveMs += elapsed.Milliseconds()
			g.TokensUsed += tokens
			return true
		})
	}
	return stop, watch, err
}

// turnOutcome is how a turn ended, as the supervisor reads it.
type turnOutcome int

const (
	// turnDone ended with an answer: the result is checked.
	turnDone turnOutcome = iota
	// turnTransient failed on a passing provider error: recover.
	turnTransient
	// turnStuck was cut by the watchdog, stopped by the agent's loop guard
	// or refused: check, then recover.
	turnStuck
	// turnFatal failed for good: the goal is paused and the run ends with
	// the error.
	turnFatal
)

// stallTimeout is how long the turn may stay silent. A model row that does
// not stream sends nothing while it answers, so its own timeout bounds the
// call and the stall timer waits at least that long; with no timeout on the
// row the timer is off, rather than cutting an answer on its way.
func (r *goalRun) stallTimeout() time.Duration {
	stall := r.cfg.Supervisor.StallTimeout()
	if stall <= 0 {
		return 0
	}
	rm, err := r.cfg.ResolveLLM(r.st.EffectiveModelID(r.cfg))
	if err != nil || rm.Stream {
		return stall
	}
	if rm.TimeoutMS <= 0 {
		return 0
	}
	return max(stall, time.Duration(rm.TimeoutMS)*time.Millisecond+30*time.Second)
}

// unfinished classifies how a turn ended; reason says why for every outcome
// but turnDone, fatal is the error of a turnFatal one.
func (r *goalRun) unfinished(stop string, err error, watch *turnWatch) (reason string, kind turnOutcome, fatal error) {
	turn := CountUserTurns(r.st.GetMessages())
	if cause := watch.cause(); cause != "" {
		if err != nil && !errors.Is(err, context.Canceled) {
			r.st.AppendUILogNotice(turn, "Turn interrupted: "+err.Error())
		}
		return "the previous turn was interrupted because it was " + cause, turnStuck, nil
	}
	if err != nil {
		var reset *llm.QuotaResetError
		var loop *LoopStopError
		switch {
		case errors.As(err, &loop):
			// The agent ended the turn itself; the supervisor takes it over.
			r.st.TakeTurnStopNotice()
			r.st.AppendUILogNotice(turn, "Turn stopped: "+loop.Msg)
			return "the previous turn was " + strings.TrimPrefix(loop.Msg, "stopped: ") + " and was stopped", turnStuck, nil
		case errors.As(err, &reset) || llm.UpstreamStatus(err) == 429:
			r.finish(GoalPaused, "usage limit reached: "+err.Error(), "Goal paused: usage limit reached")
			return "", turnFatal, err
		case llm.IsTransientProviderError(err):
			r.st.AppendUILogNotice(turn, "Turn failed: "+err.Error()+"; the supervisor continues the goal")
			return "the previous turn ended early: " + err.Error(), turnTransient, nil
		default:
			r.finish(GoalPaused, "the turn failed: "+err.Error(), "Goal paused: the turn failed")
			return "", turnFatal, err
		}
	}
	switch acp.StopReason(stop) {
	case acp.StopReasonEndTurn, acp.StopReasonCancelled:
		return "", turnDone, nil
	}
	notice := r.st.TakeTurnStopNotice()
	if notice != "" {
		r.st.AppendUILogNotice(turn, notice)
	}
	return firstNonEmpty(notice, "the previous turn stopped ("+stop+")"), turnStuck, nil
}

// check asks the judge, once more on a failure, and records the verdict. A
// met verdict of the session's goal is confirmed by the verifier.
func (r *goalRun) check(ctx context.Context) (GoalCheckResult, error) {
	judge := r.m.goalJudge
	if judge == nil {
		judge = judgeSessionGoal
	}
	goal := r.goal()
	req := GoalCheckRequest{
		Objective: goal.Objective,
		Implicit:  !r.persist,
		Checklist: goal.Checklist,
		Digest:    buildGoalDigest(r.st.GetMessages(), goal, !r.persist, r.files),
	}
	// The check and the verification take a while with the turn lock held:
	// a surface that shows notices says what the session is waiting for.
	r.publishNotice("Goal check: the supervisor is reviewing the turn")
	var result GoalCheckResult
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		checkCtx, cancel := context.WithTimeout(ctx, goalCheckTimeout)
		result, err = judge(checkCtx, r.cfg, r.st, req)
		cancel()
		if err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return GoalCheckResult{}, err
	}
	result.Verdict = normalizeVerdict(result.Verdict)
	verified, verifyRan := false, false
	if result.Verdict == GoalVerdictMet && r.persist && r.cfg.Supervisor.VerifyEnabled() && r.m.goalVerifier != nil {
		verifyRan = true
		vreq := req
		vreq.Checklist = firstChecklist(result.Checklist, req.Checklist)
		r.publishNotice("Goal verification: a read-only subagent is checking the workspace")
		verifyCtx, cancel := context.WithTimeout(ctx, goalVerifyTimeout)
		vres, verr := r.m.goalVerifier(verifyCtx, r.st, vreq)
		cancel()
		switch {
		case ctx.Err() != nil:
			return GoalCheckResult{}, ctx.Err()
		case verr != nil:
			r.m.log.Warn("goal verification failed; the check's verdict stands", "session", r.st.ID, "error", verr)
			result.Reason = strings.TrimSpace(result.Reason + " (not verified: " + verr.Error() + ")")
			result.unverified = verr.Error()
		default:
			vres.Verdict = normalizeVerdict(vres.Verdict)
			if vres.Verdict == GoalVerdictMet {
				verified = true
				if len(vres.Checklist) > 0 {
					result.Checklist = vres.Checklist
				}
				result.Reason = firstNonEmpty(vres.Reason, result.Reason)
			} else {
				if vres.Model == "" {
					vres.Model = result.Model
				}
				result = vres
			}
		}
	}
	result.verifyRan = verifyRan
	now := time.Now().UTC().Format(time.RFC3339Nano)
	r.update("", func(g *GoalState) bool {
		g.Checks++
		g.LastCheck = &GoalCheck{Verdict: result.Verdict, Reason: strings.TrimSpace(result.Reason), Remaining: result.Remaining,
			Verified: verified, At: now, Model: result.Model}
		if len(result.Checklist) > 0 {
			g.Checklist = result.Checklist
		}
		return true
	})
	return result, nil
}

// gate applies the hard rules of goalRiskRules to the session's goal and
// blocks it on a finding /goal resume has not accepted, with the line that
// names it: no check is asked, no recovery spent, no verifier run. The git
// work runs without the state lock; a pause, clear or replacement made
// meanwhile wins. It reports whether the run ends here: the goal blocked, the
// turn cancelled meanwhile, or the goal no longer this run's. The implicit
// goal of supervisor.enable has no start to compare with and is not gated.
func (r *goalRun) gate(ctx context.Context) bool {
	if !r.persist {
		return false
	}
	files := goalMigrationChanges(ctx, r.goal())
	if hook := r.m.testHooks.afterGoalFiles; hook != nil {
		hook(r.st.ID)
	}
	if ctx.Err() != nil || r.st.IsUserCancelledTurn() || !r.stillOurs() {
		return true
	}
	r.files = files
	goal, msgs := r.goal(), r.st.GetMessages()
	_, findings := goalFindings(msgs, goalRows(msgs, goal, false), goal, files)
	var fresh []goalFinding
	for _, f := range findings {
		if goalRiskRules[f.kind].severity == goalRiskHard && !f.acknowledged {
			fresh = append(fresh, f)
		}
	}
	if len(fresh) == 0 {
		return false
	}
	reason := strings.Join(flagLines(fresh, false), "; ")
	r.finish(GoalBlocked, reason, "Goal blocked: "+reason)
	return true
}

// GateResumedTurn is the risk gate for a turn that runs outside
// runSupervisedTurn: the one an answer to a persisted permission prompt
// continues after a server restart (POST /coddy/sessions/{id}/permission). The
// caller holds the turn lock, takes the gate before the turn starts - it
// remembers which goal the turn works on - and calls what it returns once the
// turn ended, with the error the turn returned. It is nil for a turn the
// supervisor would not watch: a subagent's, one outside agent mode, one of a
// session with no active goal of its own (the implicit goal of
// supervisor.enable is never gated).
//
// The returned function is goalRun.gate behind the loop's own conditions: a
// cancelled turn, and a goal paused, cleared or replaced meanwhile, are left
// alone; a hard finding blocks the goal with the same line and notice. Only
// the gate runs - no check, recovery or continuation follows such a turn.
func (m *Manager) GateResumedTurn(st *State) func(ctx context.Context, turnErr error) {
	if st.Subagent() != nil || st.GetMode() != string(ModeAgent) || !st.GetGoal().Active() {
		return nil
	}
	run := &goalRun{m: m, st: st, cfg: m.activeCfg(), persist: true}
	run.goalID = run.goal().ID
	return func(ctx context.Context, turnErr error) {
		if errors.Is(turnErr, context.Canceled) {
			return
		}
		run.gate(ctx)
	}
}

// finish sets the goal's final status for this run and reports whether it
// did: a goal the operator paused, cleared or replaced meanwhile is left as
// they left it. The implicit goal of supervisor.enable has no status to keep:
// a blocked one tells the operator through the turn's stop notice.
func (r *goalRun) finish(status GoalStatus, reason, notice string) bool {
	if !r.persist {
		if status == GoalBlocked || status == GoalPaused {
			r.st.SetTurnStopNotice("Supervisor stopped: " + reason)
		}
		return false
	}
	if !r.update(notice, func(g *GoalState) bool {
		g.Status, g.StatusReason = status, strings.TrimSpace(reason)
		return true
	}) {
		return false
	}
	if notice != "" {
		r.st.AppendUILogNotice(CountUserTurns(r.st.GetMessages()), notice)
	}
	return true
}

// complete closes the goal as met and, for a goal with a follow-up file,
// hands the next task to a new session (goal_chain.go). The goal is read again
// after it closed: the snapshot the check started from may be stale.
func (r *goalRun) complete(goal GoalState, result GoalCheckResult) {
	if !r.finish(GoalComplete, "", r.completeNotice(goal, result)) {
		return
	}
	done := r.st.GetGoal()
	if done.ID != r.goalID || done.Status != GoalComplete || strings.TrimSpace(done.ThenFile) == "" {
		return
	}
	r.m.continueGoalChain(r.st, done, result.verifyRan, result.unverified)
}

// completeNotice says the goal is done, and when the verifier could not
// confirm it, that it was not verified and why.
func (r *goalRun) completeNotice(goal GoalState, result GoalCheckResult) string {
	if c := r.goal().LastCheck; c != nil && !c.Verified && result.unverified != "" {
		return "Goal complete (not verified: " + result.unverified + "): " + goal.Objective
	}
	return "Goal complete: " + goal.Objective
}

func (r *goalRun) publishNotice(notice string) {
	if r.persist {
		r.m.PublishSessionGoal(r.st, notice)
	}
}

// stuckReason is what a goal blocked after its recovery turns ran out tells
// the operator: what the supervisor's last check found open comes first, the
// way the turns failed after it.
func (r *goalRun) stuckReason(cause string) string {
	head := fmt.Sprintf("stuck after %d recovery turns (%s)", r.nudges, strings.TrimPrefix(cause, "the previous turn "))
	if c := r.goal().LastCheck; c != nil && strings.TrimSpace(c.Reason) != "" {
		return strings.TrimSpace(c.Reason) + " - " + head
	}
	return head
}

func overBudget(g GoalState, sup config.Supervisor) bool {
	budget := sup.EffectiveTokenBudget()
	return budget > 0 && g.BudgetTokens() >= budget
}

func limitReason(g GoalState, sup config.Supervisor) string {
	if overBudget(g, sup) {
		return fmt.Sprintf("the token budget is used up (%d of %d)", g.BudgetTokens(), sup.EffectiveTokenBudget())
	}
	return fmt.Sprintf("all %d automatic continuations are used", sup.ContinuationLimit())
}

func normalizeVerdict(v GoalVerdict) GoalVerdict {
	switch GoalVerdict(strings.ToLower(strings.TrimSpace(string(v)))) {
	case GoalVerdictMet:
		return GoalVerdictMet
	case GoalVerdictNeedsUser:
		return GoalVerdictNeedsUser
	case GoalVerdictImpossible:
		return GoalVerdictImpossible
	}
	return GoalVerdictNotMet
}

func firstChecklist(lists ...[]GoalItem) []GoalItem {
	for _, l := range lists {
		if len(l) > 0 {
			return l
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// runningBackgroundWork reports whether the session has a command or a
// subagent run in flight: the stall timer waits for it. A preview server runs
// until stopped and is no result anybody waits for.
func runningBackgroundWork(sessionID string) bool {
	for _, task := range bgtask.Default().List(sessionID) {
		if task.Kind != bgtask.KindServer && (task.Status == bgtask.StatusRunning || task.Status == bgtask.StatusQueued) {
			return true
		}
	}
	return false
}

// awaitedBackgroundWork reports whether the check of a goal turn waits for
// running work: only work whose end wakes the session again, so the deferred
// check is sure to run. A system task (the goal supervisor's own child), a task
// started without notify_on_finish, or a process with no waker would leave
// the goal active and never checked.
func awaitedBackgroundWork(sessionID string) bool {
	pool := bgtask.Default()
	if !pool.CanWake() {
		return false
	}
	for _, task := range pool.List(sessionID) {
		if task.Kind == bgtask.KindServer || task.SystemTask() || !task.NotifyOnFinish {
			continue
		}
		if task.Status == bgtask.StatusRunning || task.Status == bgtask.StatusQueued {
			return true
		}
	}
	return false
}
