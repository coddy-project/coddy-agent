//go:build cli

package cli

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/docs"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/providerlogin"
	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/shell"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// appTerminal is the terminal contract the app needs beyond rendering.
type appTerminal interface {
	tui.Terminal
	Start(onInput func([]byte), onResize func()) error
	Stop()
	SetTitle(title string)
}

// turnDone is an internal loop message posted when a prompt worker returns.
type turnDone struct {
	sessionID string
	stop      string
	err       error
	// notice says why a turn stopped before its answer (its step limit,
	// the model's output limit).
	notice string
	// woken marks the turn a finished background task started: a busy
	// refusal of it is the waker's to retry, not a failure to report.
	woken bool
}

// App is the interactive console application: one UI goroutine over a
// session manager, rendering ACP updates into a component tree.
type App struct {
	panels      consolePanels
	panelCancel context.CancelFunc
	// cfgAt is the live process configuration. config_commit and
	// config_rollback swap it from a turn worker (see replaceConfig) while
	// the UI goroutine and other workers keep reading it, hence the atomic.
	cfgAt atomic.Pointer[config.Config]
	mgr   backend
	// settingsVersion is the version of the last settings snapshot shown.
	settingsVersion uint64
	// The session goal (goal.go): the snapshot on screen and its version; the
	// versions whose notice was handled already, so the copy of an update that
	// arrives down a second stream is not printed twice; whether the running
	// turn is a goal command typed here, which answers for its first notice
	// itself; and the goal menu while it is on screen.
	goal        *acp.SessionGoal
	goalVersion uint64
	goalNoticed []uint64
	goalEchoes  []string
	// promptsAfterTurn are menu prompts whose turn was over before they could
	// queue behind it, sent once the console sees it end (queue.go).
	promptsAfterTurn []heldPrompt
	goalMenu         *selectorModal
	log              *slog.Logger

	// remoteURL is set only for an explicit --remote origin.
	remoteURL     string
	attachedLocal bool
	// completion is the editor's autocomplete; rebuilt with the editor.
	completion *completionProvider
	// configOpts is the last adopted session option set (model catalog).
	configOpts []acp.ConfigOption
	// toolFullCache and toolFullPending back the async remote ctrl+o expand.
	toolFullCache   map[string]string
	toolFullPending map[string]bool
	term            appTerminal
	theme           *tui.Theme

	screen *tui.MainScreen

	// UI tree.
	header *header
	// headerCWD is the folder the header last listed the context of.
	headerCWD string
	chat      *tui.Container
	status    *tui.Container
	plan      *planWidget
	// queue shows the follow-ups waiting for the running turn (queue.go).
	queue                 *queueWidget
	queuePreference       session.QueueMode
	pendingQueueText      string
	pendingQueueAlternate bool
	// queueChoiceLine is the open question about the queue mode, removed from
	// the transcript once the operator answers or dismisses it.
	queueChoiceLine *statusLine
	editorWrap      *tui.Container
	editor          *tui.Editor
	foot            *footer

	spinner     *tui.Loader
	stepStatus  liveStatus
	stepBlocked string
	turnActive  bool
	// lang is the terminal's documentation language ("en"/"ru"), resolved once
	// at start; the few status phrases the console localizes follow it.
	lang string
	// mcpConnected of mcpTotal configured MCP servers have answered while
	// mcpPending (mcp_status.go); mcpReported remembers the servers whose
	// failure or hold was already said in the visible transcript.
	mcpConnected int
	mcpTotal     int
	mcpPending   bool
	mcpReported  map[string]bool
	// mcpGeneration is the dial the shown progress belongs to; an update of
	// an older dial that arrives late is dropped (mcp_status.go).
	mcpGeneration uint64
	turnSessionID string
	// The running turn's own numbers, which lead the status line (status.go): when it
	// started, the tokens the model has generated in it (acp.TurnProgressUpdate) and
	// the background tasks running right now (tasks.go).
	turnStartedAt time.Time
	turnTokens    int
	turnSpeed     *float64
	runningTasks  int
	// tasks is the last read of the session's background tasks, newest first;
	// tasksReading says a read is in flight and tasksTimer stops the armed poll.
	tasks        []bgtask.Snapshot
	tasksReading bool
	tasksTimer   func() bool
	// Output reads of the task open in /tasks: taskOutputSeq numbers them,
	// taskOutputApplied is the number of the answer on screen - an older answer that
	// arrives after it is dropped - and taskOutputInflight counts the reads not yet
	// answered, so the poll does not queue more behind a slow server.
	taskOutputSeq      int
	taskOutputApplied  int
	taskOutputInflight int
	// Remote activity drives Stop/queue but never owns or releases our worker.
	remoteTurnActive       bool
	remoteActivityRevision uint64
	switching              bool
	archiveStop            context.CancelFunc
	pendingResume          *resumeBuffer
	pendingSwitch          func()
	readyPending           string
	lastCtrlC              time.Time
	expanded               bool
	hideThink              bool
	themeName              string
	plain                  bool

	// Streaming state.
	curAssistant           *assistantMessage
	messagePatchAssistants map[string]*assistantMessage
	messagePatchRevisions  map[string]uint64
	toolBoxes              map[string]*toolBox
	lastToolID             string

	// Local shell state (the `!!` prefix): the running command, its block, and
	// the most recent block, which ctrl+o expands.
	shellActive   bool
	shellStopping bool
	shellCmd      *shell.OperatorCommand
	curShell      *shellBox
	lastShell     *shellBox

	// The follow-up prompt suggestion (prompt_suggestion.go): the suggestion
	// on screen, its generation (a turn's late answer is dropped), and the
	// cancel of a prediction still running. UI-goroutine state only.
	suggestion       *activeSuggestion
	suggestionGen    uint64
	suggestionCancel context.CancelFunc
	// A successful remote response may precede its server-idle notification.
	suggestionWaiting bool

	sessionID string
	modeID    string
	modelID   string

	// wakesHeld remembers the wakes of other sessions the operator has been
	// told about (background.go), so a held wake is announced once.
	wakesHeld map[string]bool
	reasoning string
	// reasoningMu serializes backend updates without blocking the UI goroutine
	// while an earlier update is in flight.
	reasoningMu   sync.Mutex
	reasoningTail chan struct{}

	// Provider usage on the status bar (usage.go): the reset timer, the
	// notices already shown, the follow-up armed after a passed reset, and
	// the timer factory tests replace.
	usageTimer func() bool
	// usageResume is the pending note that a waiting turn's reset passed.
	usageResume   func() bool
	usageNotified map[string]bool
	usageFollowUp string
	usageAfterFn  func(time.Duration, func()) func() bool

	slashServer []tui.AutocompleteItem

	// updates owns the local binary; serverUpdates is set for --remote and
	// attached local runtimes. Their snapshots feed the header hints.
	updates       consoleUpdateService
	serverUpdates serverUpdateClient
	localUpdate   consoleUpdateStatus
	serverUpdate  consoleUpdateStatus
	updateBusy    bool

	updatesCh chan updateMsg
	permCh    chan permRequest
	questCh   chan questRequest
	inputCh   chan terminalEvent
	resizeCh  chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
	doneCh    chan struct{}
	workers   sync.WaitGroup
	workCtx   context.Context
	workStop  context.CancelFunc

	modal tui.Component
	// gateCtx is the context of the asker behind the permission or question
	// modal on screen, gateStop the watch that takes it down when that asker
	// gives up, and gates the ones waiting behind it (gates.go).
	gateCtx  context.Context
	gateStop func() bool
	gates    []pendingGate

	mdTheme tui.MarkdownTheme

	// Pictures pasted into the prompt (image_paste.go): how the clipboard is
	// read and a picture marked up, whether one is on its way, and the
	// pictures the [image #N] markers name.
	imgIO     imageIO
	imageBusy bool
	pasted    map[int]pastedImage
	pastedSeq int

	// setup is the walk through the provider picker that is waiting for a
	// provider to list its models (onboarding.go): the one step of the setup
	// with no modal on screen. nil when none is.
	setup *providerSetupRun
	// The sign-in /login runs (login.go): the one in progress, how the
	// configuration it writes is installed (the manager's InstallConfig; nil
	// over --remote), how its page is opened, and the ChatGPT issuer a test
	// replaces.
	login            *loginRun
	installConfig    func(*config.Config) error
	openURL          func(string) error
	browserAvailable func() bool
	codexIssuer      string
	loginRunner      func(context.Context, *config.Config, *config.ProviderConfig, providerlogin.Hooks) (providerlogin.Result, error)

	quitErr error
}

