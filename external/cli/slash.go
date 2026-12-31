//go:build cli

package cli

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// dispatchSlash intercepts client-side slash commands. Returns true when the
// text was handled locally; /compact, /plugin, skill commands and settings
// commands followed by a message fall through to the agent.
func (a *App) dispatchSlash(text string) bool {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	fields := strings.Fields(trimmed)
	cmd := strings.TrimPrefix(fields[0], "/")
	if a.dispatchSettings(trimmed, fields) {
		return true
	}
	switch cmd {
	case "export", "import":
		return a.dispatchArchive(cmd, trimmed[len(fields[0]):])
	case "resume":
		if len(fields) == 2 {
			if err := session.ValidateFolderSessionID(fields[1]); err != nil {
				a.appendStatus(roleError, "resume: "+err.Error())
				return true
			}
			a.resumeIntoWithBinding(fields[1], true)
		} else {
			a.openResumeSelector()
		}
		return true
	case "new":
		a.newSession()
		return true
	case "login":
		a.dispatchLogin(fields[1:])
		return true
	case "theme":
		a.openThemeSelector()
		return true
	case "hotkeys":
		a.showHotkeys()
		return true
	case "queue":
		a.dispatchQueueCommand(strings.Join(fields[1:], " "))
		return true
	case "usage":
		a.showUsage()
		return true
	case "update":
		a.dispatchUpdate(fields[1:])
		return true
	case "tasks":
		a.openTasksOverlay()
		return true
	case "mcp":
		a.openMCP()
		return true
	case "goal":
		// A bare /goal opens the goal menu; anything after it is a command
		// the session manager answers, sent like a prompt.
		if len(fields) == 1 {
			a.openGoalMenu()
			return true
		}
		return false
	case "docs", "help":
		a.openDocsOverlay(strings.Join(fields[1:], " "))
		return true
	case "quit", "exit":
		a.requestQuit(nil)
		return true
	}
	return a.panelCommand(fields)
}

// dispatchSettings handles the settings commands (session.ParseSettingsCommands):
// /model, /reasoning (/effort), /think, /nothink, /agent, /plan, /ask and
// /permissions, with --once or --count=N. A bare /model, /reasoning or
// /permissions opens its picker. Commands followed by a message are not
// taken here: the prompt goes to the agent, whose manager takes them before
// the turn that message starts, so both halves land in the same turn.
func (a *App) dispatchSettings(trimmed string, fields []string) bool {
	cmd, ok := session.LookupSettingsCommand(fields[0])
	if !ok {
		return false
	}
	if len(fields) == 1 {
		switch cmd.Setting {
		case session.SettingModel:
			a.openModelSelector()
			return true
		case session.SettingServiceTier:
			a.openServiceTierSelector()
			return true
		case session.SettingReasoning:
			if cmd.Name == "reasoning" {
				if a.busyWithLocalShell() {
					return true
				}
				a.openReasoningSelector()
				return true
			}
		case session.SettingPermissionMode:
			a.openPermissionSelector()
			return true
		case session.SettingToolset:
			a.openToolsetSelector()
			return true
		}
	}
	line, err := session.ParseSettingsCommands(trimmed)
	if err != nil {
		a.appendStatus(roleWarning, err.Error())
		return true
	}
	if line.Empty() || strings.TrimSpace(line.Rest) != "" {
		// A typed "/model <id> <prompt>" is a session-scoped pick on this
		// surface even though the manager applies it inside the turn: the
		// console remembers it like a menu pick (turn-scoped forms live in
		// line.Turns and never reach this).
		if m := line.Session.Model; m != nil && slices.Contains(a.modelIDs(), *m) {
			a.rememberModel(*m)
		}
		return false
	}
	if a.busyWithLocalShell() {
		return true
	}
	// Bare session-scoped commands (e.g. "/model <id>") are remembered
	// before the worker runs, so a following "/new" does not race the file.
	if m := line.Session.Model; m != nil && slices.Contains(a.modelIDs(), *m) {
		a.rememberModel(*m)
	}
	changes := make([]session.SettingsChange, 0, 1+len(line.Turns))
	if !line.Session.Empty() {
		changes = append(changes, line.Session)
	}
	changes = append(changes, line.Turns...)
	a.applySettings(changes...)
	return true
}

