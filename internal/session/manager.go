package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/docs"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/logger"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/statistics"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// AgentRunner is a function that runs the ReAct loop for a prompt turn.
// It is provided at Manager construction time to avoid circular imports.
// sender is used for session updates and permission prompts (ACP server or HTTP bridge).
// The runner uses State.HTTPModelTurnRecorder to record dispatch of a main model request.
type AgentRunner func(ctx context.Context, state *State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error)

// Manager handles all active sessions and implements acp.Handler.
type Manager struct {
	schedulerReports sync.Map // per-channel callbacks for completed runs
	cfgAt            atomic.Pointer[config.Config]
	server           acp.UpdateSender
	skillsLoad       *skills.Loader
	runner           AgentRunner
	// goalJudge and goalVerifier check a goal turn's result
	// (supervisor.go); nil judge means the model-based default.
	goalJudge    GoalJudge
	goalVerifier GoalVerifier
	// goalChainStart runs the first turn of a session a goal chain opened,
	// nil where nothing can (goal_chain.go); goalChainRetry is the schedule
	// of its retries while that session's turn lock is held.
	goalChainStart GoalChainStarter
	goalChainRetry goalChainRetry
	log            *slog.Logger
	// defaultCWD is used when session/new passes an empty cwd (from CLI default or os.Getwd).
	defaultCWD    string
	store         *FileStore
	consoleFiling consoleFilingWorkers

	// mentionSessions keeps the session listing "@session:" completion reads
	// (mention_search.go).
	mentionSessions mentionSessionCache

	// preferredNewSessionID, when non-empty before session/new is handled, selects the id for the next new session (--session-id).
	preferredNewSessionID string
	// nextSessionOrigin, when non-empty before session/new is handled, is the
	// origin the next session/new stamps on the session it creates (one-shot
	// print mode marks its runs "print"); a session/new that reopens a stored
	// bundle spends it without applying it.
	nextSessionOrigin string

	sessions     map[string]*State
	mu           sync.RWMutex
	desktops     desktopLifecycle
	peerMail     map[*State][]queuedPeerMessage
	peerDelivery map[string]chan struct{}

	// backgroundMCP moves the configured MCP dial of the sessions the manager
	// opens, new or restored, to a worker the state owns
	// (SetBackgroundMCPConnect); only the console sets it.
	backgroundMCP atomic.Bool
	// backgroundNewMCP does the same for new sessions only
	// (SetNewSessionsBackgroundMCP); coddy serve sets it.
	backgroundNewMCP atomic.Bool
	// deferNewBundle leaves a new session's bundle off the disk until its
	// first prompt (SetDeferNewSessionBundle); the console sets it.
	deferNewBundle atomic.Bool
	useSavedGroup  atomic.Bool
	// mcpConnectTimeout overrides defaultMCPConnectTimeout; tests shorten it.
	mcpConnectTimeout time.Duration
	// mcpPool shares the configured MCP servers between the sessions of the
	// manager (mcp_pool.go): one connection per global server, one per
	// workspace for a project server, each session holding a lease.
	mcpPool *mcp.Pool
	// keepGlobalMCP says the global servers start with the manager and stay
	// up for its life (StartGlobalMCPServers).
	keepGlobalMCP atomic.Bool
	// mcpTrust is the mcp.project_trust the live sessions' configured servers
	// were last reconciled under. A configuration replacement compares the
	// new policy with it rather than with the previous object, which a
	// management surface may already have changed in place
	// (mcp.SetProjectTrust mirrors the policy into the live configuration).
	mcpTrust atomic.Value
	// mcpDecls is what <home>/mcp.json declared when the live sessions were
	// last reconciled with it (ReloadMCPDeclarations): server name -> the
	// digest of its declaration and its switch.
	mcpDeclMu sync.Mutex
	mcpDecls  map[string]string
	// mcpWatchStop ends the watcher of <home>/mcp.json that
	// StartGlobalMCPServers starts; nil until then.
	mcpWatchMu   sync.Mutex
	mcpWatchStop context.CancelFunc

	// stubTurnLocks tracks held turn locks when flock is unavailable or SessionDir is empty.
	stubTurnLocks sync.Map // sessionID -> struct{}

	// activeTurns counts prompt turns in flight in THIS process, keyed by session id.
	// See turn_active.go for why it is a count rather than a set.
	activeTurnMu sync.Mutex
	activeTurns  map[string]int
	// turnStarted is when each of those sessions went from no turn to one. A
	// client that joins a turn late counts its clock from here.
	turnStarted map[string]time.Time
	// turnWakes is the wake of each of those turns that finished background
	// tasks started, for a client that joins it after TurnPhaseWoken went out.
	turnWakes map[string]*llm.BackgroundWake

	Attention TurnAttention

	// turnObservers receive the started/ended edges of activeTurns (see turn_events.go).
	turnObserverMu  sync.Mutex
	turnObservers   map[int]func(TurnEvent)
	turnObserverSeq int
	// promptSuggestionSide tracks the follow-up prompt suggestion calls in
	// flight and their last answers (prompt_suggestion.go): one call per
	// session at a time, one cached answer per conversation revision.
	promptSuggestionSide promptSuggestionSide
	// queueObservers fan every message queue change out to the surfaces that
	// have clients of their own (manager_queue.go).
	queueObserverMu  sync.Mutex
	queueObservers   map[int]func(acp.MessageQueueUpdate)
	queueObserverSeq int
	// settingsObs fans every change of a session's settings out the same way
	// (settings.go).
	settingsObs settingsObservers
	// goalObs fans every goal change out to the surfaces (goal.go).
	goalObs goalObservers

	// cfgObservers are told whenever the live configuration is replaced, from
	// whichever path replaced it (see config_observers.go).
	cfgObserverMu  sync.Mutex
	cfgObservers   map[int]func(*config.Config)
	cfgObserverSeq int
	// cfgReplaceMu holds one replacement from its store to its last observer,
	// so observers hear replacements in the order they were stored. Not every
	// writer takes the config file lock (config_commit, the file watcher), and
	// two overlapping replacements otherwise reached an observer newest first,
	// leaving it on the older configuration while the manager held the newer.
	cfgReplaceMu sync.Mutex
	// configAdjust reapplies process-owned flags and environment values to a
	// freshly loaded document before it becomes live. Set once at startup.
	configAdjust func(*config.Config) error

	// deleting marks sessions whose bundles are being removed by
	// DeleteSessionTree, so a turn racing the delete is refused instead of
	// recreating the bundle through its persist hook.
	// deleting counts the DeleteSessionTree calls currently covering a
	// session; the mark holds until the last of them finishes.
	deletingMu sync.Mutex
	deleting   map[string]int

	// usage is the provider usage cache and schedule (provider_usage.go).
	usage providerUsageState

	// windows caches the context windows provider listings report
	// (context_window.go).
	windows contextWindowState

	// kept holds the process-memory settings of the sessions no surface holds
	// live right now (settings_state.go): a surface that lets go of a session
	// - the console does on /new and /resume - must not take its permission
	// mode and its armed overrides with it, since those last as long as the
	// process (#362).
	keptMu sync.Mutex
	kept   map[string]processSettings

	// testHooks pause the manager at points a test needs to observe; every
	// field is nil outside tests (see export_test.go).
	testHooks struct {
		// afterSubagentPublish runs once a child state is in the live map and
		// before its bundle exists.
		afterSubagentPublish func(*State)
		// beforeSubagentPublish runs once a child state is built (for a
		// resumed child: its bundle read) and before it is published.
		beforeSubagentPublish func(*State)
		// beforeTurnAdmission runs at the start of beginTurn, after the
		// caller resolved its state and before anything is registered.
		beforeTurnAdmission func(sessionID string)
		// beforeTurnAdmissionRecheck runs after a turn installed its cancel
		// function and before it rechecks admission.
		beforeTurnAdmissionRecheck func(sessionID string)
		// afterTreeScan runs once DeleteSessionTree took its first snapshot
		// of the tree and before it marks anything.
		afterTreeScan func(rootID string)
		// afterGoalFiles runs once the risk gate has read the workspace for
		// a goal's turn, which it does without the state lock.
		afterGoalFiles func(sessionID string)
	}
}

// NewManager creates a session manager. defaultCWD is the fallback filesystem root when the
// ACP client omits cwd; may be empty if every session supplies a non-empty cwd.
// store may be nil to disable persistence.
func NewManager(cfg *config.Config, server acp.UpdateSender, runner AgentRunner, log *slog.Logger, defaultCWD string, store *FileStore) *Manager {
	skillsDirs := cfg.Skills.SearchDirs()
	m := &Manager{
		server:     server,
		runner:     runner,
		skillsLoad: skills.NewLoader(skillsDirs),
		// Tagged here rather than at every call site, so logger.levels can
		// name "session" whichever entrypoint built the manager.
		log:        logger.Component(log, logger.ComponentSession),
		defaultCWD: defaultCWD,
		store:      store,
		sessions:   make(map[string]*State),
	}
	m.mcpPool = mcp.NewPool(m.log)
	m.mcpPool.SetDialTimeout(defaultMCPConnectTimeout)
	m.mcpPool.SetStopDelay(cfg.MCP.EffectiveIdleTimeout())
	m.mcpPool.SetWanted(m.mcpServerWanted)
	m.mcpTrust.Store(cfg.MCP.ResolvedProjectTrust())
	m.mcpDecls = globalMCPDeclarations(cfg, m.log)
	cfg.CodexCatalog = &m.windows
	m.cfgAt.Store(cfg)
	return m
}

// Cfg returns the current configuration (same pointer as used by the session manager).
func (m *Manager) Cfg() *config.Config {
	return m.activeCfg()
}

// activeCfg returns the current process configuration (never nil after NewManager).
func (m *Manager) activeCfg() *config.Config {
	return m.cfgAt.Load()
}

// mcpReloadTimeout bounds the MCP handshakes triggered by a settings save so a
// hung server cannot block the request that replaced the configuration. The
// stdio subprocess itself outlives this context (see newStdioTransport).
const mcpReloadTimeout = 30 * time.Second

// ReplaceConfig swaps the live configuration, rebuilds the skills loader, and
// applies configured MCP server changes to sessions that are already active.
func (m *Manager) ReplaceConfig(next *config.Config) {
	if next == nil {
		return
	}
	previous, previousTrust := m.storeConfig(next)
	if previous != nil && toolsetsMoved(previous, next) {
		m.republishSessionSettings()
	}
	if previous != nil && !mcpTrustChanged(next, previousTrust) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpReloadTimeout)
	defer cancel()
	m.reloadConfiguredMCPServers(ctx)
}

// SetConfigAdjuster supplies the process overrides for configurations loaded
// inside this manager. Call it before serving requests or starting turns.
func (m *Manager) SetConfigAdjuster(adjust func(*config.Config) error) {
	m.configAdjust = adjust
}

// InstallConfig applies process overrides before publishing a configuration
// loaded by a settings save, MCP edit, or other in-process writer. A failed
// override leaves the previous configuration live so the writer can roll back.
func (m *Manager) InstallConfig(next *config.Config) error {
	if next == nil {
		return fmt.Errorf("configuration is unavailable")
	}
	if m.configAdjust != nil {
		if err := m.configAdjust(next); err != nil {
			return err
		}
	}
	m.ReplaceConfig(next)
	return nil
}

// toolsetsMoved reports whether a new configuration changes what a session's
// settings snapshot says of its toolset: the presets by name, or the one a
// model names.
func toolsetsMoved(previous, next *config.Config) bool {
	if strings.Join(previous.ToolsetNames(), "\x00") != strings.Join(next.ToolsetNames(), "\x00") {
		return true
	}
	of := func(cfg *config.Config) map[string]string {
		out := make(map[string]string, len(cfg.Models))
		for _, m := range cfg.Models {
			out[m.Model] = m.Toolset
		}
		return out
	}
	a, b := of(previous), of(next)
	if len(a) != len(b) {
		return true
	}
	for k, v := range a {
		if b[k] != v {
			return true
		}
	}
	return false
}

// republishSessionSettings publishes the settings snapshot of every live
// session that is not a subagent's run again, with the ACP config options an
// editor shows, so a surface showing one - a browser tab, a console, an
// editor - offers the toolsets a configuration reload brought, or stops
// offering the ones it took away, without waiting for the next change of the
// session.
func (m *Manager) republishSessionSettings() {
	m.mu.RLock()
	ids := make([]string, 0, len(m.sessions))
	states := make([]*State, 0, len(m.sessions))
	for id, st := range m.sessions {
		if st == nil || st.IsSubagentRun() {
			continue
		}
		ids = append(ids, id)
		states = append(states, st)
	}
	m.mu.RUnlock()
	for i, st := range states {
		m.PublishSessionSettings(ids[i], st, "", "config")
		if m.server != nil {
			m.sendConfigOptionUpdate(ids[i], st)
		}
	}
}

// mcpTrustChanged reports whether a new configuration changes which
// configured MCP servers the live sessions may run. config.yaml declares no
// server (they live in <home>/mcp.json and the project's .coddy/mcp.json,
// see ReloadMCPDeclarations), so what it can change is the trust policy that
// decides whether project servers run at all: previousTrust is the policy
// the sessions were reconciled under. A policy moved to deny must take the
// project servers away from the sessions holding them, not only from new
// ones.
func mcpTrustChanged(next *config.Config, previousTrust string) bool {
	return previousTrust != next.MCP.ResolvedProjectTrust()
}

// ReloadMCPDeclarations brings the live sessions in line with
// <home>/mcp.json after it changed on disk: an editor, another process, a
// file dropped in by a deployment. Only the servers whose declaration or
// switch moved are reconciled, each as RefreshMCPServer does it, so a
// stateful neighbour keeps its process; a server that left the file is
// closed in every session that ran it. A per-tool switch needs nothing here,
// since every turn rebuilds its tool filter from the file. The management
// surfaces reconcile the server they changed themselves, and a reload that
// follows their write finds the session already in line.
func (m *Manager) ReloadMCPDeclarations(ctx context.Context) {
	next, err := readGlobalMCPDeclarations(m.activeCfg())
	if err != nil {
		// A file caught mid-write or saved with a typo says nothing about
		// which servers should stop: the running ones stay, and the snapshot
		// with them, until it reads again.
		m.log.Warn("global MCP servers file changed but does not read; the running servers stay",
			"path", config.GlobalMCPJSONPath(m.activeCfg().Paths.Home), "error", err)
		return
	}
	m.mcpDeclMu.Lock()
	previous := m.mcpDecls
	m.mcpDecls = next
	m.mcpDeclMu.Unlock()
	changed := changedMCPDeclarations(previous, next)
	if len(changed) == 0 {
		return
	}
	m.log.Info("global MCP servers changed on disk, reconciling the sessions",
		"path", config.GlobalMCPJSONPath(m.activeCfg().Paths.Home), "servers", changed)
	for _, name := range changed {
		m.RefreshMCPServer(ctx, name)
	}
}

// globalMCPDeclarations is what <home>/mcp.json declares, by server name:
// the digest of the declaration and its server switch. Per-tool switches
// are left out; they apply on the next turn without reconnecting anything.
// A file that does not read declares nothing here, as at session start.
func globalMCPDeclarations(cfg *config.Config, log *slog.Logger) map[string]string {
	out, err := readGlobalMCPDeclarations(cfg)
	if err != nil {
		if log != nil {
			log.Warn("failed to load mcp.json", "path", config.GlobalMCPJSONPath(cfg.Paths.Home), "error", err)
		}
		return map[string]string{}
	}
	return out
}

// readGlobalMCPDeclarations is globalMCPDeclarations with a file that does
// not read reported: a missing file declares no server, a broken one is an
// error, never "no servers".
func readGlobalMCPDeclarations(cfg *config.Config) (map[string]string, error) {
	out := map[string]string{}
	if cfg == nil {
		return out, nil
	}
	servers, err := config.LoadMCPJSONServers(config.GlobalMCPJSONPath(cfg.Paths.Home))
	if err != nil {
		return nil, err
	}
	for _, srv := range servers {
		out[srv.Name] = fmt.Sprintf("%s disabled=%t", mcp.Fingerprint(srv), srv.Disabled)
	}
	return out, nil
}