// newApp assembles the application over an existing manager and terminal.
func newApp(cfg *config.Config, mgr backend, log *slog.Logger, term appTerminal, themeName string, plain bool) *App {
	a := &App{
		mgr:                    mgr,
		log:                    log,
		term:                   term,
		themeName:              themeName,
		plain:                  plain,
		toolBoxes:              map[string]*toolBox{},
		messagePatchAssistants: map[string]*assistantMessage{},
		messagePatchRevisions:  map[string]uint64{},
		toolFullCache:          map[string]string{},
		toolFullPending:        map[string]bool{},
		updatesCh:              make(chan updateMsg, 1024),
		permCh:                 make(chan permRequest),
		questCh:                make(chan questRequest),
		inputCh:                make(chan terminalEvent, 64),
		resizeCh:               make(chan struct{}, 1),
		closed:                 make(chan struct{}),
		doneCh:                 make(chan struct{}),
		openURL:                defaultOpenURL,
		browserAvailable:       defaultBrowserAvailable,
		lang:                   docs.LangFromEnv(os.Getenv),
	}
	a.cfgAt.Store(cfg)
	a.workCtx, a.workStop = context.WithCancel(context.Background())
	a.applyTheme(themeName)
	a.buildTree()
	return a
}

// Sender returns the acp.UpdateSender facade for the manager and turns.
func (a *App) Sender() acp.UpdateSender { return &sender{app: a} }

// config returns the live process configuration (never nil after newApp).
func (a *App) config() *config.Config { return a.cfgAt.Load() }

// replaceConfig adopts a reloaded process configuration. config_commit and
// config_rollback call it from the turn worker once the manager reloaded,
// so the pointer swap happens here and the visible refresh (model catalog,
// footer, header sections) is queued for the UI goroutine. st is the
// session whose turn committed; its option set carries the new model
// catalog.
func (a *App) replaceConfig(next *config.Config, st *session.State) {
	if a == nil || next == nil {
		return
	}
	a.cfgAt.Store(next)
	msg := configReloaded{}
	sessionID := ""
	if st != nil {
		sessionID = st.GetID()
		msg.opts = session.BuildACPConfigOptions(next, st)
	}
	_ = a.Sender().SendSessionUpdate(sessionID, msg)
}

// configReloaded is the internal update completing replaceConfig on the UI
// goroutine.
type configReloaded struct{ opts []acp.ConfigOption }

func (a *App) applyTheme(name string) {
	a.themeName = name
	a.theme = newTheme(name)
	a.mdTheme = markdownTheme(a.theme, !a.plain)
}

func (a *App) buildTree() {
	a.screen = tui.NewMainScreen(a.term)
	a.screen.SetClearOnShrink(false)

	a.header = newHeader(a.theme)
	a.chat = &tui.Container{}
	a.status = &tui.Container{}
	a.plan = newPlanWidget(a.theme)
	a.queue = newQueueWidget(a.theme)
	a.queuePreference = session.QueueMode(a.config().Agent.QueueMode)
	a.editor = tui.NewEditor(a.term, tui.EditorTheme{BorderColor: a.theme.FgFn(roleBorderMuted), PlaceholderColor: a.theme.FgFn(roleDim)}, 0)
	a.editor.OnSubmit = a.onSubmit
	a.editor.OnAlternateSubmit = func(text string) bool {
		if text == "" || (!a.turnActive && !a.remoteTurnActive) {
			return false
		}
		a.submitQueueChoice(text, true)
		return true
	}
	a.editor.OnChange = a.onEditorChange
	a.editor.OnPlaceholderAccepted = func(string) { a.suggestionAccepted() }
	a.editorWrap = &tui.Container{}
	a.editorWrap.AddChild(a.editor)
	a.foot = newFooter(a.theme, a.config().Paths.CWD)

	a.buildPanelDesktop()
	a.screen.SetFocus(a.editor)

	a.editor.SetAutocomplete(a.newCompletion(), selectListTheme(a.theme), tui.SelectListLayout{MinPrimaryColumnWidth: 12, MaxPrimaryColumnWidth: 40}, a.screen.RequestRender)
}

// mentionConsoleWait is how long the console waits for the first index of a
// workspace before it shows what it has; the list fills in when the build
// lands (completionProvider.watchIndex).
const mentionConsoleWait = 150 * time.Millisecond

// newCompletion builds the editor's autocomplete: the slash catalog, and the
// "@" search of the session the draft belongs to, asked in-process or, in
// remote mode, of the server that runs the session.
func (a *App) newCompletion() *completionProvider {
	if a.completion != nil {
		a.completion.Close()
	}
	search := func(ctx context.Context, query string, refresh bool) (session.MentionSearchResult, error) {
		return a.mgr.SearchMentions(ctx, session.MentionSearch{
			SessionID: a.sessionID,
			CWD:       a.config().Paths.CWD,
			Query:     query,
			Limit:     mentionListLimit,
			Refresh:   refresh,
			Wait:      mentionConsoleWait,
			// The "@coddy:" pages and sections are named in the terminal's
			// language.
			Lang: docs.LangFromEnv(os.Getenv),
		})
	}
	p := newCompletionProvider(a.slashCatalog, search, a.serviceBacked())
	p.archives = func(c archiveCompletion) []tui.AutocompleteItem { return a.archiveSuggestions(p, c) }
	p.watchIndex(a.postUI, func() {
		if a.editor != nil {
			a.editor.RefreshAutocomplete()
			a.screen.RequestRender()
		}
	})
	a.completion = p
	return p
}

// uiCall is work posted to the UI loop from another goroutine.
type uiCall func()

// postUI runs fn on the UI loop.
func (a *App) postUI(fn func()) {
	select {
	case a.updatesCh <- updateMsg{update: uiCall(fn)}:
	case <-a.closed:
	}
}

func (a *App) serviceBacked() bool { return a.attachedLocal || a.remoteURL != "" }

// Start begins a session (new or pinned) and populates the header.
func (a *App) Start(ctx context.Context, sessionID string, resume bool) error {
	return a.start(ctx, sessionID, resume, false)
}