// applySettings sends settings changes to the manager in order. The notice
// comes back as a session_settings update (updates.go), which is where the
// footer follows the change too.
func (a *App) applySettings(changes ...session.SettingsChange) {
	sessionID := a.sessionID
	// A worker, like the turn: the setter writes the session bundle, and
	// JoinWorkers lets that write finish before the process exits.
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		for _, ch := range changes {
			ch.Source = "console"
			snap, err := a.mgr.ApplySessionSettings(context.Background(), sessionID, ch)
			if err != nil {
				_ = a.Sender().SendSessionUpdate(sessionID, statusErr{msg: err.Error()})
				return
			}
			if ch.ServiceTier != nil {
				a.rememberServiceTier(snap.ServiceTier)
			}
			_ = a.Sender().SendSessionUpdate(sessionID, settingsApplied{settings: snap})
		}
	}()
}

// settingsApplied is an internal update carrying the snapshot a change
// answered with, so the footer follows it even when no event arrives (a
// remote server's events stream that is not connected).
type settingsApplied struct{ settings acp.SessionSettings }

// adoptSettingsSnapshot shows the settings of a session just entered, its
// permission mode and its turn overrides included (#362). Entering a session
// starts the version order over: the snapshots of the session left behind are
// dropped by their session id, not by their version.
func (a *App) adoptSettingsSnapshot(snap acp.SessionSettings) {
	a.settingsVersion = 0
	a.applySettingsSnapshot(snap)
}

// applySettingsSnapshot adopts a settings snapshot: the model and the
// reasoning the footer shows, the mode, the permission mode and the turn
// overrides. A snapshot older than the one already shown is dropped.
func (a *App) applySettingsSnapshot(snap acp.SessionSettings) {
	if snap.Version != 0 && snap.Version < a.settingsVersion {
		return
	}
	a.settingsVersion = snap.Version
	a.adoptReasoningOption(snap)
	if snap.Model != "" {
		a.modelID = snap.Model
	}
	a.reasoning = snap.Reasoning
	a.adoptServiceTierOption(snap)
	if snap.Mode != "" {
		a.modeID = snap.Mode
		a.foot.SetSession("", a.modeID)
	}
	a.foot.SetSettings(snap.PermissionMode, snap.Overrides)
	a.foot.SetToolset(snap.Toolset)
	a.adoptToolsetOption(snap)
	a.refreshFooterModel()
	a.screen.RequestRender()
}

// The remote footer and picker read the option from the initial handshake.
// A slash command or a model change can deliver a newer settings snapshot
// without a config_option_update. Adopt both the value and the offered levels.
func (a *App) adoptReasoningOption(snap acp.SessionSettings) {
	opt := a.reasoningOption()
	if len(snap.ReasoningChoices) == 0 {
		if opt == nil {
			return
		}
		// Older servers omit choices even on reset. Never carry the old
		// model's options over to a different model.
		if snap.ReasoningChoices == nil && (snap.Model == "" || snap.Model == a.modelID) {
			opt.CurrentValue = snap.Reasoning
		} else {
			a.configOpts = slices.DeleteFunc(a.configOpts, func(o acp.ConfigOption) bool { return o.ID == "reasoning" })
		}
		return
	}
	if opt == nil {
		a.configOpts = append(a.configOpts, acp.ConfigOption{
			ID: "reasoning", Name: "Reasoning", Category: "thought_level", Type: "select",
		})
		opt = &a.configOpts[len(a.configOpts)-1]
	}
	opt.CurrentValue = snap.Reasoning
	opt.Options = make([]acp.ConfigOptionValue, 0, len(snap.ReasoningChoices))
	for _, level := range snap.ReasoningChoices {
		opt.Options = append(opt.Options, acp.ConfigOptionValue{Value: level, Name: level})
	}
}