// changedMCPDeclarations lists, sorted, the names whose declaration differs
// between two snapshots, a name present in only one of them included.
func changedMCPDeclarations(previous, next map[string]string) []string {
	var out []string
	for name, decl := range next {
		if previous[name] != decl {
			out = append(out, name)
		}
	}
	for name := range previous {
		if _, ok := next[name]; !ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// mcpRefreshTimeout bounds RefreshMCPServer: the dials of the one server in
// every live session share it, as the sessions of a settings save share
// mcpReloadTimeout. A variable so a test can shorten it.
var mcpRefreshTimeout = mcpReloadTimeout

// RefreshMCPServer brings every live session in line with one configured
// server after its switch, its trust or its declaration changed. A session
// that should run the server and does not dials it, a session that runs it
// and should not closes it, a session that runs an older declaration of it
// starts it again, and every other server keeps its process: a stateful
// neighbour (a browser-automation server with its pages open) is not
// restarted by another server's switch. Each session decides for its own
// workspace, and the sessions are reconciled side by side under one deadline.
// A session with a turn in flight keeps the tool list that turn handed the
// model; the server is parked on it, closed when the turn releases its lock
// and dialed when its next turn starts, as is a server whose dial the
// deadline cut short.
func (m *Manager) RefreshMCPServer(ctx context.Context, name string) {
	m.refreshMCPServer(ctx, name, "", "")
}

// RefreshMCPServerInWorkspace reconciles a changed project declaration only
// with sessions of that project: the workspace and, since a linked worktree
// shares the approvals and the switches of its main checkout
// (mcp.TrustWorkspace), every checkout of it. Global declarations still
// reconcile every session because a project shadow may reveal a changed
// global server.
func (m *Manager) RefreshMCPServerInWorkspace(ctx context.Context, name, origin, cwd string) {
	m.refreshMCPServer(ctx, name, origin, cwd)
}

func (m *Manager) refreshMCPServer(ctx context.Context, name, origin, cwd string) {
	ctx, cancel := context.WithTimeout(ctx, mcpRefreshTimeout)
	defer cancel()
	// The change is on disk already (a switch, an edit of <home>/mcp.json):
	// the kept global servers follow it before the sessions do, so a
	// session that dials the server now joins the one the pool starts.
	m.syncGlobalMCPServers()
	m.mu.RLock()
	states := make([]*State, 0, len(m.sessions))
	for _, st := range m.sessions {
		if origin == mcp.OriginProject && mcp.TrustWorkspace(st.GetCWD()) != mcp.TrustWorkspace(cwd) {
			continue
		}
		states = append(states, st)
	}
	m.mu.RUnlock()
	var wg sync.WaitGroup
	for _, st := range states {
		st.markMCPServerPending(name)
		wg.Add(1)
		go func(st *State) {
			defer wg.Done()
			// The switch or the trust changed: the server gets a fresh dial,
			// whatever it did before. The record is cleared once a
			// background connect still running has settled, since that
			// connect may yet record the old declaration as not answering.
			if st.WaitMCPConnect(ctx) == nil {
				st.clearMCPNoAnswer(name)
			}
			m.reconcileParkedWhileIdle(ctx, st)
		}(st)
	}
	wg.Wait()
	// A server no session held any more, waiting out its idle timeout, is
	// asked about too: switched off or no longer approved, it stops now.
	m.mcpPool.Recheck()
}

// reconcileParkedWhileIdle reconciles what is parked on a session whose turn
// lock is free, and goes on while more is parked by the time it lets go: a
// second switch that found the lock held by this one parked its server and
// left, and in a session no turn runs in nobody else would pick it up. A
// session whose lock a turn holds is left to that turn (drainPendingMCPReload
// at its release, applyParkedMCPServers at the next one's start).
func (m *Manager) reconcileParkedWhileIdle(ctx context.Context, st *State) {
	for ctx.Err() == nil && st.hasPendingMCPServers() {
		// A background connect still running decides what the session runs:
		// reconciled before it settles, a switched-on server would be dialed
		// twice and a switched-off one installed by the dial after all.
		if err := st.WaitMCPConnect(ctx); err != nil {
			return
		}
		unlock, err := m.acquirePromptTurnLock(st.GetID(), st)
		if err != nil {
			return
		}
		func() {
			defer unlock()
			m.applyPendingMCPServers(ctx, st, true)
		}()
	}
}

// MCPServers lists the configured servers of a workspace for the /mcp
// controls of the console and the chat, through the same managed declarations
// and trust gate as the HTTP settings surface.
func (m *Manager) MCPServers(ctx context.Context, cwd string) ([]mcp.ServerStatus, error) {
	return mcp.ListStatus(ctx, m.activeCfg(), cwd, m.mcpPool, m.log)
}

// SetMCPEnabled flips a server's switch, or one tool's when tool is set, and
// brings live sessions in line. A tool switch reconnects nothing: every turn
// rebuilds its tool filter from the switches (MCPFilterFactory).
func (m *Manager) SetMCPEnabled(ctx context.Context, cwd, name, tool string, enabled bool) error {
	if err := mcp.SetStatus(m.activeCfg(), cwd, name, tool, enabled); err != nil {
		return err
	}
	if tool == "" {
		m.RefreshMCPServer(ctx, name)
	}
	return nil
}

// SetMCPTrust records or withdraws the workspace approval of a project
// server and brings live sessions in line: an approved server connects, one
// whose approval was withdrawn closes. fingerprint is the digest of the
// declaration the operator was shown; the approval is refused with
// mcp.ErrDeclarationChanged when the checkout rewrote the entry since.
func (m *Manager) SetMCPTrust(ctx context.Context, cwd, name, fingerprint string, trusted bool) error {
	gate := mcp.NewTrustGate(m.activeCfg())
	if !trusted {
		if _, err := gate.Revoke(cwd, name); err != nil {
			return err
		}
	} else {
		servers, err := mcp.ListManagedServers(m.activeCfg(), cwd)
		if err != nil {
			return err
		}
		found := false
		for _, srv := range servers {
			if srv.Config.Name == name {
				if err := gate.ApproveShown(cwd, srv, fingerprint); err != nil {
					return err
				}
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("MCP server %q not found", name)
		}
	}
	m.RefreshMCPServer(ctx, name)
	return nil
}

// storeConfig replaces the process configuration and the loader used by new
// sessions. It returns the previous configuration and the project trust
// policy the live sessions were reconciled under, so callers can decide
// whether active MCP clients need reconnecting.
func (m *Manager) storeConfig(next *config.Config) (*config.Config, string) {
	m.cfgReplaceMu.Lock()
	defer m.cfgReplaceMu.Unlock()
	previous := m.activeCfg()
	// The policy the live sessions were reconciled under is swapped in the
	// same order as the configurations themselves.
	previousTrust, _ := m.mcpTrust.Swap(next.MCP.ResolvedProjectTrust()).(string)
	m.skillsLoad = skills.NewLoader(next.Skills.SearchDirs())
	if next != previous {
		next.CodexCatalog = &m.windows
	}
	m.cfgAt.Store(next)
	m.resetPromptSuggestions()
	// The global servers the pool keeps follow the configuration: a server
	// added or switched on starts, one removed, switched off or redeclared
	// is let go once no session holds it. A changed mcp.idle_timeout_seconds
	// applies to the servers that go unheld from now on.
	m.mcpPool.SetStopDelay(next.MCP.EffectiveIdleTimeout())
	m.syncGlobalMCPServers()
	m.mcpPool.Recheck()
	// The provider rows behind the usage cache may have changed with the
	// configuration: work in flight for the old rows is dropped, the
	// snapshots and their pacing stay, and the fingerprint tells a changed
	// credential apart on the next read.
	m.pauseProviderUsage()
	m.publishConfigReplaced(next)
	return previous, previousTrust
}

// ReloadConfigForSession reloads config.yaml and applies runtime-owned state to
// the current session. Configured MCP clients are replaced; ACP session MCP
// clients are preserved. Individual MCP start failures are returned as warnings.
// It returns the configuration it installed, process overrides applied, which
// is what the turn that asked for the reload runs on from then on.
func (m *Manager) ReloadConfigForSession(ctx context.Context, st *State) (*config.Config, []string, error) {
	current := m.activeCfg()
	if current == nil {
		return nil, nil, fmt.Errorf("active config is unavailable")
	}
	next, err := config.LoadWithPaths(current.Paths)
	if err != nil {
		return nil, nil, err
	}
	if m.configAdjust != nil {
		if err := m.configAdjust(next); err != nil {
			return nil, nil, err
		}
	}
	var warnings []string
	var loadedSkills []*skills.Skill
	if st != nil && !st.skipsSkillLoading() {
		loader := skills.NewLoader(next.Skills.SearchDirs())
		loadedSkills, err = loader.LoadAll(st.GetCWD(), next.Paths.Home, next.Skills.ManagedDir(next.Paths.Home))
		if err != nil {
			warnings = append(warnings, "load skills: "+err.Error())
			loadedSkills = st.GetSkills()
		}
	}

	var nextGlobal []*mcp.Client
	if st != nil {
		// A background connect still running for this session is superseded:
		// the servers it would install belong to the configuration being
		// replaced. A session whose servers wait for its first turn gets them
		// here, from the configuration being installed.
		m.supersedeBackgroundMCP(st)
		st.takeDeferredConfiguredMCP()
		st.resetMCPNoAnswer()
		results, held := m.dialSessionConfigured(ctx, next, st)
		nextGlobal = connectedClients(results)
		warnings = append(warnings, dialWarnings(results, held)...)
		if ctx.Err() == nil {
			for _, r := range results {
				m.noteConfiguredDial(st, r.Target.Server.Config.Name, r.Err)
			}
		}
	}

	previous, previousTrust := m.storeConfig(next)
	if st != nil {
		st.ReplaceSkills(loadedSkills)
		st.ReplaceRulesCatalog(DiscoverRules(next, st.GetCWD()))
		m.installMCPFilter(st)
		if ctx.Err() == nil {
			st.replaceConfiguredMCPClients(nextGlobal)
		} else {
			for _, client := range nextGlobal {
				_ = client.Close()
			}
			st.markMCPReloadPending()
		}
		m.sendAvailableSlashCommands(st.GetID(), st)
	}
	if previous == nil || mcpTrustChanged(next, previousTrust) {
		reloadCtx, cancel := context.WithTimeout(context.Background(), mcpReloadTimeout)
		defer cancel()
		m.reloadConfiguredMCPServersExcept(reloadCtx, st)
	}
	return next, warnings, nil
}

func (m *Manager) loadSkills(cwd string, cfg *config.Config) ([]*skills.Skill, error) {
	return m.skillsLoad.LoadAll(cwd, cfg.Paths.Home, cfg.Skills.ManagedDir(cfg.Paths.Home))
}

func (m *Manager) loadSkillsForState(st *State, cfg *config.Config) ([]*skills.Skill, error) {
	if st.skipsSkillLoading() {
		return nil, nil
	}
	return m.loadSkills(st.GetCWD(), cfg)
}

// SetPreferredSessionID pins the identifier used for the next session/new invocation (typically from --session-id).
func (m *Manager) SetPreferredSessionID(id string) {
	m.preferredNewSessionID = strings.TrimSpace(id)
}

// SetNextSessionOrigin sets the origin the next session/new records when it
// creates a session: written before the first save of session.json, so no
// listing ever sees the bundle unmarked. A session/new that reopens a stored
// session spends it without applying it - continuing somebody's chat from a
// script does not relabel it.
func (m *Manager) SetNextSessionOrigin(origin string) {
	m.nextSessionOrigin = strings.TrimSpace(origin)
}

// SetServer injects the update sender (used when server and manager are constructed together).
func (m *Manager) SetServer(server acp.UpdateSender) {
	m.server = server
}

func (m *Manager) makePersist(st *State) func() {
	return func() {
		if m.store == nil || st == nil || strings.TrimSpace(st.SessionDir) == "" {
			return
		}
		if st.superseded.Load() {
			// Another state owns the bundle now (a resumed child took over
			// the copy a surface had loaded): two writers would put the older
			// history back over the run's.
			return
		}
		if err := m.store.Save(st); err != nil {
			m.log.Warn("persist session", "id", st.ID, "error", err)
		}
	}
}

func (m *Manager) sessionResultModes(st *State) *acp.ModeState {
	modes := &acp.ModeState{CurrentModeID: string(st.Mode)}
	for _, offered := range extensions.ListModes(m.activeCfg().Paths.Home) {
		name := offered.Label["en"]
		if name == "" {
			name = offered.ID
		}
		modes.AvailableModes = append(modes.AvailableModes, acp.SessionMode{ID: offered.ID, Name: name, Description: offered.Description})
	}
	return modes
}

// ---- acp.Handler implementation ----

func (m *Manager) HandleInitialize(_ context.Context, params acp.InitializeParams) (*acp.InitializeResult, error) {
	m.log.Info("initialize", "client", params.ClientInfo, "protocolVersion", params.ProtocolVersion, "agentVersion", version.Get())

	caps := acp.AgentCapabilities{
		LoadSession: m.store != nil,
		PromptCapabilities: &acp.PromptCapabilities{
			EmbeddedContext: true,
		},
		MCPCapabilities: &acp.MCPCapabilities{
			HTTP: true,
			SSE:  true,
		},
	}
	if m.store != nil {
		// A store is what makes a session listable, deletable and resumable,
		// so those capabilities are advertised with it. additionalDirectories
		// rides with them because reporting the extra roots of a listed
		// session is a read of the same bundle.
		caps.SessionCapabilities = acp.FullSessionCaps()
	}

	return &acp.InitializeResult{
		ProtocolVersion:   acp.ProtocolVersion,
		AgentCapabilities: caps,
		AgentInfo: acp.ImplementationInfo{
			Name:    acp.AgentName,
			Title:   acp.AgentTitle,
			Version: version.Get(),
		},
		AuthMethods: []acp.AuthMethod{},
	}, nil
}

// sameAdditionalDirectories reports whether two lists of extra workspace roots
// name the same roots in the same order, blank entries aside, which is how a
// state stores them.
func sameAdditionalDirectories(a, b []string) bool {
	clean := func(dirs []string) []string {
		out := make([]string, 0, len(dirs))
		for _, d := range dirs {
			if t := strings.TrimSpace(d); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return slices.Equal(clean(a), clean(b))
}

// validateAdditionalDirectories refuses a wire request whose extra workspace
// roots are not absolute. ACP says each path is absolute, and a relative entry
// stored as-is would be read back by the workspace checks as a path against
// the turn's cwd - a different root than the client meant, or none at all.
func validateAdditionalDirectories(dirs []string) error {
	for _, d := range dirs {
		if !filepath.IsAbs(strings.TrimSpace(d)) {
			// The shape of the request is what the client got wrong, which ACP
			// answers as invalid params rather than as an agent failure.
			return acp.InvalidParams("additionalDirectories entries must be absolute paths: %q", d)
		}
	}
	return nil
}

func (m *Manager) HandleSessionNew(ctx context.Context, params acp.SessionNewParams) (*acp.SessionNewResult, error) {
	if err := validateAdditionalDirectories(params.AdditionalDirectories); err != nil {
		return nil, fmt.Errorf("session/new: %w", err)
	}
	// The client's system prompt is checked before anything is created: a
	// prompt the agent cannot apply must not leave a session behind.
	systemPrompt, err := validateACPSystemPrompt(params.SystemPrompt)
	if err != nil {
		return nil, fmt.Errorf("session/new: %w", err)
	}
	preferredConsumed := ""
	if strings.TrimSpace(m.preferredNewSessionID) != "" {
		preferredConsumed = strings.TrimSpace(m.preferredNewSessionID)
		m.preferredNewSessionID = ""
	}
	origin := m.nextSessionOrigin
	m.nextSessionOrigin = ""
	return m.newSession(ctx, params, preferredConsumed, origin, systemPrompt)
}

// newSession creates a session under preferredConsumed (a fresh id when it is
// empty), or reopens the stored bundle of that id, and records origin on a
// session it creates. EnsureHTTPSessionAs calls it with explicit values rather
// than through the one-shot fields, which concurrent requests would share.
func (m *Manager) newSession(ctx context.Context, params acp.SessionNewParams, preferredConsumed, origin, systemPrompt string) (*acp.SessionNewResult, error) {
	var id string
	if preferredConsumed != "" {
		if err := ValidateFolderSessionID(preferredConsumed); err != nil {
			return nil, fmt.Errorf("session/new: %w", err)
		}
		id = preferredConsumed
	} else {
		id = NewSessionID()
	}

	m.mu.RLock()
	_, occupied := m.sessions[id]
	m.mu.RUnlock()
	if occupied {
		return nil, fmt.Errorf("session/new: session id already active: %s", id)
	}

	// CLI --session-id with an existing snapshot is treated as reopening disk state.
	if m.store != nil && m.store.Root != "" && preferredConsumed != "" {
		// A request that omits the additional roots keeps the stored list.
		load, err := m.loadSessionFromDisk(ctx, acp.SessionLoadParams{
			SessionID:             id,
			CWD:                   params.CWD,
			AdditionalDirectories: params.AdditionalDirectories,
			MCPServers:            params.MCPServers,
			SystemPrompt:          params.SystemPrompt,
		}, openOptions{replay: true, deferPublish: true, setExtraRoots: params.AdditionalDirectories != nil})
		if err == nil {
			return &acp.SessionNewResult{
				SessionID:     id,
				ConfigOptions: load.ConfigOptions,
				Modes:         load.Modes,
			}, nil
		}
		if !isSessionLoadNotFound(err) {
			return nil, fmt.Errorf("session/new: reopen persisted session %s: %w", id, err)
		}
	}

	cwd, err := EffectiveSessionCWD(params.CWD, m.defaultCWD)
	if err != nil {
		return nil, fmt.Errorf("session/new: %w", err)
	}

	group, err := m.newWorkspaceGroup(cwd)
	if err != nil {
		return nil, fmt.Errorf("session/new: %w", err)
	}
	if requested, ok := ctx.Value(handoffLoadKey{}).(string); ok {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !handoffScope(requested, cwd, params.AdditionalDirectories, group) {
			return nil, errors.New("handoff workspace group spans other folders")
		}
	}
	// A console's session is written with its first prompt (issue #357): one
	// started and closed without a prompt leaves nothing on disk. Until then
	// it runs as a session without a store, which every path already knows.
	deferBundle := m.store != nil && m.deferNewBundle.Load()
	var sessionDir string
	if m.store != nil && !deferBundle {
		sessionDir, err = m.store.ensureLayout(id, true)
		if err != nil {
			return nil, fmt.Errorf("session/new: layout: %w", err)
		}
	}

	state, err := m.buildFreshState(ctx, id, cwd, sessionDir, params.MCPServers)
	if err != nil {
		return nil, err
	}
	state.filingFresh = true
	// The extra workspace roots a client names on session/new are the
	// session's from the start; a request that names none has none.
	state.SetAdditionalDirectoriesWithoutPersist(params.AdditionalDirectories)
	state.setGroupSnapshot(group)
	// The client's system-level instructions, kept with the session so a
	// client that reopens it without resending them keeps them.
	state.SetACPSystemPromptWithoutPersist(systemPrompt)
	// Before anything can persist the bundle: the SessionStart hooks below
	// and the initial save both write session.json.
	state.SetOriginWithoutPersist(origin)
	if deferBundle {
		state.bundleDeferred.Store(true)
	}

	m.attachGoalNotifier(state)
	m.attachTitleNotifier(state)
	m.mu.Lock()
	prev := m.sessions[id]
	m.sessions[id] = state
	m.mu.Unlock()
	if prev != nil {
		// A state registered while this one was being built can only be a
		// duplicate spawned by a racing load (the bundle already exists on
		// disk once EnsureLayout ran): it holds an empty snapshot and nothing
		// runs on it. A genuinely live session is caught by the check above
		// before the build starts, so the fresh state takes the slot here.
		prev.CloseAll()
	}

	m.runSessionStartHooks(ctx, state, hookSourceStartup)

	if m.store != nil && !deferBundle {
		if err := m.store.Save(state); err != nil {
			m.log.Warn("initial session save", "error", err)
		}
	}

	m.log.Info("session created", "id", id, "cwd", cwd, "mode", state.Mode)
	m.publishExtensionSessionEvent("session.created", id)

	return &acp.SessionNewResult{
		SessionID:     id,
		ConfigOptions: m.initialConfigOptions(ctx, state),
		Modes:         m.sessionResultModes(state),
	}, nil
}

func (m *Manager) initialConfigOptions(ctx context.Context, st *State) []acp.ConfigOption {
	cfg := m.activeCfg()
	m.AwaitCodexReasoning(ctx, cfg, st.SessionModelID(cfg))
	return BuildACPConfigOptions(cfg, st)
}

// DefaultPermissionMode is the permission mode a new session starts in: the
// one the operator chose last on any surface (config.ReadDefaultPermissionMode,
// <home>/permission-mode.json), else the fallback of a Config built in code,
// else ask. A session copies it when it is created and keeps its own (#512).
func (m *Manager) DefaultPermissionMode() string {
	cfg := m.activeCfg()
	if cfg == nil {
		return config.PermModeAsk
	}
	if mode := config.ReadDefaultPermissionMode(cfg.Paths.Home); mode != "" {
		return mode
	}
	return cfg.Tools.ResolvedPermMode()
}

// rememberPermissionMode records a session switched to mode as the operator's
// latest choice, the default of the sessions created after it. Without an
// agent home (a manager over a Config built in code) nothing is written.
func (m *Manager) rememberPermissionMode(mode string) {
	cfg := m.activeCfg()
	if cfg == nil || strings.TrimSpace(cfg.Paths.Home) == "" {
		return
	}
	if err := config.WriteDefaultPermissionMode(cfg.Paths.Home, mode); err != nil {
		m.log.Warn("could not record the permission mode new sessions start in", "mode", mode, "error", err)
	}
}

func (m *Manager) buildFreshState(ctx context.Context, id, cwd, sessionDir string, mcpServers []acp.MCPServer) (*State, error) {
	active := m.activeCfg()
	loadedSkills, err := m.loadSkills(cwd, active)
	if err != nil {
		m.log.Warn("failed to load skills", "error", err)
	}

	state := &State{
		ID:   id,
		CWD:  cwd,
		Mode: ModeAgent,
		// The session starts in the mode chosen last and keeps it in its
		// own metadata until it is switched (#512).
		PermissionMode: m.DefaultPermissionMode(),
		Skills:         loadedSkills,
		SessionDir:     sessionDir,
		desktop:        desktopFor(m),
		contextWindows: m,
	}
	state.ReplaceRulesCatalog(DiscoverRules(m.activeCfg(), cwd))

	state.SetPersistHook(m.makePersist(state))

	m.connectNewSessionMCPServers(ctx, state)
	m.connectSessionMCPServers(ctx, state, acpMCPServersToConfig(mcpServers))

	return state, nil
}

// acpMCPServersToConfig converts the servers an ACP client sent with its
// request into configuration entries, keeping the client's order.
func acpMCPServersToConfig(servers []acp.MCPServer) []config.MCPServerConfig {
	if len(servers) == 0 {
		return nil
	}
	out := make([]config.MCPServerConfig, 0, len(servers))
	for _, srv := range servers {
		out = append(out, acpMCPServerToConfig(srv))
	}
	return out
}

// openOptions is what the callers of a stored session's restoration differ in:
// whether the transcript is replayed to the client, whether the updates wait
// for the response that names the session, and whether the request replaces
// the extra workspace roots the bundle stored.
type openOptions struct {
	// replay sends the stored transcript to the client. session/load does
	// this, session/resume does not.
	replay bool
	// deferPublish parks the replayed transcript (and the plan and context
	// usage that go with it) on the state instead of writing it immediately:
	// session/new reopening a bundle must not emit updates for a session id
	// the client only learns from the response it has not received yet.
	// HandleSessionReady publishes them afterwards.
	deferPublish bool
	// setExtraRoots says the request's additionalDirectories replaces what the
	// bundle stored. A caller that is not a wire client leaves it false and
	// keeps the stored roots, so a surface that merely reads a session does
	// not strip the roots an editor gave it.
	setExtraRoots bool
}

// loadSessionFromDisk restores a persisted bundle.
func (m *Manager) loadSessionFromDisk(ctx context.Context, params acp.SessionLoadParams, opts openOptions) (*acp.SessionLoadResult, error) {
	if m.store == nil {
		return nil, fmt.Errorf("session/load: persistence is disabled")
	}
	if err := ValidateFolderSessionID(params.SessionID); err != nil {
		return nil, fmt.Errorf("session/load: %w", err)
	}
	// The client's system-level instructions are checked before the session is
	// loaded: a prompt the agent cannot apply must not leave a half-applied
	// session behind. A request that carries none keeps what the bundle holds.
	systemPrompt, err := validateACPSystemPrompt(params.SystemPrompt)
	if err != nil {
		return nil, fmt.Errorf("session/load: %w", err)
	}

	// A live session is already loaded. Rebuilding a second State for it puts
	// two writers on one bundle: the replacement's snapshot was read before
	// the running turn's messages landed, so its saves overwrite the history
	// the live state is still producing.
	if live := m.getSession(params.SessionID); live != nil {
		if opts.setExtraRoots && !sameAdditionalDirectories(live.AdditionalDirectoriesForPersist(), params.AdditionalDirectories) {
			live.SetAdditionalDirectories(params.AdditionalDirectories)
		}
		applyACPSystemPrompt(live, systemPrompt)
		if opts.replay {
			if err := m.replayConversation(params.SessionID, live.GetMessages(), live.GetPersistedSessionDir(), live.GetUILog()); err != nil {
				m.log.Warn("replay conversation", "error", err)
			}
		}
		return &acp.SessionLoadResult{
			Modes:         m.sessionResultModes(live),
			ConfigOptions: m.initialConfigOptions(ctx, live),
		}, nil
	}

	if m.store.Root == "" {
		return nil, acp.SessionNotFound(params.SessionID)
	}
	// Stat before the read: a write racing it still looks changed at the next
	// turn instead of being stamped as already seen.
	diskDir := m.store.SessionPath(params.SessionID)
	diskFile, metaFile := statMessages(diskDir), statMeta(diskDir)
	snap, err := m.store.readSnapshotAt(diskDir, params.SessionID)
	if errors.Is(err, errSnapshotFileMissing) {
		return nil, acp.SessionNotFound(params.SessionID)
	}
	if err != nil {
		return nil, err
	}

	if cwd, ok := ctx.Value(handoffLoadKey{}).(string); ok {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if snap.Dir != filepath.Join(m.store.Root, params.SessionID) || !handoffMetaEligible(cwd, params.SessionID, snap.Meta) || m.isDeleting(params.SessionID) {
			return nil, fmt.Errorf("ineligible handoff target: %s", params.SessionID)
		}
	}

	fallback := snap.Meta.CWD
	if strings.TrimSpace(fallback) == "" {
		fallback = m.defaultCWD
	}

	cwd, err := EffectiveSessionCWD(params.CWD, fallback)
	if err != nil {
		return nil, fmt.Errorf("session/load cwd: %w", err)
	}
	persistedCWD := ""
	if strings.TrimSpace(params.CWD) == "" {
		if recovered, ok := RecoverManagedWorktreeCWD(cwd); ok {
			persistedCWD, cwd = cwd, recovered
		}
	}
	if requested, ok := ctx.Value(handoffLoadKey{}).(string); ok && !SameWorkspacePath(requested, cwd) {
		return nil, errors.New("handoff target resolves to a different workspace")
	}

	st := &State{
		ID:             params.SessionID,
		CWD:            cwd,
		SessionDir:     snap.Dir,
		desktop:        desktopFor(m),
		contextWindows: m,
	}
	if persistedCWD != "" {
		st.RestoreRecoveredCWD(cwd, persistedCWD)
	}

	mode := Mode(snap.Meta.Mode)
	if !IsValidMode(string(mode)) && !IsExtensionMode(string(mode)) {
		mode = ModeAgent
	}
	st.RestoreMetaWithoutPersist(mode, snap.Meta.SelectedModelID, snap.Meta.SelectedReasoning, snap.Meta.SelectedServiceTier, snap.Meta.AgentMemory)
	st.restoreTurnServiceTier(snap.Meta.TurnServiceTier)
	st.RestoreToolsetWithoutPersist(snap.Meta.SelectedToolset)
	st.restoreWorkspaceTab(snap.Meta.WorkspaceTab)
	if snap.Meta.Goal != nil {
		st.RestoreGoalWithoutPersist(*snap.Meta.Goal)
	}
	jobSession := false
	if snap.Meta.IsSubagentRun() {
		// A restored child is a read-only transcript; the meta keeps the guard
		// and the parent link, the role and tool set are not needed any more.
		st.SetSubagentMeta(SubagentMeta{
			Name:            snap.Meta.SubagentName,
			ParentSessionID: snap.Meta.ParentSessionID,
			TaskID:          snap.Meta.SubagentTaskID,
			Depth:           snap.Meta.SubagentDepth,
			SkillPolicy:     skills.None(), // A transcript load does not resolve a new runtime policy.
			SkillsOverride:  snap.Meta.SubagentSkillsOverride,
			Scheduler:       schedulerRunMetaFromSnapshot(snap.Meta),
		})
	} else if snap.Meta.SchedulerRun {
		// The session of a scheduler job: the guard and the job name are all
		// it carries, and nothing below (skills, hooks, MCP) is for it, since
		// no turn ever runs on it.
		st.SetSchedulerJobWithoutPersist(snap.Meta.SchedulerJobID)
		st.SetSchedulerJobWorkspaceWithoutPersist(snap.Meta.SchedulerJobWorkspace)
		jobSession = true
	} else if kept, ok := m.keptProcessSettings(params.SessionID); ok {
		// A surface let go of this session earlier in this process: its
		// permission mode and its armed overrides come back with it.
		st.restoreProcessSettings(kept)
	} else {
		// A session opened in a new process: its permission mode is in its
		// metadata (#512); one saved before sessions kept it takes the
		// default now and keeps it from its next save. What was armed for
		// its next turns was not written and starts over.
		mode := snap.Meta.SessionPermissionMode
		if !config.IsPermissionMode(strings.ToLower(strings.TrimSpace(mode))) {
			mode = m.DefaultPermissionMode()
		}
		st.RestorePermissionModeWithoutPersist(mode)
	}
	st.SetTitlePinnedWithoutPersist(snap.Meta.TitlePinned)
	st.setTitlePinnedGeneratedWithoutPersist(snap.Meta.TitlePinnedGenerated)
	st.SetTagsWithoutPersist(snap.Meta.Tags)
	st.SetArchivedWithoutPersist(snap.Meta.Archived, snap.Meta.ArchivedAt)
	st.SetOriginWithoutPersist(snap.Meta.Origin)
	st.setHTTPWakeProfile(snap.Meta.HTTPWakeProfile)
	st.SetPinnedWithoutPersist(snap.Meta.Pinned, snap.Meta.PinnedAt, snap.Meta.PinnedRank)
	if snap.Meta.WorkspaceGroup != nil && !SameWorkspacePath(cwd, fallback) && persistedCWD == "" && mcp.TrustWorkspace(cwd) != mcp.TrustWorkspace(fallback) {
		return nil, fmt.Errorf("session/load: workspace group belongs to another project")
	}
	st.setGroupSnapshot(snap.Meta.WorkspaceGroup)
	rootsMoved := false
	if opts.setExtraRoots {
		// The request is the complete list, and an omitted one means no extra
		// roots at all - which is what a wire client that does not manage
		// them gets.
		st.SetAdditionalDirectoriesWithoutPersist(params.AdditionalDirectories)
		rootsMoved = !sameAdditionalDirectories(snap.Meta.AdditionalDirectories, params.AdditionalDirectories)
	} else {
		st.SetAdditionalDirectoriesWithoutPersist(snap.Meta.AdditionalDirectories)
	}
	// The client's system-level instructions: the request's own when it sent
	// them, the block the bundle kept otherwise. A rename of that block is
	// written below, with the roots.
	promptMoved := false
	switch {
	case systemPrompt != "":
		st.SetACPSystemPromptWithoutPersist(systemPrompt)
		promptMoved = systemPrompt != snap.Meta.ACPSystemPrompt
	case snap.Meta.ACPSystemPrompt != "":
		st.SetACPSystemPromptWithoutPersist(snap.Meta.ACPSystemPrompt)
	}
	st.RestoreHookContextWithoutPersist(snap.Meta.HookContext)
	st.replaceMessagesWithRewrite(snap.Messages, false, &snap.HistoryRewriteID)
	st.SetPlanWithoutPersist(snap.Plan)
	st.RestorePermissionGrantsWithoutPersist(snap.PermissionCommands, snap.PermissionWriteKeys, snap.PermissionHTTPKeys)
	st.RestoreUILogWithoutPersist(snap.UILog)
	st.RestoreActivityFromSnapshot(snap.Meta.ActivitySeq, snap.Meta.ReadActivitySeq, snap.Meta.LastErrorSeq)
	st.markRestoredSidecarsSaved()
	st.recordPersistedMeta(snap.Meta)
	_, rev, editRev, _, _ := st.MessagesForPersist()
	st.setDiskStamp(diskFile, metaFile, rev, editRev)
	restoreContextBreakdown(st)

	st.SetPersistHook(m.makePersist(st))
	if !jobSession {
		active := m.activeCfg()
		loadedSkills, err := m.loadSkillsForState(st, active)
		if err != nil {
			m.log.Warn("failed to load skills on session load", "error", err)
		}
		st.ReplaceSkills(loadedSkills)
		st.ReplaceRulesCatalog(DiscoverRules(m.activeCfg(), cwd))

		m.runSessionStartHooks(ctx, st, hookSourceResume)

		// A stored conversation is loaded to be read as often as to be
		// continued - its transcript, its activity, its stats - so its
		// configured MCP servers are not started here but before its first
		// turn (beginTurn). Starting them on every load left one process per
		// session anybody had looked at, for the life of the server. The
		// console, which only loads a session to continue it, starts them in
		// the background instead (deferConfiguredMCPServers).
		m.deferConfiguredMCPServers(st)
		m.connectSessionMCPServers(ctx, st, acpMCPServersToConfig(params.MCPServers))
	}

	if winner, ok := m.registerSession(params.SessionID, st); !ok {
		// A concurrent create or load registered this id first. The state built
		// above is a duplicate: letting it live would put a second writer on the
		// same bundle, so it is closed and the winner is returned instead.
		st.CloseAll()
		return &acp.SessionLoadResult{
			Modes:         m.sessionResultModes(winner),
			ConfigOptions: m.initialConfigOptions(ctx, winner),
		}, nil
	}
	// Roots and a system prompt the request moved are written now: the bundle
	// is what session/list reads and what the next open restores, so a root the
	// client took away, or an instruction it replaced, would otherwise come
	// back. A request that restates what the bundle holds writes nothing, since
	// a load is read as often as it is continued.
	if rootsMoved || promptMoved {
		st.touchPersist()
	}

	publish := func() {
		m.sendContextUsageUpdate(params.SessionID, st)

		if opts.replay {
			if err := m.replayConversation(params.SessionID, snap.Messages, snap.Dir, snap.UILog); err != nil {
				m.log.Warn("replay conversation", "error", err)
			}
		}

		if len(st.GetPlan()) > 0 && m.server != nil {
			_ = m.server.SendSessionUpdate(params.SessionID, acp.PlanUpdate{
				SessionUpdate: acp.UpdateTypePlan,
				Entries:       st.GetPlan(),
			})
		}
	}
	if opts.deferPublish {
		st.setPendingReadyNotify(publish)
	} else {
		publish()
	}

	m.log.Info("session loaded", "id", params.SessionID, "cwd", cwd)
	m.publishExtensionSessionEvent("session.loaded", params.SessionID)

	return &acp.SessionLoadResult{
		Modes:         m.sessionResultModes(st),
		ConfigOptions: m.initialConfigOptions(ctx, st),
	}, nil
}

// HandleSessionLoad restores a session the client named itself, so the replayed
// history is written before the response, as ACP requires.
func (m *Manager) HandleSessionLoad(ctx context.Context, params acp.SessionLoadParams) (*acp.SessionLoadResult, error) {
	if err := validateAdditionalDirectories(params.AdditionalDirectories); err != nil {
		return nil, fmt.Errorf("session/load: %w", err)
	}
	return m.loadSessionFromDisk(ctx, params, openOptions{replay: true, setExtraRoots: true})
}

// HandleSessionResume restores a session the client named itself without
// replaying its transcript, which is what a client that keeps its own copy of
// the history wants: the session is live again, and the client is told how to
// drive it, not what was said before.
func (m *Manager) HandleSessionResume(ctx context.Context, params acp.SessionResumeParams) (*acp.SessionResumeResult, error) {
	if err := validateAdditionalDirectories(params.AdditionalDirectories); err != nil {
		return nil, fmt.Errorf("session/resume: %w", err)
	}
	// The two request shapes carry the same fields, so the resume is a load
	// with the replay turned off rather than a second reader of a bundle.
	load, err := m.loadSessionFromDisk(ctx, acp.SessionLoadParams(params),
		openOptions{replay: false, setExtraRoots: true})
	if err != nil {
		return nil, err
	}
	return &acp.SessionResumeResult{Modes: load.Modes, ConfigOptions: load.ConfigOptions}, nil
}

// HandleSessionDelete removes a session and every bundle nested under it. It
// is what an editor's delete of a session/list row calls, so a running turn is
// cancelled and awaited first and a subagent task of the tree is stopped
// before its bundle goes.
func (m *Manager) HandleSessionDelete(_ context.Context, params acp.SessionDeleteParams) (*acp.SessionDeleteResult, error) {
	if m.store == nil {
		return nil, fmt.Errorf("session/delete: persistence is disabled")
	}
	if err := ValidateFolderSessionID(params.SessionID); err != nil {
		return nil, fmt.Errorf("session/delete: %w", err)
	}
	if err := m.DeleteSessionTree(params.SessionID, bgtask.Default()); err != nil {
		return nil, err
	}
	m.log.Info("session deleted", "id", params.SessionID)
	return &acp.SessionDeleteResult{}, nil
}

// HandleSessionClose implements session/close: the agent cancels any work
// running for the session and frees what it holds for it, while the bundle on
// disk stays where it is, so the same session can be loaded again later.
//
// ACP makes closing idempotent, so a session that is not active on this
// connection - never opened, already closed, or deleted - answers with the same
// empty object instead of an error. Ending the turn first is what keeps a
// closed session from being recreated by the persist hook of a turn that was
// still writing when the client let go of it.
func (m *Manager) HandleSessionClose(_ context.Context, params acp.SessionCloseParams) (*acp.SessionCloseResult, error) {
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, acp.InvalidParams("session/close: sessionId is required")
	}
	if err := ValidateFolderSessionID(sessionID); err != nil {
		return nil, acp.InvalidParams("session/close: %v", err)
	}
	if m.getSession(sessionID) == nil {
		return &acp.SessionCloseResult{}, nil
	}
	if err := m.cancelAndAwaitTurns([]SessionTreeNode{{ID: sessionID}}); err != nil {
		return nil, fmt.Errorf("session/close: %w", err)
	}
	m.ForgetLiveSession(sessionID)
	m.log.Info("session closed", "id", sessionID)
	m.publishExtensionSessionEvent("session.closed", sessionID)
	return &acp.SessionCloseResult{}, nil
}

// EnsureHTTPSession returns an in-memory session for an already-valid folder id:
// reuse active session, load from disk if a snapshot exists, or create an empty persisted bundle using the pinned id.
func (m *Manager) EnsureHTTPSession(ctx context.Context, sessionID string, defaultCWD string) (*State, error) {
	return m.EnsureHTTPSessionAs(ctx, sessionID, defaultCWD, "")
}

// EnsureHTTPSessionAs is EnsureHTTPSession for a caller that says where a
// session it creates comes from: origin is recorded only when the bundle is
// created here, never on a session that is live or stored already.
func (m *Manager) EnsureHTTPSessionAs(ctx context.Context, sessionID, defaultCWD, origin string) (*State, error) {
	st, err := m.LoadHTTPSession(ctx, sessionID)
	if err != nil || st != nil {
		return st, err
	}
	res, err := m.newSession(ctx, acp.SessionNewParams{CWD: defaultCWD}, sessionID, strings.TrimSpace(origin), "")
	if err != nil {
		return nil, err
	}
	if res.SessionID != sessionID {
		return nil, fmt.Errorf("session id mismatch creating %s vs %s", sessionID, res.SessionID)
	}
	st = m.getSession(sessionID)
	if st == nil {
		return nil, fmt.Errorf("internal session missing after new: %s", sessionID)
	}
	return st, nil
}

func isSessionLoadNotFound(err error) bool {
	var coded *acp.CodedError
	return errors.As(err, &coded) && coded.Code == acp.ErrResourceNotFound
}

// LoadHTTPSession returns a live or stored session without creating one. It
// returns nil, nil only when there is no session to load.
func (m *Manager) LoadHTTPSession(ctx context.Context, sessionID string) (*State, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("empty session id")
	}
	if err := ValidateFolderSessionID(sessionID); err != nil {
		return nil, err
	}
	if existing := m.getSession(sessionID); existing != nil {
		return existing, nil
	}
	if m.store != nil && m.store.Root != "" {
		// No cwd is handed to the load. A stored session belongs to the folder
		// it was started in, and params.CWD outranks that - which is right for
		// an editor saying which checkout a session is for, and wrong here,
		// where the only cwd on offer is the server's own. Rebinding somebody's
		// conversation to another folder because a listing route had to load it
		// is not a thing a caller asked for, and it rewrites the bundle, which
		// moves the session in a listing ordered by when it last changed. The
		// load falls back to defaultCWD by itself for a bundle that recorded
		// none. The extra workspace roots stay what the bundle recorded for
		// the same reason: this caller is reading the session, not restating
		// how it is scoped.
		_, handoffLoad := ctx.Value(handoffLoadKey{}).(string)
		if _, err := m.loadSessionFromDisk(ctx, acp.SessionLoadParams{
			SessionID: sessionID,
		}, openOptions{replay: !handoffLoad}); err != nil {
			if isSessionLoadNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
		st := m.getSession(sessionID)
		if st == nil {
			return nil, fmt.Errorf("session load incomplete: %s", sessionID)
		}
		return st, nil
	}
	return nil, nil
}

// PreviewHTTPSession reads a stored session without registering it or running
// its resume lifecycle. A live session is returned as it is.
func (m *Manager) PreviewHTTPSession(sessionID string) (*State, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("empty session id")
	}
	if err := ValidateFolderSessionID(sessionID); err != nil {
		return nil, err
	}
	if existing := m.getSession(sessionID); existing != nil {
		return existing, nil
	}
	if m.store == nil || m.store.Root == "" {
		return nil, nil
	}
	snap, err := m.store.ReadSnapshot(sessionID)
	if errors.Is(err, errSnapshotFileMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st := &State{ID: sessionID, CWD: snap.Meta.CWD, SessionDir: snap.Dir, contextWindows: m}
	st.setGroupSnapshot(snap.Meta.WorkspaceGroup)
	mode := Mode(snap.Meta.Mode)
	if !IsValidMode(string(mode)) && !IsExtensionMode(string(mode)) {
		mode = ModeAgent
	}
	st.RestoreMetaWithoutPersist(mode, snap.Meta.SelectedModelID, snap.Meta.SelectedReasoning, snap.Meta.SelectedServiceTier, snap.Meta.AgentMemory)
	st.restoreTurnServiceTier(snap.Meta.TurnServiceTier)
	st.RestoreToolsetWithoutPersist(snap.Meta.SelectedToolset)
	st.restoreWorkspaceTab(snap.Meta.WorkspaceTab)
	if snap.Meta.IsSubagentRun() {
		st.SetSubagentMeta(SubagentMeta{
			Name:            snap.Meta.SubagentName,
			ParentSessionID: snap.Meta.ParentSessionID,
			TaskID:          snap.Meta.SubagentTaskID,
			Depth:           snap.Meta.SubagentDepth,
			SkillPolicy:     skills.None(), // A transcript load does not resolve a new runtime policy.
			SkillsOverride:  snap.Meta.SubagentSkillsOverride,
			Scheduler:       schedulerRunMetaFromSnapshot(snap.Meta),
		})
	}
	return st, nil
}

// NewEphemeralState is the conversation of one stateless model call (issue
// #585): a state in memory that holds the messages of that call and reads the
// provider listings of this manager. It has no bundle, no persistence hook and
// no entry among the live sessions, so nothing outlives the caller's reference.
func (m *Manager) NewEphemeralState() *State {
	return &State{ID: NewSessionID(), contextWindows: m, ephemeral: true, desktop: desktopFor(m)}
}

// ForgetLiveSession disconnects MCP clients for the id and removes it from the
// active map (does not touch disk). What the session keeps in process memory
// only is set aside for the next load of the same id, unless the session is
// being deleted.
func (m *Manager) ForgetLiveSession(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.sessions[sessionID]
	m.keepProcessSettings(sessionID, st)
	delete(m.peerMail, st)
	if st != nil {
		st.CloseAll()
		delete(m.sessions, sessionID)
	}
}

// keepProcessSettings sets aside the process-memory settings of an ordinary
// session a surface lets go of (st nil: not live, what was set aside stays). A
// child's settings were fixed at spawn and a job session runs nothing, so
// neither is kept; nor is anything for a session being deleted, whose id never
// comes back.
func (m *Manager) keepProcessSettings(sessionID string, st *State) {
	deleting := m.isDeleting(sessionID)
	if st == nil && !deleting {
		return
	}
	var p processSettings
	if st != nil && !deleting && st.Subagent() == nil && !st.IsSchedulerJob() {
		p = st.readProcessSettings()
	}
	m.keptMu.Lock()
	defer m.keptMu.Unlock()
	if p.empty() {
		delete(m.kept, sessionID)
		return
	}
	if m.kept == nil {
		m.kept = make(map[string]processSettings)
	}
	m.kept[sessionID] = p
}

// keptProcessSettings is what keepProcessSettings set aside for sessionID.
func (m *Manager) keptProcessSettings(sessionID string) (processSettings, bool) {
	m.keptMu.Lock()
	defer m.keptMu.Unlock()
	p, ok := m.kept[sessionID]
	return p, ok
}

// dropKeptProcessSettings forgets what was set aside for sessionID: the live
// state holds it again, or the session is gone.
func (m *Manager) dropKeptProcessSettings(sessionID string) {
	m.keptMu.Lock()
	defer m.keptMu.Unlock()
	delete(m.kept, sessionID)
}

// keepIfLetGo sets aside the process-memory settings of st when a surface let
// go of it while a change to it was being written: the change would otherwise
// live on a state no load returns to. A state loaded again meanwhile holds
// what was set aside before the change; that interleaving is left as it is.
func (m *Manager) keepIfLetGo(sessionID string, st *State) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, live := m.sessions[sessionID]; live {
		return
	}
	m.keepProcessSettings(sessionID, st)
}

// FileStore returns the persistence backend or nil when the manager runs without disk (tests only).
func (m *Manager) FileStore() *FileStore {
	return m.store
}

func (m *Manager) HandleSessionList(_ context.Context, params acp.SessionListParams) (*acp.SessionListResult, error) {
	if m.store == nil || m.store.Root == "" {
		return &acp.SessionListResult{Sessions: []acp.SessionListInfo{}}, nil
	}
	cwdFilter := ""
	if params.CWD != nil {
		cwdFilter = strings.TrimSpace(*params.CWD)
	}
	rows, err := m.store.ListSnapshots(cwdFilter, false)
	if err != nil {
		return nil, fmt.Errorf("session/list: %w", err)
	}

	out := make([]acp.SessionListInfo, 0, len(rows))
	for _, r := range rows {
		ent := acp.SessionListInfo{
			SessionID: r.SessionID,
			CWD:       r.CWD,
		}
		if len(r.AdditionalDirectories) > 0 {
			ent.AdditionalDirectories = append([]string(nil), r.AdditionalDirectories...)
		}
		if strings.TrimSpace(r.Title) != "" {
			t := r.Title
			ent.Title = &t
		}
		if strings.TrimSpace(r.UpdatedAt) != "" {
			u := r.UpdatedAt
			ent.UpdatedAt = &u
		}
		out = append(out, ent)
	}

	return &acp.SessionListResult{Sessions: out}, nil
}

func (m *Manager) HandleSessionPrompt(ctx context.Context, params acp.SessionPromptParams) (*acp.SessionPromptResult, error) {
	return m.HandleSessionPromptWithSender(ctx, params, m.server, nil)
}

// TurnRestriction is what a surface takes away from one turn.
type TurnRestriction struct {
	// AllowedTools, when not nil, are the only tools the turn may call; any
	// other call - an MCP tool included - is refused with Note.
	AllowedTools []string
	// AskAlways makes every call that needs approval ask the surface, as in
	// the ask mode, even when the session runs under bypass or accept_edits,
	// and leaves the session's "always allow" grants aside.
	AskAlways bool
	// ConfineToWorkspace keeps the paths the turn reads - by a tool or by an
	// "@" mention - inside the session's workspace (its working directory
	// plus the additionalDirectories it carries) and out of the agent's home,
	// and resolves no "@" web page.
	ConfineToWorkspace bool
	// Note is what a refused tool call tells the model.
	Note string
}

var nonAdminTools = []string{
	"read", "grep", "glob", "print_tree",
	"coddy_docs_search", "coddy_docs_read", "websearch",
	"question", "plan_read", "plan_list",
	"coddy_todo_plan_read", "coddy_todo_plan_replace", "coddy_todo_plan_archive",
	"coddy_todo_item_add", "coddy_todo_item_remove", "coddy_todo_item_update", "coddy_todo_item_move",
}

// NonAdminTurn limits a messenger participant to workspace reads and questions.
func NonAdminTurn() *TurnRestriction {
	return &TurnRestriction{
		AllowedTools:       append([]string(nil), nonAdminTools...),
		AskAlways:          true,
		ConfineToWorkspace: true,
		Note:               ToolResultTurnNoteAdminOnly,
	}
}

// Allows reports whether r lets the turn call the tool named name.
func (r *TurnRestriction) Allows(name string) bool {
	if r == nil || r.AllowedTools == nil {
		return true
	}
	for _, a := range r.AllowedTools {
		if a == name {
			return true
		}
	}
	return false
}

// PromptRunOpts configures HandleSessionPromptWithSender for HTTP paths that acquire the
// turn lock themselves - streaming ones before committing SSE headers, non-streaming ones
// before opening a relay for watchers.
type PromptRunOpts struct {
	// AutoDescribe opts an interactive console prompt into first-prompt naming.
	AutoDescribe bool
	// NonUserPrompt marks an autonomous prompt for request diagnostics. It
	// does not change settings handling or admission.
	NonUserPrompt bool
	// StatisticsSource identifies the surface running this turn, never its content.
	StatisticsSource string
	// SkipTurnLock when true means the caller already holds the composer turn lock (e.g. coddy serve SSE).
	SkipTurnLock bool
	// DetachFromRequest when true runs the turn on a context.WithoutCancel copy of ctx, so a
	// client that drops the HTTP connection mid-turn does not kill it. A streaming composer
	// POST sets this because its readers may come and go; a non-streaming caller keeps
	// request-scoped cancellation, since hanging up is the only way it can stop a turn.
	DetachFromRequest bool

	// SkipUsagePublish turns off the provider usage refresh a finished turn
	// normally triggers (provider_usage.go). Surfaces that cannot show the
	// numbers set it: coddy -p, the messenger gateway, the background wake.
	SkipUsagePublish bool

	// SurfaceSystemPrompt is what the surface running this turn wants the model
	// to know about answering through it: a complete system prompt block,
	// heading included, appended after the template. A messenger gateway
	// describes the syntax its chat renders and the shape an answer should
	// take there; the next integration describes its own.
	//
	// It belongs to the turn, not to the session. Nothing of it is persisted,
	// so the transcript reads the same whoever was answering, and a turn from
	// another surface on the same session carries a different prefix - which
	// costs that turn its cached prefix, deliberately.
	SurfaceSystemPrompt string
	// SurfaceWorktree requests host-authored worktree guidance for this turn.
	SurfaceWorktree bool
	// HTTPWakeProfile, when non-nil, is the profile for later wakes if
	// the HTTP operator turn reaches the model. A non-nil zero value clears an old profile.
	HTTPWakeProfile *HTTPWakeProfile
	// SurfaceTurnContext is what the surface running this turn wants the
	// model to know that moves from turn to turn: a section of the turn
	// context block, heading included, which rides after the history on every
	// request of the turn instead of in the system message, so the cached
	// prefix holds while it changes. The side panel of Coddy for Browser names
	// the tab the person writes from here. Turn-scoped like
	// SurfaceSystemPrompt, and never persisted.
	SurfaceTurnContext string
	// Restriction narrows what this turn may do: a surface that knows who
	// wrote the message - a messenger bot and a user who is not its admin -
	// says which tools are refused and that everything needing approval is
	// asked about, whatever the session's permission mode. Turn-scoped, like
	// SurfaceSystemPrompt, and never persisted.
	Restriction *TurnRestriction
	// ImageGeneration is the per-turn opt-in for native image generation
	// (metadata.image_generation): the surface asked the model for native
	// image output on this turn alone. It lasts exactly the turn, is never
	// persisted, and is read by the turn's own provider calls only - side
	// calls (compaction folds, prompt suggestions, naming, subagent runs)
	// never inherit it.
	ImageGeneration bool
	// Lang is the language of the surface running this turn: the web UI's
	// locale, the terminal's, a messenger user's. The documentation the
	// turn's @coddy: mentions attach and the agent's documentation tools read
	// follows it (docs.KnownLang reads any spelling of a locale). Empty, or a
	// language the documentation is not written in, leaves the choice to the
	// language of the prompt; turn-scoped like SurfaceSystemPrompt.
	Lang string

	// BackgroundWake says the prompt was not typed by anybody: finished
	// background tasks that finished with notification enabled started this
	// turn, and the prompt is the instruction that reports them. The turn's
	// first message is persisted with the marker, the agent tells the clients
	// before it (acp.BackgroundWakeUpdate), and the turn observers hear a
	// TurnPhaseWoken event once the turn holds the session.
	BackgroundWake *llm.BackgroundWake

	// WakeDispatchDepth is the task batch's turn-local delegation depth.
	WakeDispatchDepth int

	// SettingsTaken says the caller already took the settings commands off
	// the start of the prompt (TakeSettingsCommands) - the HTTP server does,
	// before it takes the turn lock - and TurnSettings are the turn-scoped
	// changes it found, applied once this turn is admitted.
	SettingsTaken  bool
	TurnSettings   []SettingsChange
	settingsNotice *string

	// handoffAdmit validates and acknowledges a literal, autonomous chat prompt.
	handoffAdmit func(context.Context, *State) error

	// subagentTurn marks the one prompt a child session may run: its own task
	// turn, started by the subagent runtime. Every other prompt against a child
	// is refused with ErrSubagentReadOnly (see RunSubagentTurn).
	subagentTurn bool
	// goalKickoff marks the first turn of a session a goal chain opened
	// (goal_chain.go). The supervisor takes it once (takeGoalKickoff), since
	// the same options run the messages queued during that turn.
	goalKickoff *chainKickoff
}

// chainKickoff is the first turn of a chained session: the marker its first
// message is stored with, and the goal it was built for.
type chainKickoff struct {
	marker *llm.GoalTurn
	goalID string
}

// takeGoalKickoff returns the chain's kickoff, once.
func (o *PromptRunOpts) takeGoalKickoff() *chainKickoff {
	if o == nil {
		return nil
	}
	k := o.goalKickoff
	o.goalKickoff = nil
	return k
}

// turnAdmission carries what beginTurn needs to know about the caller.
type turnAdmission struct {
	// skipLock says the caller already holds the composer turn lock.
	skipLock bool
	// publishUsage says the turn's release refreshes the provider usage of the
	// session's model, provided the turn reached its runner (MarkTurnRan).
	publishUsage bool
	// sender is where this turn publishes its session updates. It is held on
	// the state for the life of the turn so a message queue change made from
	// outside the turn's goroutine reaches the clients watching it.
	sender acp.UpdateSender
	// noQueue admits work that is not a prompt (BeginSessionWork): the message
	// queue stays shut, so a follow-up written meanwhile is refused as busy
	// instead of being accepted by a turn that never reads it.
	noQueue bool
	// handoff opens its queue only once the autonomous caller's acceptance
	// gate has passed, so another delivery cannot steer a refused turn.
	handoff bool
}

// admissionFor derives the admission of a prompt from its options: a
// subagent turn and an opted-out caller publish no usage.
func admissionFor(opts *PromptRunOpts) turnAdmission {
	adm := turnAdmission{publishUsage: true}
	if opts != nil {
		adm.skipLock = opts.SkipTurnLock
		adm.publishUsage = !opts.SkipUsagePublish && !opts.subagentTurn
		adm.handoff = opts.handoffAdmit != nil
	}
	return adm
}

func (opts *PromptRunOpts) httpProfile() *HTTPWakeProfile {
	if opts == nil || opts.NonUserPrompt || opts.subagentTurn || opts.BackgroundWake != nil || opts.goalKickoff != nil {
		return nil
	}
	return opts.HTTPWakeProfile
}

// AcquireComposerTurnLock acquires the exclusive per-session turn lock used by agent turns.
func (m *Manager) AcquireComposerTurnLock(sessionID string, st *State) (unlock func(), err error) {
	if st != nil && st.ephemeral {
		// The lock is a file lock on a bundle; this state has none, and nothing
		// else can reach it, so there is no turn to exclude.
		return func() {}, nil
	}
	return m.acquireTurnLockWithReloadDrain(sessionID, st)
}

// WriteCrossProcessCancelRequest writes the on-disk cancel signal for a persisted session bundle.
func (m *Manager) WriteCrossProcessCancelRequest(sessionID string) error {
	fs := m.FileStore()
	if fs == nil || !fs.HasPersistedSnapshot(sessionID) {
		return nil
	}
	return WriteCancelRequest(fs.SessionPath(sessionID))
}

// beginTurn is the one admission path for anything that runs a turn on a
// session: it registers the turn, takes the turn lock unless the caller holds
// it, installs the turn's cancel on the state and decides admission against a
// concurrent deletion. It returns the context the turn runs on and the release
// that undoes all of it (cancel, unlock, unregister), in that order.
//
// Admission against deletion is decided twice. DeleteSessionTree marks the
// session and then cancels the installed turn; this turn installs its cancel
// and then rechecks the mark. Whichever order the two interleave in, either
// the delete sees this turn's cancel or this recheck sees the mark, so no turn
// runs on past the removal of its bundle.
func (m *Manager) beginTurn(ctx context.Context, sessionID string, state *State, adm turnAdmission) (context.Context, func(), error) {
	if hook := m.testHooks.beforeTurnAdmission; hook != nil {
		hook(sessionID)
	}
	if err := m.admissible(sessionID, state); err != nil {
		return nil, nil, err
	}
	// Before the lock, not after: a turn queued behind another one is already
	// active as far as a client watching the session is concerned.
	clearActive := m.markTurnActive(sessionID)
	state.markTurnMessageStart()
	// The turn's clock starts where the registry says the session became busy,
	// so the progress the loop reports and the turn_started event agree.
	turnStartedAt, _ := m.TurnStartedAt(sessionID)
	state.BeginTurnProgress(turnStartedAt)
	unlock := func() {}
	if !adm.skipLock {
		var err error
		unlock, err = m.acquireTurnLockWithReloadDrain(sessionID, state)
		if err != nil {
			clearActive()
			if !m.SessionTurnActiveInProcess(sessionID) {
				state.EndTurnProgress(turnStartedAt)
			}
			return nil, nil, err
		}
	}
	if !adm.noQueue {
		if err := m.refreshWorkspaceGroup(state); err != nil {
			unlock()
			clearActive()
			if !m.SessionTurnActiveInProcess(sessionID) {
				state.EndTurnProgress(turnStartedAt)
			}
			return nil, nil, err
		}
	}
	// From here the session is running a turn, so a follow-up written while it
	// works has somewhere to go (turn_queue.go), and the clients watching this
	// turn are told when it changes. The notifier is installed before the queue
	// opens, so every change of this turn's queue announces itself from one
	// place - whoever made it, including the turn's own drain. Work that is not
	// a prompt has no step to read a follow-up into and leaves the queue shut.
	if !adm.noQueue {
		state.SetTurnSender(adm.sender)
		state.SetQueueNotifier(func() { m.PublishMessageQueue(sessionID, state) })
		if !adm.handoff {
			state.OpenMessageQueue()
		}
		// The turn is taken: the surface hears so now, before the MCP servers
		// and the context window below, which can take seconds, and the loop's
		// own progress takes over from the same clock (issue #357).
		announceTurnPreparing(sessionID, adm.sender, turnStartedAt)
	}
	// The ran marker lives on this admission's context, so a concurrent
	// admission that loses the lock cannot reset it.
	markedCtx, ran := withTurnRanMarker(ctx)
	turnCtx, cancel := context.WithCancel(markedCtx)
	state.SetCancel(cancel)
	if !adm.noQueue {
		// A follow-up is typed by the operator, like the prompt it follows:
		// its references resolve with the operator's scope, bound to the turn.
		state.SetQueuedMentionResolver(func(blocks []acp.ContentBlock) []acp.ContentBlock {
			return m.ResolvePromptMentions(turnCtx, state, blocks, m.mentionScope(state, state.Subagent() != nil, state.GetMode() == string(ModeAsk)))
		})
	}
	var finishOnce sync.Once
	finish := func() {
		finishOnce.Do(func() {
			cancel()
			// Closed before anything else: the turn is over, so a follow-up
			// arriving now belongs to the next prompt, not to this one. A
			// cancelled or failed turn drops what it never got to read, which
			// is what Stop means, and says so rather than losing it quietly.
			// The close announces the empty queue through the notifier, which
			// is why both it and the sender are let go only afterwards.
			if !adm.noQueue {
				if left := state.CloseMessageQueue(); len(left) > 0 {
					m.log.Warn("message queue dropped with the turn",
						"session_id", sessionID, "messages", len(left))
				}
				state.SetQueueNotifier(nil)
				state.SetQueuedMentionResolver(nil)
				state.SetTurnSender(nil)
			}
			// The usage refresh is reserved before the turn is released: a
			// client that pulls the numbers on turn_ended joins that fetch
			// instead of reading the pre-turn snapshot.
			if adm.publishUsage && ran.Load() {
				m.publishProviderUsageAsync(sessionID, state)
			}
			unlock()
			clearActive()
			// Only the outer release ends the turn; an inner one (RunPlan)
			// leaves the session busy and the progress standing.
			if !m.SessionTurnActiveInProcess(sessionID) {
				state.EndTurnProgress(turnStartedAt)
			}
		})
	}
	// The MCP servers this turn needs are brought in now, under the turn lock
	// and before the model is handed its tools. Work that is not a prompt (a
	// compaction) calls no tool and starts nothing.
	if !adm.noQueue {
		m.bringInTurnMCPServers(turnCtx, state)
	}
	if hook := m.testHooks.beforeTurnAdmissionRecheck; hook != nil {
		hook(sessionID)
	}
	if err := m.admissible(sessionID, state); err != nil {
		finish()
		return nil, nil, err
	}
	// The window this turn's compaction trigger and usage_update measure
	// against: a model without max_context_tokens reads its provider's model
	// listing, fetched here the first time (bounded) so the first turn of a
	// session already measures what GET /v1/models reports to the web UI.
	if cfg := m.activeCfg(); cfg != nil {
		m.AwaitContextWindows(turnCtx, cfg, []string{state.EffectiveModelID(cfg)}, ContextWindowWait)
	}
	return turnCtx, finish, nil
}

// SetDeferNewSessionBundle leaves the bundle of every new session this manager
// opens from now on off the disk until its first prompt: settings, a mode, a
// hook's context stay in memory and are written with that prompt, and a
// session closed without one leaves no folder behind (issue #357). Only the
// console turns it on: its prompt takes the turn lock after the bundle is
// written, while the HTTP surface takes the lock before it reads the prompt.
func (m *Manager) SetDeferNewSessionBundle(on bool) {
	m.deferNewBundle.Store(on)
}

// writeDeferredBundle lays out and saves the bundle of a session whose bundle
// waited for its first prompt; it does nothing for any other session.
func (m *Manager) writeDeferredBundle(state *State) error {
	if m.store == nil || !state.bundleDeferred.Load() {
		return nil
	}
	dir, err := m.store.EnsureLayout(state.GetID())
	if err != nil {
		return fmt.Errorf("session layout: %w", err)
	}
	state.setSessionDir(dir)
	if err := m.store.Save(state); err != nil {
		return fmt.Errorf("session save: %w", err)
	}
	// Only a written bundle ends the wait: a failed save is tried again by
	// the next prompt.
	state.bundleDeferred.Store(false)
	return nil
}

// announceTurnPreparing sends the first turn_progress of a turn admitted at
// startedAt: the preparing phase, no tokens yet.
func announceTurnPreparing(sessionID string, sender acp.UpdateSender, startedAt time.Time) {
	if sender == nil || startedAt.IsZero() {
		return
	}
	elapsed := time.Since(startedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	_ = sender.SendSessionUpdate(sessionID, acp.TurnProgressUpdate{
		SessionUpdate: acp.UpdateTypeTurnProgress,
		StartedAt:     startedAt.UTC().Format(time.RFC3339Nano),
		ElapsedMs:     elapsed.Milliseconds(),
		Phase:         acp.TurnPhasePreparing,
	})
}

// admissible decides, under the live-map lock, whether a turn may run on
// state: the state must still be the session's live entry (a caller that
// resolved it before a delete or a forget completed holds a stale one whose
// persist hook would recreate the bundle) and no deletion may be covering
// the session.
func (m *Manager) admissible(sessionID string, state *State) error {
	m.mu.RLock()
	live := m.sessions[sessionID] == state
	deleting := m.isDeleting(sessionID)
	m.mu.RUnlock()
	if !live {
		return fmt.Errorf("%w: %s", ErrSessionGone, sessionID)
	}
	if deleting {
		return fmt.Errorf("%w: %s", ErrSessionDeleting, sessionID)
	}
	return nil
}

// BeginTurn admits a turn that a caller drives itself instead of going through
// HandleSessionPromptWithSender (the HTTP permission resume runs the ReAct
// loop directly). It applies the same rules: child sessions are read-only, a
// session being deleted refuses, the turn is registered, locked (unless
// opts.SkipTurnLock) and cancellable through State.Cancel. The caller runs on
// the returned context and calls finish when the turn is over.
func (m *Manager) BeginTurn(ctx context.Context, sessionID string, opts *PromptRunOpts) (context.Context, func(), error) {
	state := m.getSession(sessionID)
	if state == nil {
		return nil, nil, fmt.Errorf("session not found: %s", sessionID)
	}
	if err := readOnlyRefusal(state, sessionID); err != nil {
		return nil, nil, err
	}
	turnCtx, finish, err := m.beginTurn(ctx, sessionID, state, admissionFor(opts))
	if err != nil {
		return nil, nil, err
	}
	// The resume continues the turn that stopped on the prompt: it runs with
	// the settings that turn held and consumes nothing.
	state.ResumeTurnSettings()
	return turnCtx, func() {
		state.EndTurnSettings()
		finish()
	}, nil
}

// BeginSessionWork admits work that holds a session the way a turn does
// without being a prompt - a compaction asked for over REST. It takes the turn
// lock, installs the cancel a deletion uses and marks the session active, so
// every client watching the turn edges (GET /coddy/events) is told the work
// started and ended and reloads what it changed: an idle browser tab reads the
// smaller context stats instead of keeping the old ones. It opens no message
// queue; a follow-up written meanwhile is refused as busy, like a second turn.
// The caller runs on the returned context and calls finish when done.
func (m *Manager) BeginSessionWork(ctx context.Context, sessionID string) (context.Context, func(), error) {
	state := m.getSession(sessionID)
	if state == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrSessionGone, sessionID)
	}
	if err := readOnlyRefusal(state, sessionID); err != nil {
		return nil, nil, err
	}
	return m.beginTurn(ctx, sessionID, state, turnAdmission{publishUsage: true, noQueue: true})
}

// HandleSessionPromptWithSender runs a prompt turn using sender for agent updates (e.g. SSE over HTTP).
func (m *Manager) HandleSessionPromptWithSender(ctx context.Context, params acp.SessionPromptParams, sender acp.UpdateSender, opts *PromptRunOpts) (*acp.SessionPromptResult, error) {
	if opts != nil && opts.BackgroundWake != nil && opts.WakeDispatchDepth > swarm.DispatchDepth(ctx) {
		ctx = swarm.WithDispatchDepth(ctx, opts.WakeDispatchDepth)
	}
	if sender == nil {
		sender = m.server
	}
	state := m.getSession(params.SessionID)
	if state == nil {
		return nil, acp.SessionNotFound(params.SessionID)
	}
	if opts == nil || !opts.subagentTurn {
		if err := readOnlyRefusal(state, params.SessionID); err != nil {
			return nil, err
		}
	}
	if opts != nil && opts.settingsNotice != nil {
		AnnounceSettingsNotice(sender, params.SessionID, *opts.settingsNotice)
		return &acp.SessionPromptResult{StopReason: acp.StopReasonEndTurn, SettingsNotice: *opts.settingsNotice}, nil
	}
	// The first turn of a session a goal chain opened (goal_chain.go): its
	// prompt is the supervisor's kickoff, which nobody typed.
	chainKickoff := opts != nil && opts.goalKickoff != nil
	// A turn an operator started: not a child's task, not a wake's report,
	// not a chain's kickoff. Only such a turn reads settings commands and
	// consumes the settings armed for the next turns (settings.go).
	handoff := opts != nil && opts.handoffAdmit != nil
	operatorTurn := opts == nil || (!opts.subagentTurn && opts.BackgroundWake == nil && !chainKickoff && !handoff)
	var turnSettings []SettingsChange
	if operatorTurn {
		if opts != nil && opts.SettingsTaken {
			turnSettings = opts.TurnSettings
		} else {
			// A messenger user who is not the bot's admin changes the
			// settings of the chat's session only.
			restricted := opts != nil && opts.Restriction != nil
			var beforeApply func(*State, *CommandLine) error
			if opts != nil && opts.ImageGeneration {
				beforeApply = m.validateImageGenerationCommands
			}
			taken, err := m.takeSettingsCommandsChecked(ctx, params.SessionID, params.Prompt, "command", restricted, beforeApply)
			if err != nil {
				return nil, err
			}
			if taken.Handled {
				AnnounceSettingsNotice(sender, params.SessionID, taken.Notice)
				return &acp.SessionPromptResult{StopReason: acp.StopReasonEndTurn, SettingsNotice: taken.Notice}, nil
			}
			params.Prompt = taken.Prompt
			turnSettings = taken.TurnChanges
		}
	}

	// The first prompt that is more than settings commands writes a deferred
	// bundle, before the turn takes its lock in the bundle's folder.
	if err := m.writeDeferredBundle(state); err != nil {
		return nil, err
	}

	turnBase := ctx
	if opts != nil && opts.DetachFromRequest {
		turnBase = context.WithoutCancel(ctx)
	}
	adm := admissionFor(opts)
	adm.sender = sender
	turnCtx, finish, err := m.beginTurn(turnBase, params.SessionID, state, adm)
	if err != nil {
		return nil, err
	}
	defer finish()
	defer m.recordInterruptedTurn(state)
	if handoff {
		if err := opts.handoffAdmit(turnCtx, state); err != nil {
			return nil, err
		}
		state.notifyQueue()
	}

	if operatorTurn {
		if opts != nil && opts.ImageGeneration {
			if err := m.prepareOperatorTurnSettings(params.SessionID, state, turnSettings, true); err != nil {
				return nil, err
			}
			defer m.endTurnSettings(params.SessionID, state)
		} else {
			// Installed under the turn lock, so this prompt consumes the overrides.
			for _, ch := range turnSettings {
				if _, err := m.ApplySessionSettings(turnCtx, params.SessionID, ch); err != nil {
					return nil, err
				}
			}
			if m.beginOperatorTurnSettings(params.SessionID, state) {
				defer m.endTurnSettings(params.SessionID, state)
			} else {
				defer state.EndTurnSettings()
			}
		}
	}
	if operatorTurn && (opts == nil || !opts.NonUserPrompt) {
		text := strings.TrimSpace(contentBlocksToPlainText(params.Prompt))
		if text != "" || len(params.ImageParts) != 0 || filingHasNonTextContent(params.Prompt) {
			m.startConsoleFiling(state, text, opts != nil && opts.AutoDescribe)
		}
	}
	requestKind := llm.RequestTurnAuxiliary
	if operatorTurn && (opts == nil || !opts.NonUserPrompt) {
		requestKind = llm.RequestTurnUser
	} else if opts != nil && opts.BackgroundWake != nil && !opts.NonUserPrompt && !opts.subagentTurn && !chainKickoff {
		requestKind = llm.RequestTurnBackgroundWake
	}
	turnCtx, finishRequestTurn := llm.WithRequestTurn(turnCtx, requestKind)
	defer func() { finishRequestTurn() }()

	// What the surface wants the model to know lasts exactly this turn: set
	// under the turn lock, cleared before it is released, never persisted.
	if opts != nil {
		if opts.StatisticsSource != "" {
			turnCtx = statistics.WithSource(turnCtx, opts.StatisticsSource)
		}
		if opts.BackgroundWake != nil {
			turnCtx = statistics.WithSource(turnCtx, "background")
		}
	}
	if opts != nil && strings.TrimSpace(opts.SurfaceSystemPrompt) != "" {
		state.SetSurfaceSystemPrompt(opts.SurfaceSystemPrompt)
		defer state.SetSurfaceSystemPrompt("")
	}
	if opts != nil && opts.SurfaceWorktree {
		state.SetSurfaceWorktree(true)
		defer state.SetSurfaceWorktree(false)
	}
	if opts != nil && strings.TrimSpace(opts.SurfaceTurnContext) != "" {
		state.SetSurfaceTurnContext(opts.SurfaceTurnContext)
		defer state.SetSurfaceTurnContext("")
	}
	if opts != nil && opts.Restriction != nil {
		state.SetTurnRestriction(opts.Restriction)
		defer state.SetTurnRestriction(nil)
	}
	if opts != nil && opts.ImageGeneration {
		state.SetTurnImageGeneration(true)
		defer state.SetTurnImageGeneration(false)
	}
	// The language of the turn: the surface's when it names a language the
	// documentation is written in, else the language the person wrote the
	// prompt in (its mentions aside), so every surface - ACP editors, API
	// clients, a subagent's task - gets the documentation it asks in.
	turnLang := ""
	if opts != nil {
		turnLang, _ = docs.KnownLang(opts.Lang)
	}
	if turnLang == "" {
		turnLang = promptLang(params.Prompt)
	}
	state.SetTurnLang(turnLang)
	defer state.SetTurnLang("")
	// A turn no person started says so, the same way: held for this turn
	// only, taken by the agent for the first message, and announced to the
	// observers once the turn holds the session.
	if opts != nil && opts.BackgroundWake != nil {
		state.SetTurnWake(opts.BackgroundWake)
		defer state.SetTurnWake(nil)
		defer m.holdTurnWake(params.SessionID, opts.BackgroundWake)()
		m.publishWokenTurn(params.SessionID, opts.BackgroundWake)
	}

	sessionDir := strings.TrimSpace(state.GetPersistedSessionDir())
	if sessionDir != "" {
		_ = ClearCancelRequest(sessionDir)
		go m.runCrossProcessCancelPoll(turnCtx, state, sessionDir)
	}

	// A child's own task turn carries text the parent model wrote, never a
	// plan the operator saved: the run-plan delegation and the @plans mention
	// hydration read the (empty) child bundle and would refuse or fail the
	// child's only legitimate turn, so the prompt goes to the runner verbatim.
	subagentTurn := opts != nil && opts.subagentTurn
	// Ask mode is read-only: a plan mention below stays material to read
	// (HydrateSessionPlanMentions inlines the document) instead of turning
	// into a run request, in an ask session and in an ask turn alike. The
	// turn's mode is the one the settings bracket above has just fixed: an
	// /ask --once turn in an agent session reads a plan it mentions, and so
	// does an /agent --once turn of an ask session, which may not run one.
	// The run-plan metadata is an explicit request to run: only an ask
	// session refuses it (refuseAskModePlanRun), and a run in any other
	// session ends a mode detour the turn holds.
	askMode := state.EffectiveMode() == string(ModeAsk)
	planMentionRuns := !askMode && state.GetMode() != string(ModeAsk)

	// A restricted turn (a messenger user who is not the bot's admin) does not
	// run a plan: running one switches the session's mode, which is the
	// admins' to change. Its text goes to the model as an ordinary prompt.
	restricted := opts != nil && opts.Restriction != nil
	if slug := RunPlanSlugFromPromptMeta(params.Meta); slug != "" && !subagentTurn && !restricted && !handoff {
		if err := refuseAskModePlanRun(state, slug); err != nil {
			return nil, err
		}
		return m.runPlanAdmitted(turnCtx, params.SessionID, slug, state, sender, opts.httpProfile())
	}

	if len(params.ImageParts) > 0 {
		parts := make([]llm.ImagePart, len(params.ImageParts))
		for i, p := range params.ImageParts {
			parts[i] = llm.ImagePart{DataURL: p.DataURL, Name: p.Name}
		}
		if err := SavePartsToAssets(parts, sessionDir); err != nil {
			if subagentTurn {
				return nil, err
			}
			m.log.Warn("save uploaded files to assets", "error", err)
		}
		state.SetPendingImageParts(parts)
	}

	cwdAbs, err := filepath.Abs(state.GetCWD())
	if err != nil {
		return nil, fmt.Errorf("session cwd: %w", err)
	}
	hydrated, err := hydrateClientResources(cwdAbs, params.Prompt)
	if err != nil {
		return nil, err
	}
	if sd := strings.TrimSpace(state.GetPersistedSessionDir()); sd != "" && !subagentTurn && !chainKickoff && planMentionRuns && !restricted && !handoff {
		if mentionSlug := ExtractRunPlanSlugFromPromptText(contentBlocksToPlainText(hydrated)); mentionSlug != "" {
			return m.runPlanAdmitted(turnCtx, params.SessionID, mentionSlug, state, sender, opts.httpProfile())
		}
	}
	// The "@" references of the prompt are resolved once, here, into
	// attachments of this message (mentions.go). A woken turn's prompt is
	// Coddy's own report of finished tasks, and a chain's kickoff the
	// supervisor's text: neither is text anybody typed.
	modelAuthored, _ := turnCtx.Value(modelAuthoredSubagentPromptKey{}).(bool)
	if !handoff && (!subagentTurn || !modelAuthored) && (opts == nil || (opts.BackgroundWake == nil && !chainKickoff)) {
		hydrated = m.ResolvePromptMentions(turnCtx, state, hydrated, m.mentionScope(state, subagentTurn, askMode))
	}

	var ranRunner bool
	outcome := ActivityOutcomeSuccess
	outcomeRecorded := false
	defer func() {
		if ranRunner && !outcomeRecorded {
			if turnCtx.Err() != nil && outcome == ActivityOutcomeSuccess {
				outcome = ActivityOutcomeCanceled
			}
			state.RecordActivityOutcome(outcome)
		}
	}()

	if subagentTurn {
		if admit, _ := turnCtx.Value(subagentTurnAdmissionKey{}).(func(context.Context) error); admit != nil {
			if err := admit(turnCtx); err != nil {
				return nil, err
			}
			turnCtx = WithSubagentTurnAdmission(turnCtx, nil)
		}
	}
	ranRunner = true
	MarkTurnRan(turnCtx)
	queueBudget := &queuedRunBudget{}
	turnCtx = context.WithValue(turnCtx, queuedRunBudgetKey{}, queueBudget)
	stopReason, err := m.runInterruptibleTurn(turnCtx, state, hydrated, sender, opts)
	if err != nil {
		state.TakeTurnStopNotice()
		if errors.Is(err, context.Canceled) {
			outcome = ActivityOutcomeCanceled
		} else {
			outcome = ActivityOutcomeFailure
		}
		state.RecordActivityOutcome(outcome)
		outcomeRecorded = true
		if !errors.Is(err, context.Canceled) {
			state.AppendUILogError(CountUserTurns(state.GetMessages()), err.Error())
		}
		return nil, err
	}

	// The ReAct loop reads the queue between its own steps, which is where a
	// follow-up is meant to land. What it cannot catch is the last moment of
	// the turn: a message written while the answer was already being returned.
	// Rather than hand that one to a turn hours later, the same admitted turn
	// answers it - no second lock, no second admission, and the drain that
	// finds nothing closes the queue in the same step, so there is no window
	// where a message is accepted by a turn that is already over.
	//
	// Only a turn that ended with an answer continues. A cancelled turn is a
	// Stop, and a Stop drops unread steer messages but retains after_turn; a turn
	// that stopped for any other reason (its turn cap, a refusal, a hook) says
	// why (the stop notice below, or its error), and running it again would
	// bury that. The run count is
	// bounded for the same reason the ReAct loop is: each continuation is a
	// fresh Agent.Run with its own budget, so without a cap one admission
	// could hold the session's turn lock indefinitely. The cap covers a full
	// queue of after_turn messages.
	for stopReason == string(acp.StopReasonEndTurn) && turnCtx.Err() == nil {
		if queueBudget.runs >= maxQueuedFollowUpRuns {
			left := state.CloseMessageQueue()
			if len(left) > 0 || len(state.QueuedMessages()) > 0 {
				m.log.Warn("message queue follow-ups capped; unread steer messages dropped",
					"session_id", params.SessionID, "runs", queueBudget.runs, "dropped", len(left))
			}
			break
		}
		queued, more := state.TakeQueuedMessagesOrClose()
		if !more {
			break
		}
		queueBudget.runs++
		if queued[0].Mode == QueueModeAfterTurn {
			finishRequestTurn()
			turnCtx, finishRequestTurn = llm.WithRequestTurn(turnCtx, llm.RequestTurnUser)
		}
		var images []llm.ImagePart
		for _, q := range queued {
			for _, p := range q.ImageParts {
				images = append(images, llm.ImagePart{DataURL: p.DataURL, Name: p.Name})
			}
		}
		if len(images) > 0 {
			if saveErr := SavePartsToAssets(images, sessionDir); saveErr != nil {
				m.log.Warn("save queued files to assets", "error", saveErr)
			}
			state.SetPendingImageParts(images)
		}
		// No client typed this prompt into its view of the turn, so the run
		// announces it (PromptEcho) before it answers it.
		rev := state.MessagesRev()
		queuedCtx, receipt := withQueuedPromptReceipt(withPromptEcho(turnCtx, params.SessionID), state, queued, false)
		stopReason, err = m.runInterruptibleTurn(queuedCtx, state, state.ResolveQueuedPrompt(queued), sender, opts)
		if turnCtx.Err() != nil && state.MessagesRev() == rev && !receipt.transferred.Load() {
			// Stopped before the prompt entered the conversation: nothing read
			// it. An after_turn message waits again, as Stop promises, and the
			// images it was to carry are not left for the next prompt.
			state.TakePendingImageParts()
			state.ReturnQueuedMessages(keepAfterTurn(queued))
		}
		if err != nil {
			state.TakeTurnStopNotice()
			if errors.Is(err, context.Canceled) {
				outcome = ActivityOutcomeCanceled
			} else {
				outcome = ActivityOutcomeFailure
			}
			state.RecordActivityOutcome(outcome)
			outcomeRecorded = true
			if !errors.Is(err, context.Canceled) {
				state.AppendUILogError(CountUserTurns(state.GetMessages()), err.Error())
			}
			return nil, err
		}
	}

	res := &acp.SessionPromptResult{StopReason: acp.StopReason(stopReason)}
	// A /goal command answers like a settings command: its notice is the
	// reply of a surface that shows no session update (the HTTP JSON answer).
	if notice := state.takeGoalCommandNotice(); notice != "" {
		res.SettingsNotice = notice
	}
	// A turn that stopped before its answer - its step limit, the model's
	// output limit - says why, on every surface (issue #255): the notice is
	// kept in the UI log and handed to the caller.
	if notice := state.TakeTurnStopNotice(); notice != "" {
		if turnCtx.Err() != nil && outcome == ActivityOutcomeSuccess {
			outcome = ActivityOutcomeCanceled
		}
		state.RecordActivityOutcome(outcome)
		outcomeRecorded = true
		state.AppendUILogNotice(CountUserTurns(state.GetMessages()), notice)
		res.StopNotice = notice
	}
	return res, nil
}

// maxQueuedFollowUpRuns bounds how many times one admitted turn is continued by
// what arrived in its final moments.
//
// Each continuation is a full Agent.Run with its own agent.max_turns budget, so
// an operator (or a script) writing one follow-up per boundary could otherwise
// hold the session's turn lock for as long as they keep typing. Past the cap
// the queue is closed and unread steer messages are dropped with a warning;
// after_turn messages remain waiting for the next ordinary turn.
const maxQueuedFollowUpRuns = MaxQueuedMessages

func (m *Manager) HandleSessionSetMode(ctx context.Context, params acp.SessionSetModeParams) error {
	mode := params.ModeID
	_, err := m.ApplySessionSettings(ctx, params.SessionID, SettingsChange{Mode: &mode, Source: "acp"})
	return err
}

// HandleSessionSetConfigOption implements session/set_config_option (ACP
// Session Config Options). Every option is a session setting and goes through
// ApplySessionSettings, whichever surface calls it.
func (m *Manager) HandleSessionSetConfigOption(ctx context.Context, params acp.SessionSetConfigOptionParams) (*acp.SessionSetConfigOptionResult, error) {
	return m.SetConfigOptionFrom(ctx, params, "acp")
}

// SetConfigOptionFrom is HandleSessionSetConfigOption with the source named,
// for a surface that reaches the manager in process (the console, the
// Telegram bot).
func (m *Manager) SetConfigOptionFrom(ctx context.Context, params acp.SessionSetConfigOptionParams, source string) (*acp.SessionSetConfigOptionResult, error) {
	value := params.Value
	ch := SettingsChange{Source: source}
	switch params.ConfigID {
	case "mode":
		ch.Mode = &value
	case "model":
		ch.Model = &value
	case "service_tier":
		ch.ServiceTier = &value
	case "reasoning":
		ch.Reasoning = &value
	case "toolset":
		ch.Toolset = &value
	case "permission_mode":
		ch.PermissionMode = &value
	default:
		return nil, acp.InvalidParams("unknown config option: %q", params.ConfigID)
	}
	if _, err := m.ApplySessionSettings(ctx, params.SessionID, ch); err != nil {
		return nil, err
	}
	state := m.getSession(params.SessionID)
	return &acp.SessionSetConfigOptionResult{ConfigOptions: BuildACPConfigOptions(m.activeCfg(), state)}, nil
}

func (m *Manager) sendConfigOptionUpdate(sessionID string, state *State) {
	opts := BuildACPConfigOptions(m.activeCfg(), state)
	if err := m.server.SendSessionUpdate(sessionID, acp.ConfigOptionUpdate{
		SessionUpdate: acp.UpdateTypeConfigOptionUpdate,
		ConfigOptions: opts,
	}); err != nil {
		m.log.Warn("failed to send config option update", "error", err)
	}
}

func (m *Manager) HandleSessionCancel(params acp.SessionCancelParams) {
	state := m.getSession(params.SessionID)
	localActive := false
	if state != nil {
		m.activeTurnMu.Lock()
		if m.activeTurns[params.SessionID] > 0 {
			localActive = true
			state.cancelUserTurn()
		}
		m.activeTurnMu.Unlock()
	}
	active := localActive || state != nil && TurnLockHeld(state.GetPersistedSessionDir())
	if active || state == nil {
		_ = m.WriteCrossProcessCancelRequest(params.SessionID)
	}
	if state != nil && !localActive {
		state.Cancel()
	}
	m.log.Info("session cancelled", "id", params.SessionID, "active", active)
}

// getSession returns the in-memory state for id, or nil.
func (m *Manager) getSession(id string) *State {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sessions[id]
}

// registerSession installs state for id and reports whether it won the slot.
// A concurrent create or load that already owns the id wins instead, so the
// caller can discard the state it built: two State objects for one session id
// would both write to the same bundle, and the one holding an older snapshot
// rewrites history the other is still producing.
func (m *Manager) registerSession(id string, st *State) (winner *State, registered bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.sessions[id]; ok {
		return existing, false
	}
	m.sessions[id] = st
	m.attachGoalNotifier(st)
	m.attachTitleNotifier(st)
	// What a surface let go of is the live state's again (loadSessionFromDisk
	// restored it). Taken under the lock ForgetLiveSession sets it aside under,
	// so a let-go right after this registration keeps what it reads.
	m.dropKeptProcessSettings(id)
	return st, true
}

// SessionByID returns in-memory session state or nil.
func (m *Manager) SessionByID(id string) *State {
	return m.getSession(id)
}

// ToolCallResult returns the persisted full output of one tool call in this
// session ("", false when the session or the artifact is unavailable).
func (m *Manager) ToolCallResult(sessionID, toolCallID string) (string, bool) {
	st := m.getSession(sessionID)
	if st == nil {
		return "", false
	}
	dir := strings.TrimSpace(st.GetPersistedSessionDir())
	if dir == "" {
		return "", false
	}
	full, err := ReadToolCallResult(dir, toolCallID)
	if err != nil || full == "" {
		return "", false
	}
	return full, true
}

// HandleSessionReady publishes notifications that require the ACP client to
// have registered the session after receiving session/new or session/load.
func (m *Manager) HandleSessionReady(sessionID string) {
	m.publishExtensionSessionEvent("session.viewed", sessionID)
	st := m.getSession(sessionID)
	if st != nil {
		if publish := st.takePendingReadyNotify(); publish != nil {
			publish()
		}
		// The client knows the session now, so it can be told what the session
		// is called, and later renames may reach it as they happen.
		st.ArmTitleNotify()
	}
	m.sendAvailableSlashCommands(sessionID, st)
	// A goal the session carries is on screen from the start: a client that
	// opens or loads it learns where the supervisor stands.
	if st != nil && st.GetGoal().Set() && m.server != nil {
		_ = m.server.SendSessionUpdate(sessionID, m.goalUpdate(st, ""))
	}
	// The footer is populated before the first prompt: an automatic read,
	// served from the cache when it is warm.
	m.publishProviderUsageOnReady(sessionID, st)
}

// attachTitleNotifier makes every change of st's listed title publish itself,
// whoever made it: the model naming the conversation, an operator renaming it,
// a surface filing it.
func (m *Manager) attachTitleNotifier(st *State) {
	if st == nil {
		return
	}
	st.SetTitleNotifier(func(title string) { m.publishSessionInfoUpdate(st, title) })
}

// publishSessionInfoUpdate tells the client what the session is called, so a
// session list it keeps in step with the agent renames along with it. A session
// nobody has named is announced with a null title, which clears the name a
// client was showing rather than leaving it standing.
func (m *Manager) publishSessionInfoUpdate(st *State, title string) {
	if m == nil || m.server == nil || st == nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	upd := acp.SessionInfoUpdate{
		SessionUpdate: acp.UpdateTypeSessionInfoUpdate,
		UpdatedAt:     &now,
	}
	// Title carries no omitempty on purpose: a nil pointer marshals as the
	// null the schema reserves for clearing the name.
	if t := strings.TrimSpace(title); t != "" {
		upd.Title = &t
	}
	_ = m.server.SendSessionUpdate(st.GetID(), upd)
}

func (m *Manager) sendAvailableSlashCommands(sessionID string, st *State) {
	if m.server == nil || st == nil {
		return
	}
	sums := skills.ListSkills(st.GetSkills())
	builtins := BuiltinCommandRows(m.activeCfg(), st, ActionCommandRows(m.activeCfg()))
	for _, command := range extensions.ListCommands(m.activeCfg().Paths.Home) {
		builtins = append(builtins, CommandRow{Name: command.Name, Description: command.Description, Kind: CommandKindAction, Hint: command.Hint})
	}
	cmds := make([]acp.AvailableCommand, 0, len(sums)+len(builtins))
	for _, b := range builtins {
		cmd := acp.AvailableCommand{Name: b.Name, Description: b.Description}
		if b.Hint != "" {
			cmd.Input = &acp.AvailableCommandInput{Hint: b.Hint}
		}
		cmds = append(cmds, cmd)
	}
	// A built-in wins over a skill of the same name (the prompt path takes
	// the built-in first), so the skill is not listed twice.
	taken := make(map[string]bool, len(builtins))
	for _, b := range builtins {
		taken[b.Name] = true
		for _, a := range b.Aliases {
			taken[a] = true
		}
	}
	for _, s := range sums {
		if taken[s.Name] {
			continue
		}
		cmds = append(cmds, acp.AvailableCommand{Name: s.Name, Description: s.Description})
	}
	_ = m.server.SendSessionUpdate(sessionID, acp.AvailableCommandsUpdate{
		SessionUpdate:     acp.UpdateTypeAvailableCommandsUpdate,
		AvailableCommands: cmds,
	})
}

// EffectiveMCPServers merges config.yaml servers with the global
// <home>/mcp.json and the project-local <cwd>/.coddy/mcp.json (later files
// override earlier ones by name). A broken mcp.json is logged and skipped so
// the session still starts.
func EffectiveMCPServers(cfg *config.Config, cwd string, log *slog.Logger) []config.MCPServerConfig {
	managed := mcp.ListManagedServersTolerant(cfg, cwd, log)
	out := make([]config.MCPServerConfig, 0, len(managed))
	for _, srv := range managed {
		out = append(out, srv.Config)
	}
	return out
}

// connectConfiguredMCPServers connects every enabled configured server
// (config.yaml merged with the two mcp.json levels) that the workspace trust
// gate admits, and installs the per-turn tool filter factory so disable
// toggles reach live sessions.
//
// The gate is what keeps a project-local .coddy/mcp.json from turning session
// creation into arbitrary process execution: entries the checkout brought
// with it stay cold until the operator approves that exact declaration.
func (m *Manager) connectConfiguredMCPServers(ctx context.Context, state *State) {
	m.startConfiguredMCPServers(ctx, state)
	m.installMCPFilter(state)
}

// deferConfiguredMCPServers prepares a session restored from disk: the per-turn
// tool filter is installed and the configured servers are left for
// connectDeferredMCPServers to start before the session's first turn. A
// manager that connects in the background (the console, which restores a
// session only to continue it) starts them now instead, the way it does for
// a new session, and the first turn waits for that dial.
func (m *Manager) deferConfiguredMCPServers(state *State) {
	m.installMCPFilter(state)
	if m.backgroundMCP.Load() {
		m.startBackgroundMCPConnect(state)
		return
	}
	state.deferConfiguredMCP()
}

// mcpStartTimeout bounds the dials that bring a session its configured MCP
// servers: a new session's, a restored session's before its first turn, and
// those a switch parked on it before its next turn. The processes outlive it.
// A variable so a test can shorten it.
var mcpStartTimeout = mcpReloadTimeout

// startConfiguredMCPServers dials every enabled configured server the trust
// gate admits for the session's workspace and attaches the clients, under one
// deadline. A server that never answers its handshake no longer holds the
// session's creation forever: it fails on the per-server bound and gets one
// more try at the session's next turn (noteConfiguredDial), and what the
// deadline cut short from outside is parked, so the next turn tries it again
// instead of the session running without it for good.
func (m *Manager) startConfiguredMCPServers(ctx context.Context, state *State) {
	dialCtx, cancel := context.WithTimeout(ctx, mcpStartTimeout)
	defer cancel()
	results, _ := m.dialSessionConfigured(dialCtx, m.activeCfg(), state)
	for _, r := range results {
		name := r.Target.Server.Config.Name
		if r.CutShort {
			state.markMCPServerPending(name)
			m.log.Warn("MCP server dial was cut short; the session's next turn tries it again",
				"server", name, "session", state.GetID(), "error", dialCtx.Err())
			continue
		}
		m.noteConfiguredDial(state, name, r.Err)
		if r.Err == nil {
			state.addConfiguredMCPClient(r.Client)
		}
	}
}

// connectDeferredMCPServers starts the configured MCP servers of a session
// restored from disk, once, before its first turn and under the turn lock, so
// the dial is a fresh trust evaluation of the configuration of that moment.
func (m *Manager) connectDeferredMCPServers(ctx context.Context, state *State) {
	if !state.takeDeferredConfiguredMCP() {
		return
	}
	m.startConfiguredMCPServers(ctx, state)
}

// bringInTurnMCPServers brings in the MCP servers a turn is about to be
// handed, under its turn lock and on the turn's own context, so Stop ends
// any of it like any other step of the turn; the turn then goes on to the
// runner with its cancelled context, which reports it as stopped, and what
// was cut short stays parked for the next turn. First it waits for a
// background connect still running: the console connects a session's
// configured servers after its first frame, and the tool list is fixed when
// the turn starts, so a prompt sent before the servers answered waits for
// them, bounded by the per-server timeout. Then it dials the servers a switch
// parked on the session, the ones that did not answer in time at their last
// dial, and, for a session restored from disk, all of its configured servers.
func (m *Manager) bringInTurnMCPServers(ctx context.Context, state *State) {
	if state.WaitMCPConnect(ctx) != nil {
		return
	}
	m.applyParkedMCPReload(ctx, state)
	m.parkEndedMCPServers(state)
	m.applyParkedMCPServers(ctx, state)
	m.connectDeferredMCPServers(ctx, state)
}

// applyParkedMCPReload applies a full reload of the configured servers still
// parked on the session when its turn starts - one a workspace switch or a
// settings save could not finish within its deadline - before the turn is
// handed its tools. Left for the turn's end, it would hand the turn the
// servers of the workspace or the configuration the session has left: the
// project servers of the previous folder while it runs in the new one.
func (m *Manager) applyParkedMCPReload(ctx context.Context, state *State) {
	if !state.takeMCPReloadPending() {
		return
	}
	dialCtx, cancel := context.WithTimeout(ctx, mcpStartTimeout)
	defer cancel()
	if !m.applyConfiguredMCPReload(dialCtx, state) {
		// The reload did not finish this time either: what the session holds
		// that is not in effect for its workspace and configuration now goes
		// before the turn gets its tools.
		m.dropStaleConfiguredMCPClients(state)
	}
}

// dropStaleConfiguredMCPClients gives back the session's configured servers
// that the session's workspace and the configuration no longer give it: one
// removed, switched off or no longer approved, and one held for another
// workspace or an older declaration (its lease was taken under another pool
// key).
func (m *Manager) dropStaleConfiguredMCPClients(st *State) {
	cwd := st.GetCWD()
	cfg := m.activeCfg()
	gate := mcp.NewTrustGate(cfg)
	current := make(map[string]mcp.ManagedServer)
	for _, srv := range mcp.ListManagedServersTolerant(cfg, cwd, m.log) {
		current[srv.Config.Name] = srv
	}
	for _, client := range st.configuredMCPClientsSnapshot() {
		srv, ok := current[client.Name()]
		if ok && !srv.Config.Disabled && client.PoolKey() == mcp.PoolKey(srv, cwd) &&
			gate.Evaluate(cwd, srv) == mcp.TrustStateAllowed {
			continue
		}
		st.closeConfiguredMCPClient(client.Name())
		m.log.Warn("MCP server dropped from the turn: not in effect for the session's workspace and configuration",
			"server", client.Name(), "session", st.GetID())
	}
}

// applyParkedMCPServers dials the servers a switch parked on the session - a
// session that was running a turn, or a dial the deadline cut short - before
// the turn it runs under, so the turn is handed the tools of the switches as
// they are now. The servers that did not answer in time at their last dial
// get their one more try here too (noteConfiguredDial).
func (m *Manager) applyParkedMCPServers(ctx context.Context, state *State) {
	state.moveMCPRetriesToPending()
	if !state.hasPendingMCPServers() {
		return
	}
	dialCtx, cancel := context.WithTimeout(ctx, mcpStartTimeout)
	defer cancel()
	m.applyPendingMCPServers(dialCtx, state, true)
}

// installMCPFilter installs the per-turn tool filter factory, so disable
// toggles reach the session. The factory reads the cwd lazily: a later
// workspace switch must not leave the filter evaluating the old workspace's
// merged list.
func (m *Manager) installMCPFilter(state *State) {
	state.MCPFilterFactory = func() func(server, tool string) bool {
		return config.BuildMCPToolFilter(EffectiveMCPServers(m.activeCfg(), state.GetCWD(), m.log))
	}
}

// reloadConfiguredMCPServers reconnects the configured MCP servers of every
// active session after the settings changed, leaving ACP client-supplied
// per-session servers untouched. The reload is a fresh trust evaluation, not a
// replay of what the session started with, so a declaration whose approval has
// since been withdrawn does not come back.
//
// A session with a turn in flight is not touched here: swapping its configured
// clients would strand the tool definitions that turn already handed the model,
// so the MCP call it is running would resolve to a server that no longer exists.
// The reload is parked on the state and drained the moment the turn releases its
// lock (see drainPendingMCPReload). The flag is marked before the lock probe so
// a turn releasing concurrently either observes it in its own drain or leaves
// the lock free for us to take here.
func (m *Manager) reloadConfiguredMCPServers(ctx context.Context) {
	m.reloadConfiguredMCPServersExcept(ctx, nil)
}

// reloadConfiguredMCPServersExcept applies a settings reload to every active
// session except skip. config_commit uses skip for the session it refreshes at
// the safe boundary between its current and next model calls.
func (m *Manager) reloadConfiguredMCPServersExcept(ctx context.Context, skip *State) {
	m.mu.RLock()
	states := make([]*State, 0, len(m.sessions))
	for _, state := range m.sessions {
		if state == skip {
			continue
		}
		states = append(states, state)
	}
	m.mu.RUnlock()

	for _, state := range states {
		state.markMCPReloadPending()
		unlock, err := m.acquirePromptTurnLock(state.GetID(), state)
		if err != nil {
			// A turn holds the lock; its release drains the parked reload.
			continue
		}
		applied := true
		if state.takeMCPReloadPending() {
			applied = m.applyConfiguredMCPReload(ctx, state)
		}
		unlock()
		// A save that arrived while this one was dialing parked its reload
		// behind our lock. Draining here applies the newest configuration to an
		// idle session instead of leaving it on the superseded one until its
		// next turn. Skipped once the deadline is gone: the drain would dial on
		// a fresh budget and stretch this save well past the timeout that is
		// supposed to bound it.
		if applied {
			m.drainPendingMCPReload(state.GetID(), state)
		}
	}
}

// applyConfiguredMCPReload dials the configured servers for the session and
// installs them, replacing whatever the previous reload left. A dial the
// context cut short is discarded instead: an empty or partial result then says
// nothing about the operator's configuration, and installing it would strip a
// healthy session of its MCP tools. Sessions share one deadline per settings
// save, so this is what a server hanging in the session dialed first costs the
// rest. It reports whether the swap happened; a discarded dial leaves the
// reload parked for a later turn to retry.
//
// The servers parked on the session are taken before the dial, not after it:
// the reload covers what was parked by the moment it read the configuration,
// and a switch that lands while it dials parks its server anew, for the drain
// that follows the reload to reconcile. Taken after the dial, that newer
// switch would be dropped with the rest and the reload's older view of the
// server - started, while the operator had just switched it off or withdrawn
// its approval - would stand. A discarded dial leaves the full reload parked,
// which covers the servers taken here.
func (m *Manager) applyConfiguredMCPReload(ctx context.Context, st *State) bool {
	st.takeMCPServersPending()
	if st.configuredMCPDeferred() {
		// Nothing was started for this session yet: its first turn dials the
		// configuration of that moment, so a reload has nothing to swap.
		return true
	}
	// A background connect still running for the session is superseded:
	// what it would install belongs to the configuration being replaced.
	m.supersedeBackgroundMCP(st)
	st.resetMCPNoAnswer()
	results, _ := m.dialSessionConfigured(ctx, m.activeCfg(), st)
	clients := connectedClients(results)
	if err := ctx.Err(); err != nil {
		for _, client := range clients {
			_ = client.Close()
		}
		st.markMCPReloadPending()
		m.log.Warn("configured MCP reload ran out of time; keeping the current servers",
			"session", st.GetID(), "error", err)
		return false
	}
	for _, r := range results {
		m.noteConfiguredDial(st, r.Target.Server.Config.Name, r.Err)
	}
	st.replaceConfiguredMCPClients(clients)
	return true
}

// drainPendingMCPReload applies a reload parked by reloadConfiguredMCPServers,
// if one is waiting and the session turn lock is free. It runs right after a
// turn releases the lock, so the configured clients are swapped between turns
// rather than under an in-flight MCP tool call. If a newer turn has already
// taken the lock, this returns and that turn's release drains the flag instead.
func (m *Manager) drainPendingMCPReload(sessionID string, st *State) {
	if st == nil || !st.hasPendingMCPReload() {
		return
	}
	unlock, err := m.acquirePromptTurnLock(sessionID, st)
	if err != nil {
		return
	}
	defer unlock()
	if st.takeMCPReloadPending() {
		// A full reload re-dials every configured server, the servers parked
		// so far included.
		ctx, cancel := context.WithTimeout(context.Background(), mcpReloadTimeout)
		defer cancel()
		if !m.applyConfiguredMCPReload(ctx, st) {
			return
		}
	}
	// Single servers parked during the turn, or during the reload above:
	// what should no longer run is closed now, and a dial waits for the
	// session's next turn (applyParkedMCPServers), so a server that does not
	// answer cannot hold the end of this one.
	m.applyPendingMCPServers(context.Background(), st, false)
}

// applyPendingMCPServers reconciles the servers parked on the session, under
// the turn lock the caller holds, side by side so a server that never answers
// does not starve the others. With dial false it only closes what should no
// longer run and keeps the rest parked for the session's next turn.
func (m *Manager) applyPendingMCPServers(ctx context.Context, st *State, dial bool) {
	if st.backgroundMCPRunning() {
		// The configured servers are still connecting in the background, so
		// what the session runs is not known yet: the parked servers stay
		// parked for whoever waits for that dial - the next turn's start, or
		// RefreshMCPServer.
		return
	}
	names := st.takeMCPServersPending()
	if len(names) == 0 || st.configuredMCPDeferred() {
		// A session whose servers wait for its first turn starts none of them
		// for a switch either: that turn dials the configuration of its moment.
		return
	}
	cfg := m.activeCfg()
	gate := mcp.NewTrustGate(cfg)
	managed := mcp.ListManagedServersTolerant(cfg, st.GetCWD(), m.log)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			m.reconcileConfiguredMCPServer(ctx, st, gate, managed, name, dial)
		}(name)
	}
	wg.Wait()
}

