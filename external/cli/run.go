//go:build cli

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/external/scheduler"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/dryrun"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/logger"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// CommandDeps carries the cmd/coddy helpers the console surface needs.
type CommandDeps struct {
	// ConnectLocalRuntime returns ErrUnavailable only when standalone startup is safe.
	ConnectLocalRuntime func(context.Context, string) (*localipc.Client, error)

	EnsureHome func(home string) error
	OpenStore  func(flagValue string, cfg *config.Config) (*session.FileStore, error)
	// TestConfig runs the -t / --test-config check; nil falls back to
	// config.RunCheck on stdout.
	TestConfig func(cli config.CLIPaths) error
	// DryRun runs --dry-run (verbose when --test-config is given as well);
	// nil falls back to dryrun.RunConsole on stdout.
	DryRun func(cli config.CLIPaths, verbose bool, remoteArg, remoteToken string, customize func(*config.Config) error) error
	// OnInteractiveStart runs after validation, only for the interactive console.
	OnInteractiveStart func()
	// Stdin, Stdout and Stderr are the streams of a one-shot run; nil means
	// the process's own. The interactive console always uses the terminal.
	Stdin  *os.File
	Stdout io.Writer
	Stderr io.Writer
}

func (d CommandDeps) stdio() (*os.File, io.Writer, io.Writer) {
	in, out, errOut := d.Stdin, d.Stdout, d.Stderr
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	return in, out, errOut
}