// adoptToolsetOption brings the toolset option in line with a settings
// snapshot: the presets and the session's toolset, or no option while the
// snapshot names no preset. It is how a console over --remote hears that the
// server's presets changed, since its picker reads this option.
func (a *App) adoptToolsetOption(snap acp.SessionSettings) {
	opts := make([]acp.ConfigOption, 0, len(a.configOpts)+1)
	at := -1
	for _, o := range a.configOpts {
		if o.ID == "toolset" {
			at = len(opts)
			continue
		}
		opts = append(opts, o)
	}
	if len(snap.ToolsetChoices) > 0 {
		values := make([]acp.ConfigOptionValue, 0, len(snap.ToolsetChoices))
		for _, c := range snap.ToolsetChoices {
			values = append(values, acp.ConfigOptionValue{Value: c, Name: c})
		}
		opt := acp.ConfigOption{ID: "toolset", Name: "Toolset", Category: "_toolset",
			Type: "select", CurrentValue: snap.Toolset, Options: values}
		if at < 0 {
			// Before the permission mode, where the manager puts it.
			at = len(opts)
			for i, o := range opts {
				if o.ID == "permission_mode" {
					at = i
					break
				}
			}
		}
		opts = append(opts[:at], append([]acp.ConfigOption{opt}, opts[at:]...)...)
	}
	a.configOpts = opts
}

// openPermissionSelector is the /permissions picker: when tools ask for
// approval in this session (#292). The session's choice is part of its
// metadata and survives a restart (#512).
func (a *App) openPermissionSelector() {
	if a.busyWithLocalShell() {
		return
	}
	items := []tui.SelectItem{
		{Value: "ask", Label: "ask", Description: "Ask before commands and file writes"},
		{Value: "accept_edits", Label: "accept_edits", Description: "Writes in the workspace pass; the rest still asks"},
		{Value: "bypass", Label: "bypass", Description: "Nothing asks for approval"},
	}
	sel := newSelectorModal(a.theme, "Permission mode", items, 4, a.screen.RequestRender)
	for i, it := range items {
		if it.Value == a.foot.permission {
			sel.list.SetSelectedIndex(i)
			break
		}
	}
	sel.OnDone = func(item *tui.SelectItem) {
		a.closeModal()
		if item == nil {
			a.screen.RequestRender()
			return
		}
		mode := item.Value
		a.applySettings(session.SettingsChange{PermissionMode: &mode})
	}
	a.openModal(sel)
}

func (a *App) openThemeSelector() {
	if a.busyWithLocalShell() {
		return
	}
	items := []tui.SelectItem{
		{Value: "dark", Label: "dark", Description: "Coddy dark palette"},
		{Value: "light", Label: "light", Description: "Coddy light palette"},
	}
	sel := newSelectorModal(a.theme, "Select theme", items, 4, a.screen.RequestRender)
	sel.OnDone = func(item *tui.SelectItem) {
		a.closeModal()
		if item != nil && item.Value != a.themeName {
			a.switchTheme(item.Value)
		}
		a.screen.RequestRender()
	}
	a.openModal(sel)
}

// switchTheme rebuilds themed content in place, preserving the editor text.
func (a *App) switchTheme(name string) {
	pendingText := a.editor.Text()
	a.applyTheme(name)
	// Rebuild the static chrome; transcript components keep their pre-baked
	// colors (documented v1 limitation, matches a fresh-session restart).
	a.header = newHeader(a.theme)
	a.header.SetExpanded(a.expanded)
	a.populateHeader()
	previous := a.foot
	a.foot = newFooter(a.theme, a.config().Paths.CWD)
	if previous != nil {
		// What the footer shows is state, not chrome: the token and context
		// counters, the permission mode and the turn overrides, the MCP count,
		// the running tasks, the session goal and the usage line all survive
		// the theme. Only the palette, the folder and its branch are taken
		// afresh.
		kept := *previous
		kept.theme, kept.cwd, kept.gitBranch = a.foot.theme, a.foot.cwd, a.foot.gitBranch
		a.foot = &kept
	}
	a.refreshFooterModel()
	a.foot.SetSession("", a.modeID)
	a.editor = tui.NewEditor(a.term, tui.EditorTheme{BorderColor: a.theme.FgFn(roleBorderMuted)}, 0)
	a.editor.OnSubmit = a.onSubmit
	a.editor.OnChange = a.onEditorChange
	a.editor.SetAutocomplete(a.newCompletion(), selectListTheme(a.theme), tui.SelectListLayout{MinPrimaryColumnWidth: 12, MaxPrimaryColumnWidth: 40}, a.screen.RequestRender)

	// The queue is state like the usage line: the same widget goes back on the
	// screen, repainted in the new palette. Leaving it out of the rebuilt tree
	// hid every follow-up waiting for the running turn until the next restart.
	a.queue.theme = a.theme
	a.queue.SetRows(a.queue.rows)
	a.editorWrap = &tui.Container{}
	a.editorWrap.AddChild(a.editor)
	a.buildPanelDesktop()
	if pendingText != "" {
		a.editor.SetText(pendingText)
	}
	a.screen.SetFocus(a.editor)
	a.screen.Invalidate()
}