// reconcileConfiguredMCPServer brings one configured server of a session in
// line: it runs exactly when it is enabled and the trust gate admits it for
// the session's workspace, from the declaration on disk. A client started
// from an older declaration (its command was edited since) is closed and the
// server started again. The dial goes through TrustGate.Connect like every
// other configured dial; with dial false a server that has to be started is
// parked for the next turn instead.
func (m *Manager) reconcileConfiguredMCPServer(ctx context.Context, st *State, gate *mcp.TrustGate, managed []mcp.ManagedServer, name string, dial bool) {
	cwd := st.GetCWD()
	var want *mcp.ManagedServer
	for i := range managed {
		if managed[i].Config.Name == name {
			want = &managed[i]
			break
		}
	}
	enabled := want != nil && !want.Config.Disabled && allowsProjectServer(st.projectMCPSelection(), *want)
	wanted := enabled && gate.Evaluate(cwd, *want) == mcp.TrustStateAllowed
	declared, running := st.configuredMCPClientDeclared(name)
	stale := running && wanted && declared != "" && declared != mcp.Fingerprint(want.Config)
	if running && (!wanted || stale) {
		st.closeConfiguredMCPClient(name)
		m.log.Info("closed MCP server", "name", name, "session", st.GetID(), "declaration_changed", stale)
		running = false
	}
	if !wanted {
		// What the background connect recorded for the server is kept true:
		// held by the gate, or not run at all any more.
		if enabled {
			st.updateBackgroundMCPEntry(MCPServerConnect{Name: name, State: MCPConnectStateHeld,
				Hint: "approve it with: coddy mcp trust " + name})
		} else {
			st.updateBackgroundMCPEntry(MCPServerConnect{Name: name, State: MCPConnectStateCancelled})
		}
		return
	}
	if running {
		return
	}
	if !dial {
		st.markMCPServerPending(name)
		return
	}
	client, err := m.dialOne(ctx, m.configuredTarget(gate, *want, cwd))
	if ctx.Err() != nil {
		if client != nil {
			_ = client.Close()
		}
		st.markMCPServerPending(name)
		m.log.Warn("MCP server did not start before its deadline; the session's next turn tries it again",
			"server", name, "session", st.GetID())
		return
	}
	if err != nil {
		m.log.Warn("failed to connect MCP server", "server", name, "session", st.GetID(), "error", err)
		entry := MCPServerConnect{Name: name, State: MCPConnectStateFailed, Error: err.Error()}
		if m.noteConfiguredDial(st, name, err) {
			entry.Hint = mcpRetryHint
		}
		st.updateBackgroundMCPEntry(entry)
		return
	}
	m.noteConfiguredDial(st, name, nil)
	st.addConfiguredMCPClient(client)
	st.updateBackgroundMCPEntry(MCPServerConnect{Name: name, State: MCPConnectStateConnected, Tools: len(client.Tools())})
	m.log.Info("connected MCP server", "name", name, "session", st.GetID(),
		"transport", mcp.EffectiveTransport(want.Config), "tools", len(client.Tools()))
}

