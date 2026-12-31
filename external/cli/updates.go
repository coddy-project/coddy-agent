//go:build cli

package cli

import (
	"errors"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// applyLoopMessage applies one queued update to the UI tree. Runs on the UI
// goroutine only.
func (a *App) applyLoopMessage(msg updateMsg) {
	if pending := a.pendingResume; pending != nil && msg.sessionID == pending.id {
		// An explicit ID is speculative until the backend confirms it exists.
		// Keep the old transcript intact while a successful load streams replay.
		pending.updates = append(pending.updates, msg)
		return
	}
	// Internal messages first: they carry their own session semantics.
	switch u := msg.update.(type) {
	case uiCall:
		u()
		return
	case turnDone:
		// The turn belongs to the session that started it; clear the running
		// flag even when the UI has already switched sessions (/new, /resume),
		// otherwise the editor would refuse prompts forever.
		if u.sessionID == a.turnSessionID {
			a.turnActive = false
			a.turnStartedAt = time.Time{}
			a.turnTokens = 0
			a.turnSpeed = nil
			// A goal command that changed nothing (already paused, no goal
			// to clear) leaves no notice of its own to answer for.
			a.goalEchoes = nil
			a.stopSpinner()
			// What the turn left running is what the footer names from here on.
			a.refreshTasks()
			// A remote EOF/error only ends our request. The server may still
			// own a turn and queue (or already have admitted another client).
			if u.sessionID == a.sessionID {
				if a.serviceBacked() {
					a.remoteViewEvent("turn.ended", map[string]any{"error": u.err != nil, "stop_reason": u.stop})
					a.refreshRemoteControls()
				} else {
					if a.mgr == nil {
						a.queue.SetRows(nil)
					} else if rows, err := a.mgr.QueuedTurnMessages(a.sessionID); err == nil {
						a.setQueueRows(session.QueuedMessagesWire(rows))
					}
				}
			}
			a.stopUsageResume()
			// A permission or question modal belonging to this turn is now
			// orphaned (the worker already unblocked via ctx cancellation). A
			// background subagent's prompt is not this turn's: its asker is
			// still waiting, so it stays on screen.
			a.dropAbandonedGate()
			if fn := a.pendingSwitch; fn != nil {
				a.pendingSwitch = nil
				fn()
			}
		}
		if u.sessionID != a.sessionID {
			return
		}
		a.curAssistant = nil
		if u.woken && errors.Is(u.err, session.ErrSessionTurnBusy) {
			// The waker asks again once the session is free.
			return
		}
		if u.err != nil {
			a.appendStatus(roleError, "Turn failed: "+u.err.Error())
			// A fresh install fails its first turn for want of a provider,
			// and a session can sit on a provider nobody signed in.
			if hint := a.turnFailureHint(); hint != "" {
				a.appendStatus(roleDim, hint)
			}
		} else if u.stop == "cancelled" {
			a.appendStatus(roleDim, "Operation aborted")
		} else if u.notice != "" {
			a.appendStatus(roleWarning, u.notice)
		}
		a.followSessionFolder()
		a.flushPromptsAfterTurn()
		// A turn that ended well and left nothing queued may offer the
		// operator its prediction of the next message (prompt_suggestion.go):
		// a queued prompt has already started a turn by now, which retires
		// the attempt on its own.
		if u.err == nil && u.stop != "cancelled" {
			a.startSuggestion(u.sessionID)
		}
		return
	case wakeTurn:
		// A finished background task asks for a turn nobody typed; the
		// console decides on its own goroutine whether one can start now.
		a.startWakeTurn(u)
		return
	case tasksLoaded:
		a.applyTasksLoaded(u)
		return
	case tasksPollDue:
		a.tasksTimer = nil
		a.refreshTasks()
		return
	case taskOutputLoaded:
		a.applyTaskOutputLoaded(u)
		return
	case taskStopped:
		a.applyTaskStopped(u)
		return
	case updateCheckDone:
		a.applyUpdateCheck(u)
		return
	case updateInstallDone:
		a.applyUpdateInstall(u)
		return
	case updateRestartDone:
		a.applyUpdateRestart(u)
		return
	case configReloaded:
		a.clearSuggestion()
		// The process configuration changed for every session, so the header
		// and footer always re-read it; the option set is per session and is
		// adopted only when the committing turn belongs to the visible one.
		if u.opts != nil && (msg.sessionID == "" || a.sessionID == "" || msg.sessionID == a.sessionID) {
			a.configOpts = u.opts
			for _, opt := range u.opts {
				if opt.ID == "model" {
					a.modelID = opt.CurrentValue
				}
			}
		}
		if a.modelID == "" {
			// A session that had no model to run on (a fresh install signing
			// in) runs on the default the new configuration names.
			a.modelID = a.config().Agent.Model
			if a.modelID == "" || (a.config().FindModelEntry(a.modelID) != nil && a.config().FindChatModel(a.modelID) == nil) {
				a.modelID = a.config().FirstModelID()
			}
		}
		a.refreshFooterModel()
		a.populateHeader()
		// The reload may have switched the active row's usage limits panel
		// (providers[].usage_limits_panel): a cache read brings the line up
		// or takes it down without waiting for the next turn.
		a.refreshUsage(usageProviderOf(a.modelID), false)
		return
	case remote.ConfigReloadedUpdate:
		a.clearSuggestion()
		return
	case gateWithdrawn:
		a.dropAbandonedGate()
		return
	case sessionSwitched:
		a.switching = false
		a.adoptSession(u.res.SessionID, u.res.Modes, u.res.ConfigOptions)
		a.populateHeader()
		a.appendStatus(roleDim, "Started new session "+u.res.SessionID)
		return
	case sessionResumed:
		a.switching = false
		a.adoptSession(u.id, u.modes, u.opts)
		if u.settings != nil {
			a.adoptSettingsSnapshot(*u.settings)
		}
		if u.goal != nil {
			a.adoptGoalSnapshot(*u.goal)
		}
		a.populateHeader()
		a.refreshFooterModel()
		a.foot.SetSession("", a.modeID)
		return
	case statusErr:
		if u.always || msg.sessionID == "" || a.sessionID == "" || msg.sessionID == a.sessionID {
			a.switching = false
			a.appendStatus(roleError, u.msg)
		}
		return
	case resumeList:
		if msg.sessionID != "" && a.sessionID != "" && msg.sessionID != a.sessionID {
			return
		}
		a.openResumePicker(u.res)
		return
	case localShellOutput:
		u.box.SetOutput(u.text, u.dropped)
		return
	case usageResumeDue:
		// The reset a waiting turn counted down to has passed: the row goes
		// back to the model, and the footer asks the hub for the numbers
		// after the reset instead of keeping the pre-reset snapshot for
		// the whole re-issued call.
		if a.turnActive {
			a.setStatus(newWaitingStatus())
		}
		a.refreshUsage(usageProviderOf(a.modelID), true)
		return
	case usageResetDue:
		// A window's reset passed: one fresh read for the provider that is
		// still active; a switched-away provider gets nothing.
		if u.provider == usageProviderOf(a.modelID) {
			a.refreshUsage(u.provider, u.forced)
		}
		return
	case usageReport:
		if msg.sessionID == "" || a.sessionID == "" || msg.sessionID == a.sessionID {
			a.applyUsageReport(u)
		}
		return
	case localShellDone:
		u.box.SetOutput(u.text, u.dropped)
		u.box.Finish(u.exitCode, u.err)
		// A block from an abandoned transcript still completes, but only the
		// current run may release the console's shell state.
		if a.curShell == u.box {
			a.curShell = nil
			a.shellCmd = nil
			a.shellActive, a.shellStopping = false, false
		}
		return
	}

	// Stale updates from abandoned sessions are dropped.
	if msg.sessionID != "" && a.sessionID != "" && msg.sessionID != a.sessionID {
		return
	}

	switch u := msg.update.(type) {
	case remote.QueueControlUpdate:
		a.queue.ApplyControl(u)
	case remote.ActivityUpdate:
		if u.Revision >= a.remoteActivityRevision {
			wasActive := a.remoteTurnActive
			a.remoteActivityRevision = u.Revision
			a.remoteTurnActive = u.TurnActive
			if u.TurnActive && !wasActive {
				a.clearSuggestion()
			}
			a.flushPromptsAfterTurn()
			if !u.TurnActive && a.suggestionWaiting {
				a.startSuggestion(a.sessionID)
			}
		}
	case remote.FollowUpdate:
		a.applyFollow(u)
	case remote.CancelUpdate:
		if u.Error != "" {
			a.appendStatus(roleWarning, "Could not stop the turn: "+u.Error+" (escape to retry)")
		} else {
			a.appendStatus(roleDim, "Stop requested")
		}
	case queueResult:
		a.applyQueueResult(u)
	case acp.BackgroundWakeUpdate:
		// A woken turn begins, live or replayed. It shows nothing of its own -
		// the agent carries on where it stopped - but its answer is a block of
		// its own, and /tasks reads the task that woke the agent again.
		a.curAssistant = nil
		a.refreshTasks()
	case acp.MessageChunkUpdate:
		a.applyMessageChunk(u)
	case acp.MessagePatchUpdate:
		a.applyMessagePatch(u)
	case acp.ToolCallUpdate:
		if _, exists := a.toolBoxes[u.ToolCallID]; exists {
			break
		}
		a.remoteViewEvent("tool.started", map[string]any{"name": u.Title, "call_id": u.ToolCallID})
		tb := newToolBox(a.theme, u.ToolCallID, u.Title, u.Kind, a.loadToolResult)
		a.toolBoxes[u.ToolCallID] = tb
		a.lastToolID = u.ToolCallID
		a.chat.AddChild(tb)
		a.curAssistant = nil
		// Title is the plain tool name (internal/agent/react.go). The status line says the
		// phase and nothing else, so it is complete here: the arguments that follow on the
		// in_progress update are the tool box's, not the line's. Nothing executes while
		// the arguments stream, so the line prepares rather than runs.
		a.setStatus(newWorkingStatus(preparingVerbForTool(u.Title, a.lang), u.ToolCallID))
	case acp.ToolCallStatusUpdate:
		tb, ok := a.toolBoxes[u.ToolCallID]
		if !ok {
			tb = newToolBox(a.theme, u.ToolCallID, u.ToolCallID, "other", a.loadToolResult)
			a.toolBoxes[u.ToolCallID] = tb
			a.lastToolID = u.ToolCallID
			a.chat.AddChild(tb)
		}
		a.applyToolStatus(tb, u)
		if u.Status == "completed" || u.Status == "failed" || u.Status == "cancelled" {
			a.remoteViewEvent("tool.finished", map[string]any{"name": tb.name, "call_id": u.ToolCallID, "status": u.Status})
		}
		if toolTouchesTasks(tb.name) && (u.Status == "completed" || u.Status == "failed") {
			a.refreshTasks()
		}
	case acp.PlanUpdate:
		entries := make([]planEntry, 0, len(u.Entries))
		for _, e := range u.Entries {
			entries = append(entries, planEntry{content: e.Content, status: e.Status})
		}
		a.plan.SetEntries(entries)
	case acp.TokenUsageUpdate:
		if (u.SessionUsageKnown != nil && !*u.SessionUsageKnown) || (u.UsageKnown != nil && !*u.UsageKnown) {
			a.foot.tokensUnknown = true
		} else {
			a.foot.AddTokens(u.InputTokens, u.OutputTokens)
		}
	case acp.TurnProgressUpdate:
		a.applyTurnProgress(u)
	case acp.UsageUpdate:
		a.remoteViewEvent("usage.changed", map[string]any{"used": u.Used, "size": u.Size})
		percent := 0.0
		if u.Size > 0 {
			percent = float64(u.Used) / float64(u.Size) * 100
		}
		a.foot.SetContext(percent, u.Size)
	case acp.ProviderUsageUpdate:
		a.applyProviderUsage(u)
	case acp.ModeUpdate:
		a.modeID = u.CurrentModeID
		a.foot.SetSession("", a.modeID)
	case acp.ConfigOptionUpdate:
		a.configOpts = u.ConfigOptions
		for _, opt := range u.ConfigOptions {
			if opt.ID == "model" {
				a.modelID = opt.CurrentValue
			}
		}
		a.refreshFooterModel()
	case toolFullLoaded:
		delete(a.toolFullPending, u.id)
		if u.ok {
			a.toolFullCache[u.id] = u.text
			if tb, ok := a.toolBoxes[u.id]; ok && a.expanded {
				tb.SetExpanded(true)
			}
		}
	case acp.SessionSettingsUpdate:
		// A change of the session's settings, whoever made it: a command
		// here, the web UI, an editor, the permission dialog, the model's
		// own switch_model. The footer follows every one; only a change the
		// agent made itself comes with a notice, the one line printed.
		a.applySettingsSnapshot(u.Settings)
		if notice := strings.TrimSpace(u.Notice); notice != "" {
			a.appendStatus(roleDim, notice)
		}
	case settingsApplied:
		a.applySettingsSnapshot(u.settings)
	case acp.SessionGoalUpdate:
		// A change of the session goal, whoever made it: a command here, the
		// goal menu, the supervisor checking or continuing, another surface.
		// The footer follows every one; the notice is printed once.
		a.applyGoalUpdate(u)
	case acp.GoalTurnUpdate:
		// A turn the supervisor started, live or replayed: a row instead of
		// the instruction message the model reads.
		a.applyGoalTurn(u)
	case session.MCPConnectUpdate:
		a.applyMCPConnect(u)
	case acp.AvailableCommandsUpdate:
		a.refreshServerCommands(u.AvailableCommands)
	case acp.MessageQueueUpdate:
		// The queue changes from outside this goroutine - another surface, or
		// the agent reading a batch - so the widget follows the update rather
		// than what this console last sent. The version orders the two streams
		// the same update can arrive down.
		a.queue.Apply(u.Messages, u.Version)
	}
}

func (a *App) applyMessagePatch(u acp.MessagePatchUpdate) {
	if a.messagePatchAssistants == nil {
		a.messagePatchAssistants = map[string]*assistantMessage{}
	}
	if a.messagePatchRevisions == nil {
		a.messagePatchRevisions = map[string]uint64{}
	}
	if u.Revision == 0 || u.Revision <= a.messagePatchRevisions[u.MessageID] {
		return
	}
	assistant := a.messagePatchAssistants[u.MessageID]
	if assistant == nil {
		// The streamed block takes the patch stream only while it carries no
		// other message id. A second message opens a block of its own, the way
		// the web UI splits its segments: the patches of two messages are
		// computed against different bases and one text block cannot hold both.
		if a.curAssistant != nil && (a.curAssistant.messageID == "" || a.curAssistant.messageID == u.MessageID) {
			assistant = a.curAssistant
		} else {
			assistant = newAssistantMessage(a.theme, a.mdTheme, a.hideThink)
			a.chat.AddChild(assistant)
			a.curAssistant = assistant
		}
	}
	if err := assistant.ApplyPatches(u.Patches); err != nil {
		return
	}
	assistant.messageID = u.MessageID
	a.messagePatchAssistants[u.MessageID] = assistant
	a.messagePatchRevisions[u.MessageID] = u.Revision
	a.setStatus(newModelStatus("Responding"))
}

func (a *App) applyMessageChunk(u acp.MessageChunkUpdate) {
	switch u.SessionUpdate {
	case "user_message_chunk":
		// A replayed message, a queued one the turn has just read, or a
		// deferred one that starts a prompt of its own (live submissions echo
		// locally). The content is the message as the model got it: what a
		// person reads is the text with its attachments collapsed to the
		// mentions that brought them, and the files it was sent with named
		// as [image #N] or [file: name] (session.UserMessageText).
		if text := session.UserMessageText(u.Content.Text); text != "" {
			a.chat.AddChild(newUserMessage(a.theme, text))
			a.curAssistant = nil
		}
		return
	default: // agent_message_chunk
		if a.curAssistant == nil {
			a.curAssistant = newAssistantMessage(a.theme, a.mdTheme, a.hideThink)
			a.chat.AddChild(a.curAssistant)
		}
		switch u.Content.Type {
		case "reasoning":
			a.curAssistant.AppendThinking(u.Content.Text)
			// setStatus keeps the existing start time when the verb repeats, so the
			// counter measures the whole reasoning block rather than one chunk.
			a.setStatus(newModelStatus("Thinking…"))
		default:
			a.curAssistant.AppendText(u.Content.Text)
			// The SPA hides the dots entirely once assistant text streams; a console
			// spinner has nowhere to hide, so it names what is happening instead.
			a.setStatus(newModelStatus("Responding"))
		}
	}
}

func (a *App) applyToolStatus(tb *toolBox, u acp.ToolCallStatusUpdate) {
	// The manager truncates previews server-side and describes the cut in
	// nested meta: {"coddy": {"toolResultPreview": {truncated, totalLines,
	// previewLines}}}. The preview text itself arrives in Content.
	omitted := 0
	total := 0
	if u.Meta != nil {
		if coddy, ok := u.Meta["coddy"].(map[string]interface{}); ok {
			if pv, ok := coddy["toolResultPreview"].(map[string]interface{}); ok {
				totalLines := intFromAny(pv["totalLines"])
				previewLines := intFromAny(pv["previewLines"])
				if totalLines > previewLines && previewLines > 0 {
					total = totalLines
					omitted = totalLines - previewLines
				}
			}
		}
	}
	preview := ""
	switch u.Status {
	case "pending":
		if coddy, ok := u.Meta["coddy"].(map[string]interface{}); ok {
			if pv, ok := coddy["toolInputProgress"].(map[string]interface{}); ok && tb.status == "pending" {
				// input_preview is the human-readable snapshot of the
				// arguments streamed so far. A writing tool keeps it out:
				// for those it is the path, which the draft row already
				// names, and the content draft says more.
				if !isWritingTool(tb.name) {
					if inputPreview, _ := pv["input_preview"].(string); inputPreview != "" {
						tb.SetInputArgsPreview(inputPreview)
					}
				}
				if isWritingTool(tb.name) {
					path, _ := pv["path"].(string)
					draft, _ := pv["preview"].(string)
					tb.SetInputProgress(path, draft, intFromAny(pv["bytes"]), intFromAny(pv["lines"]), intFromAny(pv["argumentBytes"]))
				}
				a.setStatus(newWorkingStatus(preparingVerbForTool(tb.name, a.lang), u.ToolCallID))
			}
		}
	case "in_progress":
		// Before the content loop, so an update carrying no content items still
		// names the phase - including a call the console never saw announced,
		// which the caller gives a box of its own id above. This is also where a
		// file tool leaves "Generating file arguments" behind: its arguments are
		// complete by now.
		a.setStatus(newWorkingStatus(statusVerbForTool(tb.name), u.ToolCallID))
		// Content carries the completed argument JSON before execution. It goes to
		// the box title, which is where what a call acts on is named; the status
		// line takes the phase alone.
		for _, item := range u.Content {
			if item.Content.Text != "" {
				tb.SetArgs(item.Content.Text)
			}
		}
		tb.SetStatus("in_progress", "", 0, 0)
	case "completed", "failed", "cancelled":
		for _, item := range u.Content {
			if item.Content.Text != "" {
				preview = item.Content.Text
				break
			}
		}
		tb.SetStatus(u.Status, preview, omitted, total)
		if a.turnActive {
			// The step is done; the turn is back to waiting on the model.
			a.setStatus(newWaitingStatus())
		}
	}
}

func intFromAny(v interface{}) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// applyFollow tracks a turn the server started on its own - a background wake -
// that this console follows over --remote (internal/remote/follow.go). While it
// runs the status line works as it does for a turn the operator started: the
// clock and the tokens arrive on the turn's own turn_progress frames. When it
// ends, the transcript closes the turn and a prompt it left on screen, now
// answered or withdrawn, is taken down.
func (a *App) applyFollow(u remote.FollowUpdate) {
	a.curAssistant = nil
	if u.Active {
		a.clearSuggestion()
		if !a.turnActive {
			a.stepStatus = newWaitingStatus()
			a.stepBlocked = ""
			a.turnStartedAt, a.turnTokens = time.Time{}, 0
			a.turnSpeed = nil
			a.startSpinner()
		}
		return
	}
	if !a.turnActive {
		a.stopSpinner()
		a.turnStartedAt, a.turnTokens = time.Time{}, 0
		a.turnSpeed = nil
	}
	a.dropAbandonedGate()
	a.refreshTasks()
	a.startSuggestion(a.sessionID)
}

// followSessionFolder lists the context of the folder the session works in
// now when a turn moved it (worktree_open, worktree_exit, /worktree): the
// header names what the prompt of the next turn carries.
func (a *App) followSessionFolder() {
	if a.serviceBacked() || a.mgr == nil {
		return
	}
	if st := a.mgr.SessionByID(a.sessionID); st != nil && !session.SameWorkspacePath(st.GetCWD(), a.headerCWD) {
		a.populateHeader()
	}
}