func (a *App) openResumeSelector() {
	// Refuse before the picker opens, not after a session is chosen.
	if a.busyWithLocalShell() {
		return
	}
	sessionID := a.sessionID
	go func() {
		cwd := a.config().Paths.CWD
		res, err := a.mgr.HandleSessionList(context.Background(), acp.SessionListParams{CWD: &cwd})
		if err != nil {
			_ = a.Sender().SendSessionUpdate(sessionID, statusErr{msg: "resume: " + err.Error()})
			return
		}
		select {
		case a.updatesCh <- updateMsg{sessionID: sessionID, update: resumeList{res: res}}:
		case <-a.closed:
		}
	}()
}

func (a *App) showHotkeys() {
	lines := []string{
		"enter send · shift+enter/ctrl+j newline",
		"escape interrupt · ctrl+c clear/exit · ctrl+d exit",
		"ctrl+l model selector · ctrl+p cycle models",
		"shift+tab cycle reasoning · /reasoning [level] · /think · /nothink · ctrl+t thinking · ctrl+o expand",
		"/agent /plan /ask mode · /permissions ask|accept_edits|bypass · add --once or --count=N for a few turns",
		"up/down prompt history · / commands · @ file mention",
		"ctrl+v or alt+v paste a picture: with a display it opens for markup first, Done attaches it",
		"!!<command> run it here, hidden from the agent",
		"/login pick a model provider and set it up · /login neuraldeep|codex|devin|opencode|<name> goes straight to one",
		"/usage provider quota, resets and wallet",
		"/tasks background tasks: enter output · s stop · r refresh · escape back",
		"/mcp MCP servers: enter details · toggle server or tool · approve project trust",
		"/goal session goal: status, last check · pause, resume, clear · /goal <objective> sets one and starts work",
		"/worktree <branch> move the chat into a git worktree · /worktree exit back to the main checkout, removing a worktree that holds nothing · --keep keeps it · --remove removes it or refuses",
		"F1 or /docs [words] built-in documentation: type to search · enter read · n/p turn pages",
	}
	a.appendStatus(roleDim, strings.Join(lines, "\n"))
}

// resumeList is an internal update carrying the /resume picker data.
type resumeList struct{ res *acp.SessionListResult }

// openResumePicker shows the /resume selector over the fetched session list.
func (a *App) openResumePicker(res *acp.SessionListResult) {
	// The list arrives asynchronously: a command may have started since.
	if a.busyWithLocalShell() {
		return
	}
	if res == nil || len(res.Sessions) == 0 {
		a.appendStatus(roleDim, "No sessions to resume in this folder")
		return
	}
	items := make([]tui.SelectItem, 0, len(res.Sessions))
	for _, s := range res.Sessions {
		label := s.SessionID
		if s.Title != nil && *s.Title != "" {
			label = tui.SanitizeText(*s.Title)
		}
		desc := shortSessionID(s.SessionID)
		if s.UpdatedAt != nil && *s.UpdatedAt != "" {
			desc = relativeTime(*s.UpdatedAt) + " · " + desc
		}
		items = append(items, tui.SelectItem{Value: s.SessionID, Label: label, Description: desc})
	}
	sel := newSelectorModal(a.theme, "Resume Session", items, 10, a.screen.RequestRender)
	sel.OnDone = func(item *tui.SelectItem) {
		a.closeModal()
		if item == nil {
			a.screen.RequestRender()
			return
		}
		a.resumeInto(item.Value)
	}
	a.openModal(sel)
}