// acquireTurnLockWithReloadDrain wraps the raw turn lock so its release also
// applies any configured-MCP reload parked while the turn was running. Both
// turn entry points use it, so neither the ACP nor the HTTP composer path can
// finish a turn without draining a pending reload.
func (m *Manager) acquireTurnLockWithReloadDrain(sessionID string, st *State) (func(), error) {
	unlock, err := m.acquirePromptTurnLock(sessionID, st)
	if err != nil {
		return nil, err
	}
	// Under the lock another process holding the same bundle is not in a turn,
	// so what it wrote is complete.
	m.refreshFromDiskIfChanged(st)
	if err := m.synchronizeActivityAfterTurnLock(st); err != nil {
		unlock()
		return nil, err
	}
	return func() {
		// A turn that followed an edited one ends the undo of that edit; its
		// kept tail leaves the bundle while the lock is still ours.
		retireStaleRewindUndo(st)
		unlock()
		m.drainPendingMCPReload(sessionID, st)
	}, nil
}

// synchronizeActivityAfterTurnLock refreshes the activity generation while
// this process owns the per-session turn lock. A State can outlive a turn in
// another process, so its in-memory counter may be behind the generation that
// process persisted. Refreshing before the runner records its outcome makes
// the next outcome allocation monotonic across processes.
func (m *Manager) synchronizeActivityAfterTurnLock(st *State) error {
	if m.store == nil || st == nil || strings.TrimSpace(st.GetPersistedSessionDir()) == "" {
		return nil
	}
	activitySeq, readActivitySeq, lastErrorSeq, err := m.store.ReadDiskActivity(st.GetID())
	if err != nil {
		return fmt.Errorf("refresh session activity: %w", err)
	}
	st.RestoreActivityFromSnapshot(activitySeq, readActivitySeq, lastErrorSeq)
	return nil
}