// Run parses flags, wires the manager, and drives the interactive console.
func Run(args []string, deps CommandDeps) error {
	fs := flag.NewFlagSet("cli", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfgPath := fs.String("config", "", "path to config.yaml (CODDY_CONFIG, else <home>/config.yaml)")
	homeDir := fs.String("home", "", "agent state directory (CODDY_HOME, default ~/.coddy)")
	cwdFlag := fs.String("cwd", "", "session working directory (CODDY_CWD, default process cwd)")
	sessionsRoot := fs.String("sessions-dir", "", "sessions root (empty uses config sessions.dir or ~/.coddy/sessions)")
	sessionID := fs.String("session-id", "", "reopen or create the session under this id")
	resume := fs.Bool("resume", false, "open the session picker before starting")
	var contFlag bool
	fs.BoolVar(&contFlag, "continue", false, "continue the most recent session in this folder (a one-shot run continues the previous one-shot run as well)")
	fs.BoolVar(&contFlag, "c", false, "shorthand for --continue")
	ephemeral := fs.Bool("ephemeral", false, "one-shot runs only: delete the run's session when the run ends, however it ends (it is stored while it runs; a crash can leave it behind, hidden like every one-shot run)")
	prompt := newPromptRequest()
	prompt.register(fs)
	modelFlag := fs.String("model", "", "select a configured model id (provider/model)")
	modeFlag := fs.String("mode", "", "start in this mode: agent|plan|ask")
	permMode := fs.String("permission-mode", "", "permission mode: ask|accept_edits|bypass")
	remoteFlag := fs.String("remote", "", "connect to a remote coddy serve server (configured remote name, host:port, or http(s) URL)")
	remoteToken := fs.String("remote-token", "", "bearer token for --remote (default from CODDY_REMOTE_TOKEN)")
	workspaceGroup := fs.Bool("workspace-group", false, "use the saved workspace group for new local sessions")
	themeFlag := fs.String("theme", "auto", "color theme: dark|light|auto")
	plainFlag := fs.Bool("plain", false, "deterministic rendering for tests: no terminal queries or protocol negotiation")
	logLevel := fs.String("log-level", "", "log level: a bare level (debug|info|warn|error), or a comma-separated spec with per-component overrides such as info,gateway.telegram=debug (default from config)")
	logFile := fs.String("log-file", "", "log file path (default <home>/logs/cli.log)")
	schedulerEnabled := fs.Bool("scheduler", false, "run the cron scheduler in this process; overrides scheduler.enable (build with -tags scheduler)")
	skillsAutoDiscovery := fs.Bool(config.SkillsAutoDiscoveryFlagName, true, "model-driven skill auto-discovery (load_skill tool); pass =false to disable and override config")
	projectTrust := fs.String(config.ProjectTrustFlagName, config.ProjectTrustAsk, config.ProjectTrustFlagUsage)
	testConfig := config.AddCheckFlag(fs)
	dryRun := dryrun.AddFlag(fs)
	fs.Usage = func() {
		_, _ = fmt.Fprintf(fs.Output(), "Usage of cli (interactive console, also the default for bare %s on a terminal):\n", os.Args[0])
		fs.PrintDefaults()
	}
	if err := fs.Parse(expandBarePrompt(fs, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	// flag.Parse stops at the first argument that is not a flag and leaves
	// the rest: `coddy -p fix the bug` would send "fix" alone. The interactive
	// console keeps ignoring them, as it always has.
	if rest := fs.Args(); len(rest) > 0 && prompt.printMode() {
		return fmt.Errorf("unexpected argument %q: quote the whole prompt (-p \"...\"), or pass it with -i or on stdin", rest[0])
	}
	// --ephemeral deletes the session a one-shot run creates: there is none
	// to delete in the interactive console, and a continued or named session
	// is not the run's own to remove.
	if *ephemeral {
		switch {
		case !prompt.printMode():
			return errors.New("--ephemeral works with a one-shot run (-p, -i or a pipe), not with the interactive console")
		case contFlag:
			return errors.New("--ephemeral and --continue are mutually exclusive: a continued session is not the run's own to delete")
		case strings.TrimSpace(*sessionID) != "":
			return errors.New("--ephemeral and --session-id are mutually exclusive: a named session is not the run's own to delete")
		}
	}
	stdin, stdout, stderr := deps.stdio()

	cli := config.CLIPaths{
		Home:   strings.TrimSpace(*homeDir),
		CWD:    strings.TrimSpace(*cwdFlag),
		Config: strings.TrimSpace(*cfgPath),
	}
	// A config check needs neither a terminal nor a session: it reports on
	// the file and leaves. cmd/coddy supplies the runner so the report reads
	// the same as from acp and serve.
	if *testConfig && !*dryRun {
		if deps.TestConfig != nil {
			return deps.TestConfig(cli)
		}
		return config.RunCheck(os.Stdout, cli)
	}
	// applyProcessOverrides re-applies the flags the console was started with:
	// to the configuration it loads, to the one --dry-run probes and to every
	// one the agent's config_commit / config_rollback reloads, so a reload does
	// not drop a decision only the command line carries (issue #441).
	applyProcessOverrides := func(c *config.Config) error {
		if *schedulerEnabled {
			c.Scheduler.Enabled = true
		}
		config.ApplySkillsAutoDiscoveryFlag(fs, c, skillsAutoDiscovery)
		return config.ApplyProjectTrustFlag(fs, c, projectTrust)
	}
	if *dryRun {
		if deps.DryRun != nil {
			return deps.DryRun(cli, *testConfig, *remoteFlag, *remoteToken, applyProcessOverrides)
		}
		return dryrun.RunConsole(os.Stdout, dryrun.SurfaceConsole, cli, *testConfig, *remoteFlag, *remoteToken, applyProcessOverrides)
	}

	// One-shot print mode needs no terminal at all; only the interactive
	// console insists on a tty.
	printMode := prompt.printMode()
	if !printMode && !IsInteractiveTerminal() {
		return errors.New(`the interactive console needs a terminal on stdin and stdout; run one prompt with -p "...", with -i FILE, or piped: ... | coddy -p`)
	}
	var input printInput
	if printMode {
		if *resume {
			return errors.New("--resume needs the interactive picker; use --continue or --session-id with --prompt")
		}
		// The prompt is read before anything else starts: input that cannot
		// be sent stops the run before a config, a session or a request, and
		// a read that blocks on a pipe still ends on the first ctrl+c.
		var err error
		input, err = readPrintInput(prompt, printInputEnv{Stdin: stdin, Notices: stderr})
		if err != nil {
			return err
		}
	}

	paths, err := config.Resolve(cli)
	if err != nil {
		return err
	}
	if deps.EnsureHome != nil {
		if err := deps.EnsureHome(paths.Home); err != nil {
			return err
		}
	}
	cfg, err := config.LoadFromCLI(cli)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	// Hand over the standard skill delivery before the session catalogue is
	// built. Best effort: a home that cannot be written still gets the copies
	// the binary carries (skills.Bundled).
	_, _ = skills.SeedDelivery(cfg)
	if err := applyProcessOverrides(cfg); err != nil {
		return err
	}

	ropts, err := remote.Resolve(cfg, *remoteFlag, *remoteToken)
	if err != nil {
		return err
	}
	if *workspaceGroup && ropts != nil {
		return errors.New("--workspace-group requires a local console, not --remote")
	}

	log, logCloser, err := isolatedLogger(cfg, paths.Home, *logLevel, *logFile)
	if err != nil {
		return err
	}
	defer func() { _ = logCloser.Close() }()
	if !printMode && !*plainFlag && deps.OnInteractiveStart != nil {
		deps.OnInteractiveStart()
	}
	log.Info("starting interactive console", "version", version.Get())

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// The first interrupt cancels the context so the startup can unwind
	// through every step that watches it. The second must not be swallowed
	// while a step that does not (a directory walk, a server that never
	// answers) is still running: once the context is done the handler is
	// unregistered, and the next ctrl+c ends the process the default way.
	context.AfterFunc(ctx, cancel)

	// Flag conflicts shared by both modes.
	if *resume && strings.TrimSpace(*sessionID) != "" {
		return errors.New("--resume and --session-id are mutually exclusive")
	}
	if contFlag && strings.TrimSpace(*sessionID) != "" {
		return errors.New("--continue and --session-id are mutually exclusive")
	}
	if contFlag && *resume {
		return errors.New("--continue and --resume are mutually exclusive")
	}
	opts := startupOptions{
		model:    strings.TrimSpace(*modelFlag),
		mode:     strings.TrimSpace(*modeFlag),
		permMode: strings.TrimSpace(*permMode),
	}

	localClient, err := selectLocalRuntime(ctx, paths.Home, printMode, ropts, fs, deps.ConnectLocalRuntime)
	if err != nil {
		return err
	}
	var store *session.FileStore
	if localClient == nil {
		store, err = deps.OpenStore(*sessionsRoot, cfg)
		if err != nil {
			return err
		}
	}

	if printMode {
		popts := PrintOptions{
			Prompt:       input.Prompt,
			Stdin:        input.Stdin,
			Out:          stdout,
			ErrOut:       stderr,
			SessionID:    strings.TrimSpace(*sessionID),
			ContinueLast: contFlag,
			Model:        opts.model,
			Mode:         opts.mode,
			PermMode:     opts.permMode,
			Config:       cfg,
			Ephemeral:    *ephemeral,
		}
		if ropts != nil {
			ropts.Log = log
			warnInsecureRemote(ropts, stderr)
			h, herr := remote.NewHandler(*ropts)
			if herr != nil {
				return herr
			}
			h.SetServer(&printSender{mgr: h, cfg: cfg, out: stdout, errOut: stderr, remote: true})
			return PrintPrompt(ctx, h, popts)
		}
		lateSender := &lateBoundSender{}
		// The manager owns child sessions and reloads; it exists by the time
		// it invokes the runner, so the closure captures the variable before
		// assignment.
		var mgr *session.Manager
		runner := func(rctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
			return newTurnAgent(mgr, nil, st, snd, log).Run(rctx, prompt)
		}
		mgr = session.NewManager(cfg, lateSender, runner, log, cfg.Paths.CWD, store)
		mgr.UseSavedWorkspaceGroup(*workspaceGroup)
		mgr.SetConfigAdjuster(applyProcessOverrides)
		mgr.SetGoalVerifier(agent.NewGoalVerifier(mgr, log))
		lateSender.inner = &printSender{mgr: mgr, cfg: cfg, out: stdout, errOut: stderr}
		llm.SetACPLogger(log)
		defer llm.StopACPAgents()
		startScheduler(ctx, cfg, mgr, log)
		defer mgr.CloseMCP()
		return PrintPrompt(ctx, mgr, popts)
	}

	term := tui.NewProcessTerminal()
	term.SetPlain(*plainFlag)

	var app *App
	if localClient != nil {
		ropts = localRuntimeOptions(localClient, paths.CWD, log)
	} else if ropts != nil {
		ropts.Log = log
		warnInsecureRemote(ropts, os.Stderr)
	}
	if ropts != nil {
		app, err = buildRemoteApp(cfg, ropts, log, term, resolveThemeName(*themeFlag, *plainFlag), *plainFlag)
		if err != nil {
			return err
		}
	} else {
		app = buildApp(cfg, store, log, term, resolveThemeName(*themeFlag, *plainFlag), *plainFlag, applyProcessOverrides)
		app.mgr.(*session.Manager).UseSavedWorkspaceGroup(*workspaceGroup)
	}
	// StartEvents runs before session startup, which may fail before raw mode.
	var closeBackend func()
	if c, ok := app.mgr.(interface{ Close() }); ok {
		closeBackend = sync.OnceFunc(c.Close)
		defer closeBackend()
	}
	// The global MCP servers start with a local manager: they stop with the
	// console on every way out, a startup that fails before the terminal is
	// taken included.
	if c, ok := app.mgr.(interface{ CloseMCP() }); ok {
		defer c.CloseMCP()
	}
	// The agents of acp providers stop the same way.
	llm.SetACPLogger(log)
	defer llm.StopACPAgents()
	llmWarmupNotices(log, cfg)

	// Startup that can fail happens before raw mode. With --resume no session
	// is created here: the picker inside the interactive loop decides first
	// and the startup options apply to whichever session it picks.
	if !*resume {
		var startErr error
		if contFlag {
			startErr = app.StartContinue(ctx)
		} else {
			overridePinnedCWD := cli.CWD != "" || strings.TrimSpace(os.Getenv(config.EnvCODDYCWD)) != "" || *workspaceGroup
			startErr = app.start(ctx, strings.TrimSpace(*sessionID), false, overridePinnedCWD)
		}
		if startErr != nil {
			return startErr
		}
		if err := app.ApplyStartupOptions(ctx, opts.model, opts.mode, opts.permMode); err != nil {
			return err
		}
	}

	if err := runInteractive(ctx, app, term, *resume, opts, closeBackend); err != nil {
		return err
	}
	// The resume hint prints after the terminal is fully restored, so it
	// lands in normal scrollback under the finished transcript.
	if hint := app.ExitHint(); hint != "" {
		fmt.Println(hint)
	}
	return nil
}

// buildApp wires the manager triple (store -> manager -> app) with the app's
// sender registered as the manager's server sender, so replay, mode, config,
// and slash-catalog updates reach the console. The runner only executes
// inside manager prompt handling, so mgr and app are set by the time it runs.
// adjust re-applies the console's flags to every configuration the manager
// reloads; nil when there are none.
func buildApp(cfg *config.Config, store *session.FileStore, log *slog.Logger, term appTerminal, themeName string, plain bool, adjust func(*config.Config) error) *App {
	var app *App
	var mgr *session.Manager
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
		return newTurnAgent(mgr, app, st, snd, log).Run(ctx, prompt)
	}
	lateSender := &lateBoundSender{}
	mgr = session.NewManager(cfg, lateSender, runner, log, cfg.Paths.CWD, store)
	mgr.SetConfigAdjuster(adjust)
	mgr.SetGoalVerifier(agent.NewGoalVerifier(mgr, log))
	wireLocalManager(mgr)
	app = newApp(cfg, mgr, log, term, themeName, plain)
	app.updates = newConsoleUpdateService(cfg.Paths.Home)
	app.installConfig = mgr.InstallConfig
	lateSender.inner = app.Sender()
	// A task the model started with notify_on_finish begins its own turn in
	// this console when it ends. A console attached to a remote server does
	// not attach one (buildRemoteApp): the server's pool runs its tasks and
	// the server wakes the agent.
	app.attachBackgroundWaker(bgtask.Default())
	startScheduler(context.Background(), cfg, mgr, log)
	return app
}

// startScheduler runs the cron daemon in this console process when the
// configuration (or --scheduler) asks for it. A scheduled run is a child of
// its job session through the manager, which is why it starts only once the
// manager exists; a binary built without the scheduler tag does nothing here.
func startScheduler(ctx context.Context, cfg *config.Config, mgr *session.Manager, log *slog.Logger) {
	if cfg == nil || mgr == nil || !cfg.SchedulerEffectiveEnabled() {
		return
	}
	scheduler.Start(ctx, scheduler.Options{
		Cfg: mgr.Cfg, Log: log, ProcessCWD: cfg.Paths.CWD, Mgr: mgr, Pool: bgtask.Default(),
	})
}

// newTurnAgent builds the ReAct agent for one local console turn on the
// manager's live configuration and wires the staged config flow to the
// manager's runtime reload, as cmd/coddy does for ACP and external/httpserver
// for HTTP. Without the reloader the agent hides config_set through
// config_rollback and the model can only read Coddy's configuration. After a
// successful reload the app (nil in print mode) adopts the new config so its
// model catalog, footer, and header follow the file.
func newTurnAgent(mgr *session.Manager, app *App, st *session.State, snd acp.UpdateSender, log *slog.Logger) *agent.Agent {
	loop := agent.NewAgent(mgr.Cfg(), st, snd, log)
	loop.SetWorkspaceSwitcher(func(ctx context.Context, dir string) error {
		return mgr.SetSessionWorkspaceDuringTurn(ctx, st, dir)
	})
	// The manager owns child sessions, so a turn on this surface can spawn
	// subagents like every other surface.
	loop.SetSubagentRuntime(mgr)
	// A background subagent outlives this turn; while the console is open it
	// asks through the same modal. One-shot print mode exits with its turn and
	// has no console, so its detached children are refused with a reason.
	if app != nil {
		loop.SetDetachedPermissionBroker(app)
	}
	loop.SetConfigReloader(func(ctx context.Context) (*config.Config, []string, error) {
		next, warnings, err := mgr.ReloadConfigForSession(ctx, st)
		if err == nil && app != nil {
			app.replaceConfig(next, st)
		}
		return next, warnings, err
	})
	return loop
}

// warnInsecureRemote flags a bearer token about to travel over plain http to
// another machine. The connection still proceeds: LAN use is the main remote
// scenario, but the operator should know the token is readable on the wire.
func warnInsecureRemote(ropts *remote.Options, w io.Writer) {
	if ropts == nil || !ropts.Insecure || ropts.Token == "" {
		return
	}
	_, _ = fmt.Fprintf(w, "warning: sending the bearer token over plain http to %s; prefer https or a trusted network\n", ropts.BaseURL)
}

// buildRemoteApp wires the console against a remote coddy serve server: the
// remote handler replaces the manager and streams ACP updates back through
// the app's sender.
func buildRemoteApp(cfg *config.Config, ropts *remote.Options, log *slog.Logger, term appTerminal, themeName string, plain bool) (*App, error) {
	h, err := remote.NewHandler(*ropts)
	if err != nil {
		return nil, err
	}
	app := newApp(cfg, h, log, term, themeName, plain)
	app.updates = newConsoleUpdateService(cfg.Paths.Home)
	app.serverUpdates = h
	if mode, err := h.QueueModePreference(); err == nil && session.ValidQueueMode(mode) {
		app.queuePreference = mode
	}
	if ropts.LocalCWD != "" {
		app.attachedLocal = true
	} else {
		app.remoteURL = h.BaseURL()
	}
	h.SetServer(app.Sender())
	// A session on the server is shared: this is how the console hears that
	// someone queued a follow-up onto the turn it is watching from a browser.
	// The subscription holds a request open, and the run loop's Close hook
	// (below) is what ends it.
	h.StartEvents()
	return app, nil
}

// wireLocalManager sets what the interactive console asks of a manager it
// owns: the configured MCP servers connect in the background, so the first
// frame is drawn while they come up and a prompt sent before they answer
// waits for its tool list on the status line (mcp_status.go). The servers of
// the global configuration start with the console and stay up for all its
// sessions, so /new and /resume reuse them instead of starting them again.
func wireLocalManager(mgr *session.Manager) {
	mgr.SetBackgroundMCPConnect(true)
	// A session is written with its first prompt: a console started and
	// closed without one leaves no folder in History (issue #357).
	mgr.SetDeferNewSessionBundle(true)
	mgr.StartGlobalMCPServers()
}

// lateBoundSender lets the manager be constructed before the app exists.
type lateBoundSender struct{ inner acp.UpdateSender }

// SendControlUpdate forwards a backend-local control notification to the
// console once it exists; the manager's background MCP connect reports
// through it.
func (l *lateBoundSender) SendControlUpdate(sessionID string, update any) error {
	if controls, ok := l.inner.(interface {
		SendControlUpdate(sessionID string, update any) error
	}); ok {
		return controls.SendControlUpdate(sessionID, update)
	}
	return nil
}

func (l *lateBoundSender) SendSessionUpdate(sessionID string, update interface{}) error {
	if l.inner == nil {
		return nil
	}
	return l.inner.SendSessionUpdate(sessionID, update)
}

func (l *lateBoundSender) RequestPermission(ctx context.Context, params acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	if l.inner == nil {
		return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject"}, nil
	}
	return l.inner.RequestPermission(ctx, params)
}

func (l *lateBoundSender) RequestQuestion(ctx context.Context, params acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	if l.inner == nil {
		return &acp.QuestionResult{}, nil
	}
	return l.inner.RequestQuestion(ctx, params)
}

// llmWarmupNotices logs provider auth notices without touching the terminal.
func llmWarmupNotices(log *slog.Logger, cfg *config.Config) {
	_ = log
	_ = cfg
}

// startupOptions carries --model/--mode/--permission-mode into the resume path.
type startupOptions struct {
	model    string
	mode     string
	permMode string
}

// runInteractive owns the raw-mode lifecycle: every exit path restores the
// terminal (normal quit, error, panic, signal).
func runInteractive(ctx context.Context, app *App, term *tui.ProcessTerminal, resume bool, opts startupOptions, closeBackend func()) (err error) {
	buf := tui.NewStdinBuffer(tui.EscTimeout())
	buf.Emit = app.OnTerminalInput
	buf.EmitPaste = app.OnTerminalPaste

	if startErr := term.Start(func(data []byte) { buf.Feed(data) }, app.OnTerminalResize); startErr != nil {
		return fmt.Errorf("terminal: %w", startErr)
	}
	term.HideCursor()

	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if app.turnActive && app.sessionID != "" {
			app.mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: app.sessionID})
			// A remote cancel is a network request; give it a moment to reach
			// the server before the process disappears.
			if w, ok := app.mgr.(interface{ WaitCancels(time.Duration) }); ok {
				w.WaitCancels(5 * time.Second)
			}
		}
		if closeBackend != nil {
			// A remote backend refuses further usage pulls and drops the ones
			// in flight: nothing may fire into the closed console.
			closeBackend()
		}
		app.Close()
		app.JoinWorkers(3 * time.Second)
		app.stopSpinner()
		app.screen.FinishInline()
		app.screen.Stop()
		term.Stop()
		// The MCP servers of a local manager stop with the console, once the
		// terminal is back: their exit may take a moment.
		if c, ok := app.mgr.(interface{ CloseMCP() }); ok {
			c.CloseMCP()
		}
		llm.StopACPAgents()
	}
	defer func() {
		if r := recover(); r != nil {
			restore()
			panic(r)
		}
		restore()
	}()

	if resume {
		if err := app.Start(ctx, "", true); err != nil {
			return err
		}
		if err := app.ApplyStartupOptions(ctx, opts.model, opts.mode, opts.permMode); err != nil {
			return err
		}
		app.populateHeader()
	}

	runErr := app.Run(ctx)
	return runErr
}