func (a *App) start(ctx context.Context, sessionID string, resume, overridePinnedCWD bool) error {
	if resume {
		if err := a.pickSessionBlocking(ctx); err != nil {
			return err
		}
	} else {
		if sessionID != "" {
			if err := session.ValidateFolderSessionID(sessionID); err != nil {
				return fmt.Errorf("--session-id: %w", err)
			}
			a.mgr.SetPreferredSessionID(sessionID)
		}
		cwd := a.config().Paths.CWD
		if sessionID != "" && !overridePinnedCWD && !a.serviceBacked() {
			// The manager uses the saved folder for an existing id and its
			// launch default only when it must create a new bundle.
			cwd = ""
		}
		res, err := a.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: cwd})
		if err != nil {
			return fmt.Errorf("session/new: %w", err)
		}
		// A pinned id may reopen a persisted bundle (its saved model then
		// arrives in the adopted options); only a session minted now gets the
		// console's initial pick, before the options are adopted.
		var modelErr error
		if sessionID == "" {
			modelErr = a.applyInitialModel(ctx, res)
		}
		a.adoptSession(res.SessionID, res.Modes, res.ConfigOptions)
		a.reportInitialModelError(res.SessionID, modelErr)
		// Ready (slash catalog + deferred replay for reopened bundles) fires
		// once the UI loop is draining updates, so a large replay can never
		// fill the channel while nothing consumes it.
		a.readyPending = res.SessionID
	}
	if a.attachedLocal {
		a.appendStatus(roleDim, "attached to local Coddy runtime")
	} else if a.remoteURL != "" {
		a.appendStatus(roleDim, "remote: "+tui.SanitizeText(a.remoteURL))
	}
	a.populateHeader()
	return nil
}

// ApplyStartupOptions applies --model/--mode/--permission-mode.
func (a *App) ApplyStartupOptions(ctx context.Context, model, mode, permMode string) error {
	if model != "" {
		if _, err := a.mgr.HandleSessionSetConfigOption(ctx, acp.SessionSetConfigOptionParams{
			SessionID: a.sessionID, ConfigID: "model", Value: model,
		}); err != nil {
			return fmt.Errorf("--model: %w", err)
		}
		a.modelID = model
	}
	if mode != "" {
		if err := a.mgr.HandleSessionSetMode(ctx, acp.SessionSetModeParams{SessionID: a.sessionID, ModeID: mode}); err != nil {
			return fmt.Errorf("--mode: %w", err)
		}
		a.modeID = mode
	}
	if permMode != "" {
		// A launch flag sets the session the console opens; the mode new
		// sessions start in follows only a choice made inside a session.
		if _, err := a.mgr.ApplySessionSettings(ctx, a.sessionID, session.SettingsChange{
			PermissionMode: &permMode, Source: "console", SessionOnly: true,
		}); err != nil {
			return fmt.Errorf("--permission-mode: %w", err)
		}
	}
	a.refreshFooterModel()
	return nil
}

func (a *App) adoptSession(id string, modes *acp.ModeState, opts []acp.ConfigOption) {
	switched := id != a.sessionID
	if switched {
		a.panels.reset()
		a.remoteTurnActive, a.remoteActivityRevision = false, 0
		a.queue.Reset()
		a.resetGoal()
		a.clearSuggestion()
	}
	a.sessionID = id
	if switched {
		// The tasks on screen were the other session's, and so were the turn's clock
		// and tokens. The next turn_progress the console hears restores both from the
		// server's figures (applyTurnProgress), so nothing is lost by dropping them,
		// and the line never pairs one session's clock with another's tokens.
		a.resetTasks()
		a.turnStartedAt, a.turnTokens = time.Time{}, 0
		a.turnSpeed = nil
	}
	a.reasoning = ""
	if modes != nil {
		a.modeID = modes.CurrentModeID
	}
	a.configOpts = opts
	permission := ""
	toolset := ""
	for _, opt := range opts {
		if opt.ID == "toolset" {
			toolset = opt.CurrentValue
		}
		if opt.ID == "model" {
			a.modelID = opt.CurrentValue
		}
		if opt.ID == "reasoning" {
			a.reasoning = opt.CurrentValue
		}
		if opt.ID == "permission_mode" {
			permission = opt.CurrentValue
		}
	}
	// The footer names the permission mode of the session on screen, never
	// the one of the session the console left (#362). What a session entered
	// has changed for its next turns arrives with its next snapshot.
	switch {
	case switched:
		a.foot.SetSettings(permission, nil)
	case permission != "":
		a.foot.SetPermission(permission)
	}
	if a.modelID == "" {
		a.modelID = a.config().Agent.Model
	}
	if a.modelID == "" || (a.config().FindModelEntry(a.modelID) != nil && a.config().FindChatModel(a.modelID) == nil) {
		// agent.model is optional: an interactive console picks a model the
		// same way the web composer does - the first configured row.
		a.modelID = a.config().FirstModelID()
	}
	a.foot.SetToolset(toolset)
	a.refreshFooterModel()
	a.foot.SetSession("", a.modeID)
}

func (a *App) refreshFooterModel() {
	if opt := a.reasoningOption(); opt != nil {
		a.reasoning = opt.CurrentValue
	}
	reasoning := a.currentReasoning()
	if reasoning == "" && !a.serviceBacked() {
		if entry := a.config().FindModelEntry(a.modelID); entry != nil {
			reasoning = entry.ReasoningDefault
		}
	}
	a.foot.SetModel(a.modelID, reasoning)
	a.foot.serviceTier = ""
	if opt := a.serviceTierOption(); opt != nil {
		for _, value := range opt.Options {
			if value.Value == opt.CurrentValue {
				a.foot.serviceTier = value.Name
				break
			}
		}
	}
}

func (a *App) populateHeader() {
	var skillNames []string
	rulesCount := 0
	cfg := a.config()
	cwd := cfg.Paths.CWD
	st := a.mgr.SessionByID(a.sessionID)
	var group workspace.Group
	if st != nil {
		cwd = st.GetCWD()
		group = st.WorkspaceGroup()
	}
	if cwd != a.headerCWD {
		a.panels.reset()
	}
	a.headerCWD = cwd
	contextFiles, unreadFiles := standingContextFiles(cfg, cwd, group)
	if st != nil {
		for _, sk := range st.GetSkills() {
			skillNames = append(skillNames, sk.Name)
		}
		rulesCount = len(st.GetRulesCatalog())
	}
	a.header.SetSections(contextFiles, unreadFiles, skillNames, rulesCount, a.headerMCPNames())
	a.header.SetLoginHint(a.needsLogin())
	a.seedMCPStatus()
}

// standingContextFiles lists the documents a session in cwd carries in its
// prompt - the AGENTS.md and DESIGN.md of the agent home and of the workspace,
// the startup projects, then instructions.files, each once -
// and, apart, the entries of instructions.files that name a file the session
// cannot read, each with the reason (session.UnreadInstructionFiles): a file
// the session skips would otherwise simply be missing from the list.
func standingContextFiles(cfg *config.Config, cwd string, group workspace.Group) (read, unread []string) {
	home := cfg.Paths.Home
	standing := rules.LoadWorkspaceStanding(home, cwd, session.ResolveInstructionFiles(cfg.Instructions.Files, cwd, home), group)
	for _, doc := range append(standing.Docs, standing.User...) {
		read = append(read, doc.Label)
	}
	for _, u := range session.UnreadInstructionFiles(cfg.Instructions.Files, cwd, home) {
		unread = append(unread, rules.UserDocLabel(cwd, u.Path)+" (not read: "+u.Reason()+")")
	}
	return read, unread
}