// acpMCPServerToConfig converts an ACP client-supplied MCP server definition
// to the config shape used by the connector (all transports, incl. headers).
func acpMCPServerToConfig(srv acp.MCPServer) config.MCPServerConfig {
	out := config.MCPServerConfig{
		Type:    srv.Type,
		Name:    srv.Name,
		Command: srv.Command,
		Args:    srv.Args,
		URL:     srv.URL,
	}
	for _, e := range srv.Env {
		out.Env = append(out.Env, config.EnvVarConfig{Name: e.Name, Value: e.Value})
	}
	for _, h := range srv.Headers {
		out.Headers = append(out.Headers, config.HTTPHeaderConfig{Name: h.Name, Value: h.Value})
	}
	return out
}

// connectMCPServer takes a lease on an ACP client-supplied server from the
// manager's pool. This is the only ungated connect: the declaration came from
// the editor over the wire, not from a file the checkout carried. Configured
// servers must go through dialConfigured so TrustGate.Acquire sees them. The
// pool shares the server with every session that sends the same declaration,
// so a subagent redialing its parent's servers gets the parent's process.
func (m *Manager) connectMCPServer(ctx context.Context, state *State, srv config.MCPServerConfig) (*mcp.Client, error) {
	client, err := m.mcpPool.Acquire(ctx, mcp.ManagedServer{Config: srv, Origin: mcp.OriginClient}, state.GetCWD())
	if err != nil {
		return nil, err
	}

	m.log.Info("connected MCP server", "name", srv.Name, "transport", srv.Type, "tools", len(client.Tools()))
	return client, nil
}

// NewSessionID returns a fresh session id: sess_ followed by 24 hex
// characters. Every session carries this shape, whoever started it - a
// console run, a browser tab, a chat on a messenger gateway, or a subagent
// run another session spawned - so nothing downstream can read a session's
// origin off its id. What a session is, is in its bundle.
func NewSessionID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic("failed to generate session ID: " + err.Error())
	}
	return "sess_" + hex.EncodeToString(b)
}