// isolatedLogger forces log output away from the terminal: exactly one file
// sink, never stdout/stderr, regardless of YAML configuration.
func isolatedLogger(cfg *config.Config, home, level, file string) (*slog.Logger, io.Closer, error) {
	path := strings.TrimSpace(file)
	if path == "" {
		path = filepath.Join(home, "logs", "cli.log")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, fmt.Errorf("log dir: %w", err)
	}
	cfg.Logger.ApplyOverrides(config.LoggerCLIOverrides{
		Level:  strings.TrimSpace(level),
		Output: "file",
		File:   path,
	})
	cfg.Logger.Outputs = []string{"file"}
	cfg.Logger.File = path
	log, closer, err := logger.New(cfg.Logger)
	if err != nil {
		return nil, nil, fmt.Errorf("log: %w", err)
	}
	return log, closer, nil
}

// resolveThemeName picks the concrete theme for auto mode. The full OSC 11
// probe is layered on later; the deterministic fallback is COLORFGBG then
// dark (plain mode always resolves immediately).
func resolveThemeName(flagValue string, plain bool) string {
	switch flagValue {
	case "dark", "light":
		return flagValue
	}
	if v := os.Getenv("COLORFGBG"); v != "" {
		parts := strings.Split(v, ";")
		if len(parts) >= 2 {
			bg := parts[len(parts)-1]
			if bg == "7" || bg == "15" {
				return "light"
			}
		}
	}
	_ = plain
	return "dark"
}

// IsInteractiveTerminal reports whether stdin and stdout are both terminals.
func IsInteractiveTerminal() bool { return tui.IsTerminal() }

var _ = logger.New