// headerMCPNames lists the MCP servers a session in the console's workspace
// starts: the enabled servers of <home>/mcp.json and the project's
// .coddy/mcp.json that the workspace trust gate lets run.
func (a *App) headerMCPNames() []string {
	cfg := a.config()
	cwd := cfg.Paths.CWD
	gate := mcp.NewTrustGate(cfg)
	var names []string
	for _, srv := range mcp.ListManagedServersTolerant(cfg, cwd, nil) {
		if srv.Config.Disabled || gate.Evaluate(cwd, srv) != mcp.TrustStateAllowed {
			continue
		}
		names = append(names, srv.Config.Name)
	}
	return names
}

// initialTurnStatus is the first step of a turn: waiting for the model, or,
// while the session's configured MCP servers are still connecting, the wait
// for their tool list that comes before it.
func (a *App) initialTurnStatus() liveStatus {
	if a.mcpPending {
		return newWorkingStatus(statusConnectingMCP, mcpStatusStep)
	}
	return newWaitingStatus()
}

// Run drives the UI loop until quit. The terminal must already be started.
func (a *App) Run(ctx context.Context) error {
	defer close(a.doneCh)
	if id := a.readyPending; id != "" {
		a.readyPending = ""
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			a.mgr.HandleSessionReady(id)
		}()
	}
	render := a.newRenderScheduler()
	// A console with no provider that can answer opens the picker before the
	// first prompt, the way the web UI opens its own (onboarding.go). Escape
	// puts it away and the header keeps pointing at /login.
	a.maybeOpenProviderPicker()
	render.now()
	// Release requests begin only once the operator can see and use the console.
	a.startUpdateChecks()
	a.startPanels(ctx)
	if a.panelCancel != nil {
		defer a.panelCancel()
	}
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.closed:
			// requestQuit closed the app: leave without waiting for the next
			// event (double ctrl+c used to hang here until another key).
			return a.quitErr
		case <-poll.C:
			a.pollPanels(nil, false)
		case event, ok := <-a.inputCh:
			if !ok {
				return nil
			}
			if event.paste {
				a.handlePaste(event.data)
				render.now()
				continue
			}
			if a.handleGlobalKey(event.data) {
				if a.quitRequested() {
					return a.quitErr
				}
				render.now()
				continue
			}
			a.dispatchInput(event.data)
			render.now()
		case msg := <-a.updatesCh:
			a.applyLoopMessage(msg)
			render.throttled()
		case req := <-a.permCh:
			a.openPermissionModal(req)
			render.now()
		case req := <-a.questCh:
			a.openQuestionModal(req)
			render.now()
		case <-a.resizeCh:
			a.pollPanels(nil, false)
			a.fitModal(a.modal)
			render.now()
		case <-a.screen.RenderSignal():
			render.throttled()
		case <-render.timerC():
			render.fire()
		}
		if a.quitRequested() {
			return a.quitErr
		}
	}
}

// Close releases the loop channels and cancels turn workers (idempotent). A
// running `!!` command dies with the console; its own worker does the killing
// (see startLocalShell), because Close can be called from another goroutine
// and the command handle belongs to the UI loop.
func (a *App) Close() {
	a.closeOnce.Do(func() {
		close(a.closed)
		a.workStop()
		a.stopUsageTimer()
		a.stopUsageResume()
		a.stopTasksPoll()
	})
}

// JoinWorkers waits for in-flight turn workers up to the timeout so
// persistence and lock release finish before the process exits.
func (a *App) JoinWorkers(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		a.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

type renderScheduler struct {
	app     *App
	last    time.Time
	timer   *time.Timer
	pending bool
}

func (a *App) newRenderScheduler() *renderScheduler { return &renderScheduler{app: a} }

func (r *renderScheduler) now() {
	r.pending = false
	r.last = time.Now()
	r.app.screen.RenderNow()
}

func (r *renderScheduler) throttled() {
	since := time.Since(r.last)
	if since >= 16*time.Millisecond {
		r.now()
		return
	}
	if !r.pending {
		r.pending = true
		r.timer = time.NewTimer(16*time.Millisecond - since)
	}
}

func (r *renderScheduler) timerC() <-chan time.Time {
	if r.timer == nil {
		return nil
	}
	return r.timer.C
}

func (r *renderScheduler) fire() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.pending {
		r.now()
	}
}

func (a *App) quitRequested() bool {
	select {
	case <-a.closed:
		return true
	default:
		return false
	}
}

// Keep paste bodies ordered with the keys that submit or dismiss a panel.
type terminalEvent struct {
	data  []byte
	paste bool
}

// OnTerminalInput feeds raw terminal sequences (called from the read loop via
// the stdin buffer).
func (a *App) OnTerminalInput(seq []byte) {
	select {
	case a.inputCh <- terminalEvent{data: seq}:
	case <-a.closed:
	}
}

// OnTerminalPaste feeds a bracketed paste body.
func (a *App) OnTerminalPaste(body []byte) {
	select {
	case a.inputCh <- terminalEvent{data: body, paste: true}:
	case <-a.closed:
	}
}

// OnTerminalResize signals a size change.
func (a *App) OnTerminalResize() {
	select {
	case a.resizeCh <- struct{}{}:
	default:
	}
}

// handleGlobalKey processes app-level bindings before the focused component.
func (a *App) handleGlobalKey(data []byte) bool {
	if a.layoutKey(data) {
		return true
	}
	// ParseKey normalizes ASCII and leaves multibyte text to the editor.
	// A focused drawing can bind one literal printable character.
	if a.modal == nil && a.panels.focus {
		if r, size := utf8.DecodeRune(data); size == len(data) && r != utf8.RuneError && unicode.IsPrint(r) {
			return a.panelKey(string(r))
		}
	}
	key, ok := tui.ParseKey(data)
	if !ok {
		return false
	}
	// Modal open: esc handled by the modal itself; global keys suspended.
	if a.modal != nil {
		return false
	}
	if a.panels.focus && utf8.RuneCountInString(key.Text) == 1 {
		return a.panelKey(key.Text)
	}
	if a.panels.focus && a.panelKey(key.String()) {
		return true
	}
	if a.pendingQueueText != "" {
		switch key.String() {
		case "1", "2":
			mode := session.QueueModeSteer
			if key.String() == "2" {
				mode = session.QueueModeAfterTurn
			}
			text, alternate := a.pendingQueueText, a.pendingQueueAlternate
			a.pendingQueueText = ""
			a.dismissQueueChoice()
			a.queuePreference = mode
			if alternate {
				mode = oppositeQueueMode(mode)
			}
			a.enqueuePromptWithMode(text, mode, true)
			return true
		case "escape":
			a.editor.SetText(a.pendingQueueText)
			a.pendingQueueText = ""
			a.dismissQueueChoice()
			return true
		}
	}
	switch key.String() {
	case "escape":
		if a.editor.AutocompleteOpen() {
			return false // editor closes its own menu
		}
		if a.archiveStop != nil {
			a.archiveStop()
			return true
		}
		if a.shellActive {
			a.stopLocalShell()
			return true
		}
		if a.login != nil {
			a.stopLogin()
			return true
		}
		if a.remoteTurnActive || (a.turnActive && a.turnSessionID == a.sessionID) {
			a.mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: a.sessionID})
			if a.serviceBacked() {
				a.appendStatus(roleDim, "Requesting stop…")
			} else {
				a.appendStatus(roleWarning, "Interrupted by escape")
			}
			return true
		}
		return false
	case "ctrl+c":
		if !a.editor.IsEmpty() {
			a.editor.SetText("")
			return true
		}
		if time.Since(a.lastCtrlC) < 2*time.Second {
			a.requestQuit(nil)
			return true
		}
		a.lastCtrlC = time.Now()
		a.appendStatus(roleDim, "Press ctrl+c again to exit")
		return true
	case "ctrl+d":
		if a.editor.IsEmpty() {
			a.requestQuit(nil)
			return true
		}
		return false
	case "ctrl+l":
		a.openModelSelector()
		return true
	case "f1":
		a.openDocsOverlay("")
		return true
	case "ctrl+p":
		a.cycleModel(1)
		return true
	case "ctrl+shift+p":
		a.cycleModel(-1)
		return true
	case "ctrl+o":
		a.toggleExpanded()
		return true
	case "ctrl+v", "alt+v":
		a.pasteImage()
		return true
	case "ctrl+t":
		a.toggleThinking()
		return true
	case "shift+tab":
		a.cycleReasoning()
		return true
	}
	return false
}