// resumeInto switches the transcript to an existing session, serialized the
// same way as /new: never while another switch runs, and only after a live
// turn has ended.
func (a *App) resumeInto(id string) {
	a.resumeIntoWithBinding(id, false)
}

func (a *App) resumeIntoWithBinding(id string, savedBinding bool) {
	if a.switching || a.archiveStop != nil {
		a.appendStatus(roleWarning, "A session switch is already in progress")
		return
	}
	if a.shellActive {
		a.appendStatus(roleWarning, "A local command is running (escape to stop it)")
		return
	}
	if savedBinding {
		if id == a.sessionID {
			return
		}
		a.pendingResume = &resumeBuffer{id: id}
	}
	a.switching = true
	a.deferUntilTurnEnd(func() { a.startResumeWorker(a.sessionID, id, savedBinding) })
}

type resumeBuffer struct {
	id      string
	updates []updateMsg
}

func (a *App) startResumeWorker(old, id string, savedBinding bool) {
	if !savedBinding {
		a.resetTranscript()
		a.panels.reset()
		a.sessionID = id
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		params := acp.SessionLoadParams{SessionID: id, CWD: a.config().Paths.CWD}
		if savedBinding && !a.serviceBacked() {
			params.CWD = ""
			if st := a.mgr.SessionByID(id); st != nil {
				params.AdditionalDirectories = st.AdditionalDirectoriesForPersist()
			} else if store := a.mgr.FileStore(); store != nil {
				if meta, err := store.ReadMeta(id); err == nil {
					params.AdditionalDirectories = meta.AdditionalDirectories
				}
			}
		}
		res, err := a.mgr.HandleSessionLoad(a.workCtx, params)
		if err != nil {
			a.postUI(func() {
				if savedBinding {
					a.pendingResume = nil
				}
				a.switching = false
				a.appendStatus(roleError, "resume: "+err.Error())
				if savedBinding {
					a.flushPromptsAfterTurn()
				}
			})
			return
		}
		var modes *acp.ModeState
		var opts []acp.ConfigOption
		if res != nil {
			modes = res.Modes
			opts = res.ConfigOptions
		}
		resumed := sessionResumed{id: id, modes: modes, opts: opts}
		// The whole snapshot, so the footer shows what the session has
		// changed for its next turns as well as its permission mode.
		if snap, err := a.mgr.SessionSettings(id); err == nil {
			resumed.settings = &snap
		}
		// And its goal, so the footer names it right away (over --remote
		// the goal the loaded transcript came with).
		if gb := a.goalBackend(); gb != nil {
			if goal, err := gb.SessionGoal(id); err == nil {
				resumed.goal = &goal
			}
		}
		a.postUI(func() {
			if savedBinding {
				pending := a.pendingResume
				a.pendingResume = nil
				a.promptsAfterTurn = slices.DeleteFunc(a.promptsAfterTurn, func(p heldPrompt) bool { return p.sessionID == old })
				a.resetTranscript()
				a.panels.reset()
				a.sessionID = id
				for _, msg := range pending.updates {
					a.applyLoopMessage(msg)
				}
			}
			a.applyLoopMessage(updateMsg{sessionID: id, update: resumed})
		})
		if old != "" && old != id {
			a.mgr.ForgetLiveSession(old)
		}
		a.mgr.HandleSessionReady(id)
	}()
}

// sessionResumed is an internal update completing /resume.
type sessionResumed struct {
	id       string
	modes    *acp.ModeState
	opts     []acp.ConfigOption
	settings *acp.SessionSettings
	goal     *acp.SessionGoalUpdate
}

// shortSessionID trims a session id to a readable prefix.
func shortSessionID(id string) string {
	if len(id) > 16 {
		return id[:16]
	}
	return id
}

// relativeTime renders an RFC3339 timestamp as a coarse "Nx ago" label.
func relativeTime(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h ago"
	default:
		return strconv.Itoa(int(d.Hours()/24)) + "d ago"
	}
}