func (a *App) dispatchInput(data []byte) {
	if a.modal != nil {
		if h, ok := a.modal.(tui.InputHandler); ok {
			h.HandleInput(data)
		}
		return
	}
	// The loop renders right after dispatch, so route to the focused
	// component directly instead of the renderer's render-on-input helper.
	if h, ok := a.screen.Focused().(tui.InputHandler); ok {
		h.HandleInput(data)
	}
}

func (a *App) requestQuit(err error) {
	a.quitErr = err
	a.Close()
}

// appendStatus adds a dim status row to the transcript.
func (a *App) appendStatus(role, msg string) {
	a.chat.AddChild(newStatusLine(a.theme, role, msg))
}

// --- modal management ---

// fitModal gives a selector the terminal it has to fit into: its height, and
// the footer drawn under it, which is the only thing between the modal and the
// bottom of the screen. Called when a modal opens and on every resize.
func (a *App) fitModal(c tui.Component) {
	modal, ok := c.(*selectorModal)
	if !ok {
		return
	}
	modal.FitTerminal(a.term.Rows(), func(width int) int { return len(a.foot.Render(width)) })
}

func (a *App) openModal(c tui.Component) {
	a.fitModal(c)
	a.modal = c
	a.editorWrap.Clear()
	a.editorWrap.AddChild(c)
	if f, ok := c.(tui.Focusable); ok {
		f.SetFocused(true)
	}
}

func (a *App) closeModal() {
	// The gate is answered; the status line goes back to the gated step itself
	// (an approved tool only starts executing now, so its clock restarts too).
	a.unblockStatus()
	a.releaseGate()
	a.modal = nil
	a.editorWrap.Clear()
	a.editorWrap.AddChild(a.editor)
	a.screen.SetFocus(a.editor)
	a.openNextGate()
}

func (a *App) openPermissionModal(req permRequest) {
	a.showGate(req.ctx, func() {
		a.blockStatus("Waiting for your approval")
		m := newPermissionModal(a.theme, req.params, a.screen.RequestRender)
		m.OnDone = func(res *acp.PermissionResult) {
			req.reply <- res
			a.closeModal()
			a.screen.RequestRender()
		}
		a.openModal(m)
	})
}

func (a *App) openQuestionModal(req questRequest) {
	a.showGate(req.ctx, func() {
		a.blockStatus("Waiting for your answer")
		m := newQuestionModal(a.theme, req.params, a.screen.RequestRender)
		m.OnDone = func(res *acp.QuestionResult) {
			req.reply <- res
			a.closeModal()
			a.screen.RequestRender()
		}
		a.openModal(m)
	})
}

// --- submit / turn ---

func (a *App) onSubmit(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	// The suggestion's life ends here: what was sent is compared with it and
	// the outcome reported, whether it was taken, retyped, or ignored.
	a.settleSuggestion(text)
	// The address a Devin sign-in waits for is no prompt, nor history.
	if a.feedLoginPaste(text) {
		return
	}
	if a.archiveStop != nil {
		a.appendStatus(roleWarning, "A session archive operation is in progress (escape to cancel)")
		return
	}
	if a.pendingResume != nil {
		a.appendStatus(roleWarning, "A session switch is in progress")
		return
	}
	a.editor.AddToHistory(text)
	if a.dispatchLocalShell(text) {
		return
	}
	text = unescapeLocalShell(text)
	if a.dispatchSlash(text) {
		return
	}
	a.submitPrompt(text)
}

func (a *App) submitPrompt(text string) {
	if a.pendingResume != nil {
		a.promptsAfterTurn = append(a.promptsAfterTurn, heldPrompt{sessionID: a.sessionID, text: text})
		return
	}
	if a.archiveStop != nil {
		a.appendStatus(roleWarning, "A session archive operation is in progress (escape to cancel)")
		return
	}
	if a.turnActive || a.remoteTurnActive {
		// The moment an operator knows most about what the agent should do next
		// is while it is working, so a second prompt joins the queue the turn
		// reads at its next step instead of being refused (queue.go).
		a.submitQueueChoice(text, false)
		return
	}
	if a.shellActive {
		a.appendStatus(roleWarning, "A local command is running (escape to stop it)")
		return
	}
	a.chat.AddChild(newUserMessage(a.theme, text))
	// A goal command answers for itself in its turn (goal.go), so the notice
	// of the change it makes is not printed a second time.
	a.expectGoalEcho(text)
	// The language of the terminal rides on the turn: the documentation the
	// turn's @coddy: mentions attach and its documentation tools read follows
	// it on the server this console drives. A locale with no translation
	// sends none, and the server goes by the language of the prompt.
	a.startTurnWorker(acp.SessionPromptParams{
		SessionID:  a.sessionID,
		Prompt:     []acp.ContentBlock{{Type: "text", Text: text}},
		ImageParts: a.imagePartsFor(text),
	}, &session.PromptRunOpts{
		AutoDescribe:     true,
		StatisticsSource: "console",
		Lang:             docs.TurnLangFromEnv(os.Getenv),
	}, nil)
}

// startTurnWorker runs one prompt on the manager and posts turnDone when it
// returns. The caller has already rendered whatever announces the turn; this
// owns the shared turn state, which is why it runs on the UI goroutine.
//
// done, when non-nil, also receives the turn's error once turnDone is posted: a
// background wake waits on it (background.go), so the waker starts at most one
// turn at a time and hears a busy session as busy.
func (a *App) startTurnWorker(params acp.SessionPromptParams, opts *session.PromptRunOpts, done chan<- error) {
	a.curAssistant = nil
	a.stepStatus = a.initialTurnStatus()
	a.stepBlocked = ""
	a.turnStartedAt = time.Now()
	a.turnTokens = 0
	a.turnSpeed = nil
	a.startSpinner()
	a.turnActive = true
	// A turn running again retires the suggestion of the turn before it.
	a.clearSuggestion()
	// A running turn is when tasks appear: read them on the fast cadence.
	a.armTasksPoll()
	sessionID := params.SessionID
	a.turnSessionID = sessionID
	a.remoteViewEvent("turn.started", nil)
	woken := opts != nil && opts.BackgroundWake != nil
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		res, err := a.mgr.HandleSessionPromptWithSender(a.workCtx, params, a.Sender(), opts)
		stop, notice := "", ""
		if res != nil {
			stop, notice = string(res.StopReason), res.StopNotice
		}
		select {
		case a.updatesCh <- updateMsg{sessionID: sessionID, update: turnDone{sessionID: sessionID, stop: stop, err: err, notice: notice, woken: woken}}:
		case <-a.closed:
		}
		if done != nil {
			done <- err
		}
	}()
}

func (a *App) startSpinner() {
	if a.spinner == nil {
		a.spinner = tui.NewLoader(a.screen.RequestRender, a.theme.FgFn(roleAccent), a.theme.FgFn(roleMuted), statusWaitingModel)
		// Rendered per frame so the elapsed counter ticks off the loader's own 80 ms
		// tick instead of a second timer.
		a.spinner.SetMessageFunc(a.statusMessage)
	}
	a.status.Clear()
	a.status.AddChild(a.spinner)
	a.spinner.Start()
	if !a.plain {
		a.term.SetTitle("coddy · working")
	}
}

func (a *App) stopSpinner() {
	if a.spinner != nil {
		a.spinner.Stop()
	}
	a.status.Clear()
	a.status.AddChild(tui.NewSpacer(1))
	if !a.plain {
		a.term.SetTitle("coddy")
	}
}

// --- model / reasoning / expand toggles ---

func (a *App) modelIDs() []string {
	if values := a.adoptedModelValues(); len(values) > 0 {
		return values
	}
	var ids []string
	for _, m := range a.config().ChatModels() {
		ids = append(ids, m.Model)
	}
	return ids
}

// adoptedModelValues lists the model option values from the current session
// options (empty when the backend advertised none).
func (a *App) adoptedModelValues() []string {
	for _, opt := range a.configOpts {
		if opt.ID != "model" {
			continue
		}
		var values []string
		for _, v := range opt.Options {
			if a.config().FindModelEntry(v.Value) != nil && a.config().FindChatModel(v.Value) == nil {
				continue
			}
			values = append(values, v.Value)
		}
		return values
	}
	return nil
}

func (a *App) openModelSelector() {
	if a.busyWithLocalShell() {
		return
	}
	ids := a.modelIDs()
	items := make([]tui.SelectItem, 0, len(ids))
	current := 0
	for i, id := range ids {
		items = append(items, tui.SelectItem{Value: id, Label: tui.SanitizeText(id)})
		if id == a.modelID {
			current = i
		}
	}
	sel := newSelectorModal(a.theme, "Select model", items, 10, a.screen.RequestRender)
	sel.list.SetSelectedIndex(current)
	sel.OnDone = func(item *tui.SelectItem) {
		a.closeModal()
		if item == nil {
			a.screen.RequestRender()
			return
		}
		a.setModel(item.Value)
	}
	a.openModal(sel)
}

func (a *App) setModel(id string) {
	sessionID := a.sessionID
	// Remember the pick immediately: the next /new may arrive before the
	// worker below finishes, so the console-state file must already say it.
	a.rememberModel(id)
	// A worker: the change is written to session.json, and JoinWorkers lets
	// that write finish before the process exits.
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		if _, err := a.mgr.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
			SessionID: sessionID, ConfigID: "model", Value: id,
		}); err != nil {
			_ = a.Sender().SendSessionUpdate(sessionID, statusErr{msg: "model: " + err.Error()})
			return
		}
		// The new model may belong to another provider: the footer line
		// follows it without waiting for the next turn. The backend answers
		// from its cache when warm, so this costs no request most of the time.
		if provider := usageProviderOf(id); provider != "" {
			ctx, cancel := context.WithTimeout(a.workCtx, 30*time.Second)
			defer cancel()
			if u, err := a.mgr.ProviderUsageForSession(ctx, sessionID, provider, false); err == nil && u != nil {
				_ = a.Sender().SendSessionUpdate(sessionID, *u)
			}
		}
	}()
}

// statusErr is an internal update rendered as an error status line. Errors
// from an abandoned session are dropped unless always is set (session-switch
// failures must surface even though the ids no longer match).
type statusErr struct {
	msg    string
	always bool
}

func (a *App) cycleModel(dir int) {
	ids := a.modelIDs()
	if len(ids) == 0 {
		return
	}
	cur := 0
	for i, id := range ids {
		if id == a.modelID {
			cur = i
			break
		}
	}
	next := (cur + dir + len(ids)) % len(ids)
	a.setModel(ids[next])
}

func (a *App) cycleReasoning() {
	if a.busyWithLocalShell() {
		return
	}
	levels := a.reasoningLevels()
	if len(levels) == 0 {
		return
	}
	current := a.currentReasoning()
	cur := -1
	for i, l := range levels {
		if l == current {
			cur = i
			break
		}
	}
	next := levels[(cur+1+len(levels))%len(levels)]
	a.setReasoning(next)
}

func (a *App) reasoningOption() *acp.ConfigOption {
	for i := range a.configOpts {
		if a.configOpts[i].ID == "reasoning" {
			return &a.configOpts[i]
		}
	}
	return nil
}

func (a *App) reasoningLevels() []string {
	if opt := a.reasoningOption(); opt != nil {
		levels := make([]string, 0, len(opt.Options))
		for _, option := range opt.Options {
			levels = append(levels, option.Value)
		}
		return levels
	}
	// A server can disable the picker for a model the local config also names.
	if a.serviceBacked() {
		return nil
	}
	if entry := a.config().FindModelEntry(a.modelID); entry != nil {
		return a.config().ReasoningLevelsFor(entry)
	}
	return nil
}

func (a *App) currentReasoning() string {
	if st := a.mgr.SessionByID(a.sessionID); st != nil {
		return st.EffectiveReasoning(a.config())
	}
	if opt := a.reasoningOption(); opt != nil {
		return opt.CurrentValue
	}
	return a.reasoning
}

// toolsetOption is the session's toolset option: read from the manager while
// the session is in this process, so a preset added to the configuration is
// there at once, else the one adopted from the server. Nil while there is no
// preset to pick.
func (a *App) toolsetOption() *acp.ConfigOption {
	if st := a.mgr.SessionByID(a.sessionID); st != nil {
		if opt, ok := session.ToolsetOption(a.config(), st); ok {
			return &opt
		}
		return nil
	}
	for i := range a.configOpts {
		if a.configOpts[i].ID == "toolset" {
			return &a.configOpts[i]
		}
	}
	return nil
}

// openToolsetSelector is the /toolset picker: the presets of the
// configuration and default, which offers every tool of the mode.
func (a *App) openToolsetSelector() {
	if a.busyWithLocalShell() {
		return
	}
	opt := a.toolsetOption()
	if opt == nil {
		a.appendStatus(roleDim, "No toolsets are configured: add one under toolsets in config.yaml")
		return
	}
	a.openConfigSelector("Select toolset", opt, func(value string) {
		a.applySettings(session.SettingsChange{Toolset: &value})
	})
}

func (a *App) openReasoningSelector() {
	if a.busyWithLocalShell() {
		return
	}
	levels := a.reasoningLevels()
	if len(levels) == 0 {
		a.appendStatus(roleDim, "No reasoning levels are available for this model")
		return
	}
	items := make([]tui.SelectItem, 0, len(levels))
	current := a.currentReasoning()
	selected := 0
	for i, level := range levels {
		items = append(items, tui.SelectItem{Value: level, Label: tui.SanitizeText(config.ReasoningLabel(level))})
		if level == current {
			selected = i
		}
	}
	a.openValueSelector("Select reasoning", items, selected, a.setReasoning)
}

func (a *App) setReasoning(level string) {
	if a.busyWithLocalShell() {
		return
	}
	sessionID := a.sessionID
	levels := append([]string(nil), a.reasoningLevels()...)
	a.reasoningMu.Lock()
	previous := a.reasoningTail
	done := make(chan struct{})
	a.reasoningTail = done
	a.reasoningMu.Unlock()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		if previous != nil {
			<-previous
		}
		defer close(done)
		if _, err := a.mgr.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
			SessionID: sessionID, ConfigID: "reasoning", Value: level,
		}); err != nil {
			message := "reasoning: " + err.Error()
			if len(levels) > 0 {
				message += "; Valid levels: " + strings.Join(levels, ", ")
			}
			_ = a.Sender().SendSessionUpdate(sessionID, statusErr{msg: message})
		}
	}()
}

func (a *App) toggleExpanded() {
	a.expanded = !a.expanded
	a.header.SetExpanded(a.expanded)
	if tb, ok := a.toolBoxes[a.lastToolID]; ok {
		tb.SetExpanded(a.expanded)
	}
	if a.lastShell != nil {
		a.lastShell.SetExpanded(a.expanded)
	}
}

func (a *App) toggleThinking() {
	a.hideThink = !a.hideThink
	// The toggle is global: every rendered assistant/memory block follows.
	for _, child := range a.chat.Children() {
		if msg, ok := child.(*assistantMessage); ok {
			msg.SetHideThinking(a.hideThink)
		}
	}
}

// loadToolResult reads the persisted full tool output for expand. Locally
// this is a disk read; remotely the fetch runs on a worker goroutine (the
// REST call can take seconds) and the box re-expands when the result lands.
func (a *App) loadToolResult(toolCallID string) (string, bool) {
	if full, ok := a.toolFullCache[toolCallID]; ok {
		return full, true
	}
	if !a.serviceBacked() {
		return a.mgr.ToolCallResult(a.sessionID, toolCallID)
	}
	if a.toolFullPending[toolCallID] {
		return "", false
	}
	a.toolFullPending[toolCallID] = true
	sessionID := a.sessionID
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		full, ok := a.mgr.ToolCallResult(sessionID, toolCallID)
		select {
		case a.updatesCh <- updateMsg{sessionID: sessionID, update: toolFullLoaded{id: toolCallID, text: full, ok: ok}}:
		case <-a.closed:
		}
	}()
	return "", false
}

// toolFullLoaded delivers an asynchronously fetched full tool result.
type toolFullLoaded struct {
	id   string
	text string
	ok   bool
}

// pickSessionBlocking shows the resume picker before the UI loop starts.
func (a *App) pickSessionBlocking(ctx context.Context) error {
	cwd := a.config().Paths.CWD
	res, err := a.mgr.HandleSessionList(ctx, acp.SessionListParams{CWD: &cwd})
	if err != nil {
		return fmt.Errorf("session list: %w", err)
	}
	if len(res.Sessions) == 0 {
		newRes, err := a.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: a.config().Paths.CWD})
		if err != nil {
			return fmt.Errorf("session/new: %w", err)
		}
		modelErr := a.applyInitialModel(ctx, newRes)
		a.adoptSession(newRes.SessionID, newRes.Modes, newRes.ConfigOptions)
		a.reportInitialModelError(newRes.SessionID, modelErr)
		go a.mgr.HandleSessionReady(newRes.SessionID)
		return nil
	}
	items := make([]tui.SelectItem, 0, len(res.Sessions))
	for _, s := range res.Sessions {
		label := s.SessionID
		if s.Title != nil && *s.Title != "" {
			label = tui.SanitizeText(*s.Title)
		}
		desc := ""
		if s.UpdatedAt != nil {
			desc = *s.UpdatedAt
		}
		items = append(items, tui.SelectItem{Value: s.SessionID, Label: label, Description: desc})
	}
	sel := newSelectorModal(a.theme, "Resume Session", items, 10, a.screen.RequestRender)
	choice := make(chan *tui.SelectItem, 1)
	sel.OnDone = func(item *tui.SelectItem) { choice <- item }
	a.openModal(sel)
	a.screen.RenderNow()

	// Drive a minimal input loop until a choice lands.
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-a.inputCh:
			if event.paste {
				a.handlePaste(event.data)
			} else {
				a.dispatchInput(event.data)
			}
			a.screen.RenderNow()
		case item := <-choice:
			a.closeModal()
			if item == nil {
				newRes, err := a.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: a.config().Paths.CWD})
				if err != nil {
					return fmt.Errorf("session/new: %w", err)
				}
				modelErr := a.applyInitialModel(ctx, newRes)
				a.adoptSession(newRes.SessionID, newRes.Modes, newRes.ConfigOptions)
				a.reportInitialModelError(newRes.SessionID, modelErr)
				go a.mgr.HandleSessionReady(newRes.SessionID)
				return nil
			}
			return a.loadSession(ctx, item.Value)
		}
	}
}

// loadSession loads an existing session (worker goroutine drains updates in
// the background because replay is synchronous).
func (a *App) loadSession(ctx context.Context, id string) error {
	a.resetTranscript()
	a.panels.reset()
	a.sessionID = id
	type loadResult struct {
		err  error
		mode string
		opts []acp.ConfigOption
	}
	resCh := make(chan loadResult, 1)
	go func() {
		res, err := a.mgr.HandleSessionLoad(ctx, acp.SessionLoadParams{SessionID: id, CWD: a.config().Paths.CWD})
		mode := ""
		var opts []acp.ConfigOption
		if err == nil && res != nil {
			if res.Modes != nil {
				mode = res.Modes.CurrentModeID
			}
			opts = res.ConfigOptions
		}
		a.mgr.HandleSessionReady(id)
		resCh <- loadResult{err: err, mode: mode, opts: opts}
	}()
	// Drain replay updates while the load runs.
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg := <-a.updatesCh:
			a.applyLoopMessage(msg)
		case res := <-resCh:
			if res.err != nil {
				return fmt.Errorf("session load: %w", res.err)
			}
			if res.mode != "" {
				a.modeID = res.mode
			}
			if len(res.opts) > 0 {
				a.configOpts = res.opts
				for _, opt := range res.opts {
					if opt.ID == "model" {
						a.modelID = opt.CurrentValue
					}
				}
			}
			// Drain any remaining queued replay updates.
			for {
				select {
				case msg := <-a.updatesCh:
					a.applyLoopMessage(msg)
				default:
					a.refreshFooterModel()
					a.foot.SetSession("", a.modeID)
					return nil
				}
			}
		}
	}
}

// onEditorChange tints the editor borders while the buffer holds a `!!`
// command, so it is visible before enter that the text runs locally instead
// of reaching the model (pi's bash-mode border).
func (a *App) onEditorChange(string) {
	// Read the buffer the way submit will deliver it - trimmed, with paste
	// markers expanded - so the border promises exactly what enter will do:
	// "  !!rm -rf x" and a collapsed paste starting with !! both run.
	if _, ok := parseLocalCommand(a.editor.PendingText()); ok {
		a.editor.SetBorderColor(a.theme.FgFn(roleBashMode))
		return
	}
	a.editor.SetBorderColor(a.theme.FgFn(roleBorderMuted))
}

func (a *App) resetTranscript() {
	a.remoteTurnActive, a.remoteActivityRevision = false, 0
	a.queue.Reset()
	a.mcpReported = nil
	a.plan.SetEntries(nil)
	a.resetTranscriptRows()
	a.resetGoal()
	a.clearSuggestion()
}

func (a *App) resetTranscriptRows() {
	a.chat.Clear()
	a.queueChoiceLine = nil
	clear(a.messagePatchAssistants)
	clear(a.messagePatchRevisions)
	a.toolBoxes = map[string]*toolBox{}
	a.curShell, a.lastShell = nil, nil
	a.toolFullCache = map[string]string{}
	a.toolFullPending = map[string]bool{}
	a.curAssistant = nil
	a.lastToolID = ""
	a.foot.ResetTokens()
}

// newSession starts a fresh session (used by /new). Switches serialize: a
// second switch while one is in flight is refused, and a switch during a
// live turn waits for that turn to end before touching manager state.
func (a *App) newSession() {
	if a.switching || a.archiveStop != nil {
		a.appendStatus(roleWarning, "A session switch is already in progress")
		return
	}
	if a.shellActive {
		// The transcript reset would detach the running block and its output.
		a.appendStatus(roleWarning, "A local command is running (escape to stop it)")
		return
	}
	a.switching = true
	a.deferUntilTurnEnd(func() { a.startNewSessionWorker(a.sessionID) })
}

// deferUntilTurnEnd runs fn now when idle, or after the active turn's
// turnDone arrives (the turn is cancelled to make that prompt).
func (a *App) deferUntilTurnEnd(fn func()) {
	if !a.turnActive {
		fn()
		return
	}
	a.mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: a.turnSessionID})
	a.pendingSwitch = fn
}

func (a *App) startNewSessionWorker(old string) {
	a.resetTranscript()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		res, err := a.mgr.HandleSessionNew(a.workCtx, acp.SessionNewParams{CWD: a.config().Paths.CWD})
		if err != nil {
			_ = a.Sender().SendSessionUpdate(old, statusErr{msg: "new session: " + err.Error(), always: true})
			return
		}
		modelErr := a.applyInitialModel(a.workCtx, res)
		if old != "" && old != res.SessionID {
			a.mgr.ForgetLiveSession(old)
		}
		select {
		case a.updatesCh <- updateMsg{sessionID: res.SessionID, update: sessionSwitched{res: res}}:
		case <-a.closed:
		}
		// After sessionSwitched: the console still shows the old session
		// until the loop takes that message, and drops a status line sent
		// for another one.
		a.reportInitialModelError(res.SessionID, modelErr)
		a.mgr.HandleSessionReady(res.SessionID)
	}()
}

// sessionSwitched is an internal update completing /new.
type sessionSwitched struct{ res *acp.SessionNewResult }

// slashCatalog merges server-advertised commands with client-side ones.
func (a *App) slashCatalog() []tui.AutocompleteItem {
	var items []tui.AutocompleteItem
	items = append(items,
		tui.AutocompleteItem{Value: "extensions", Label: "extensions", Description: "Manage extension panels"},
		tui.AutocompleteItem{Value: "resume", Label: "resume", Description: "Resume another session; /resume <id> opens it directly"},
		tui.AutocompleteItem{Value: "import", Label: "import", Description: "Import a session ZIP; -p <project or folder> restores it separately"},
		tui.AutocompleteItem{Value: "export", Label: "export", Description: "Export a session ZIP or a transcript"},
		tui.AutocompleteItem{Value: "new", Label: "new", Description: "Start a new session"},
		tui.AutocompleteItem{Value: "login", Label: "login", Description: "Pick a model provider and set it up; /login <name> goes straight to one"},
		tui.AutocompleteItem{Value: "theme", Label: "theme", Description: "Switch color theme"},
		tui.AutocompleteItem{Value: "hotkeys", Label: "hotkeys", Description: "Show keyboard shortcuts"},
		tui.AutocompleteItem{Value: "queue", Label: "queue", Description: "List, drop or clear the messages queued for the running turn"},
		tui.AutocompleteItem{Value: "usage", Label: "usage", Description: "Show the provider's account usage and limits"},
		tui.AutocompleteItem{Value: "update", Label: "update", Description: "Install a newer Coddy release; /update server updates an attached server"},
		tui.AutocompleteItem{Value: "tasks", Label: "tasks", Description: "List the session's background tasks, read their output, stop one"},
		tui.AutocompleteItem{Value: "mcp", Label: "mcp", Description: "Manage MCP servers, tools and workspace trust"},
		tui.AutocompleteItem{Value: "goal", Label: "goal", Description: "Show and manage the session goal; /goal <objective> sets one and starts work"},
		tui.AutocompleteItem{Value: "docs", Label: "docs", Description: "Search and read Coddy's built-in documentation (F1); /docs <words or page>"},
		tui.AutocompleteItem{Value: "exit", Label: "exit", Description: "Exit coddy"},
		tui.AutocompleteItem{Value: "quit", Label: "quit", Description: "Exit coddy"},
	)
	// The settings commands come from the manager's registry, like the
	// server's rows; a server row never shadows a console command.
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		seen[it.Value] = true
	}
	for _, c := range session.SettingsCommands() {
		// /toolset only while there is a preset to pick.
		if c.Setting == session.SettingToolset && a.toolsetOption() == nil {
			continue
		}
		if len(a.slashServer) == 0 && !seen[c.Name] {
			items = append(items, tui.AutocompleteItem{Value: c.Name, Label: c.Name, Description: c.Description})
			seen[c.Name] = true
		}
	}
	for _, it := range a.slashServer {
		if !seen[it.Value] {
			items = append(items, it)
			seen[it.Value] = true
		}
	}
	for _, f := range a.panels.frames {
		if f.Command != "" {
			name := f.Command
			if seen[name] {
				name = strings.Split(f.Key, "/")[0] + ":" + name
			}
			items = append(items, tui.AutocompleteItem{Value: name, Label: name, Description: f.Title})
			seen[name] = true
		}
	}
	return items
}

// refreshServerCommands converts an AvailableCommandsUpdate into catalog rows.
func (a *App) refreshServerCommands(cmds []acp.AvailableCommand) {
	var items []tui.AutocompleteItem
	for _, c := range cmds {
		name := tui.SanitizeText(strings.TrimPrefix(c.Name, "/"))
		items = append(items, tui.AutocompleteItem{Value: name, Label: name, Description: tui.SanitizeText(c.Description)})
	}
	a.slashServer = items
}

// pasteTarget is a modal that takes a pasted body. Implementing it is how a
// modal with a text field opts in: one that does not drops the paste, so a
// paste never leaks into the editor hidden behind the modal.
type pasteTarget interface{ InsertPaste(string) }

// handlePaste routes bracketed-paste bodies: the editor when no modal is
// open, the modal itself when it takes text, and nowhere otherwise.
func (a *App) handlePaste(body []byte) {
	if a.modal == nil {
		if a.panels.focus {
			if field := a.panelField(); field != nil {
				field.InsertPaste(string(body))
			}
			return
		}
		a.editor.InsertPaste(string(body))
		return
	}
	if target, ok := a.modal.(pasteTarget); ok {
		target.InsertPaste(string(body))
	}
}

// ExitHint names the finished session and the command that reopens it,
// printed after the terminal is restored (pi/opencode-style resume hint).
func (a *App) ExitHint() string {
	if a.sessionID == "" {
		return ""
	}
	// A local session that got no prompt was never written: there is nothing
	// to continue.
	if st := a.mgr.SessionByID(a.sessionID); !a.serviceBacked() && st != nil && st.BundleDeferred() {
		return ""
	}
	if a.remoteURL != "" {
		return fmt.Sprintf("session: %s\ncontinue: coddy --remote %s --session-id %s  (or: coddy --remote %s -c)",
			a.sessionID, a.remoteURL, a.sessionID, a.remoteURL)
	}
	return fmt.Sprintf("session: %s\ncontinue: coddy cli --session-id %s  (or: coddy -c)", a.sessionID, a.sessionID)
}

// StartContinue reopens the most recent session recorded for this folder
// (the -c/--continue flag).
func (a *App) StartContinue(ctx context.Context) error {
	id, err := latestBackendSessionID(ctx, a.mgr, a.config().Paths.CWD, false)
	if err != nil {
		return err
	}
	return a.Start(ctx, id, false)
}
