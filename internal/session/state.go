// Package session manages per-session state for the agent.
package session

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// Mode is the current operating mode of a session.
type Mode string

const (
	ModeAgent Mode = "agent"
	ModePlan  Mode = "plan"
	ModeAsk   Mode = "ask"
)

// IsValidMode reports whether mode names a known session mode.
func IsValidMode(mode string) bool {
	switch Mode(mode) {
	case ModeAgent, ModePlan, ModeAsk:
		return true
	}
	return false
}

func IsExtensionMode(mode string) bool {
	parts := strings.Split(mode, "/")
	return len(parts) == 2 && validExtensionModeSegment(parts[0]) && validExtensionModeSegment(parts[1])
}

func validExtensionModeSegment(value string) bool {
	if value == "" {
		return false
	}
	for i, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' && i > 0 {
			continue
		}
		return false
	}
	return true
}

// State holds the complete state of a session.
type State struct {
	mu               sync.RWMutex
	acpCommandGrants map[string]struct{}

	// ID is the unique session identifier.
	ID string

	// CWD is the session working directory.
	CWD string

	// persistedCWD keeps the original path when a missing managed worktree is
	// recovered to its parent checkout for this process.
	persistedCWD string

	// additionalDirectories are the extra workspace roots the session works
	// in, on top of CWD (ACP additionalDirectories). They are absolute, in the
	// order the client sent them, and they are what a confined turn and a
	// mention treat as inside the workspace beside CWD.
	additionalDirectories []string
	workspaceGroup        *workspace.Group

	// acpSystemPrompt is the system-level block a client asked for when it
	// opened this session (ACP systemPrompt, append mode): the editor's own
	// instructions, which follow the agent's and never replace them. It is
	// stored with the session, so a client that reopens the session without
	// resending it keeps the instructions it set.
	acpSystemPrompt string

	// Mode is the current operating mode.
	Mode Mode

	// SelectedModelID overrides agent.model for LLM calls when non-empty.
	// when non-empty. Empty means use config defaults for the current mode.
	SelectedModelID string

	// SelectedToolset is the toolset the operator picked for this session
	// (/toolset): a toolsets[] preset by name, or "default" for none. Empty
	// follows the toolset the session's model names.
	SelectedToolset string
	workspaceTab    *WorkspaceTab
	// SelectedReasoning overrides the reasoning level for LLM calls when non-empty.
	// Resolved against the effective model's levels by EffectiveReasoning.
	SelectedReasoning   string
	SelectedServiceTier string

	// HookContext is the context SessionStart hooks handed to the session;
	// every system prompt of the session carries it (see docs/features/hooks.md).
	HookContext string
	goal        GoalState
	// goalNotify publishes a goal change (State.SetGoalNotifier).
	goalNotify func(notice string)
	// turnGoal is the marker of the goal turn about to run (SetTurnGoal);
	// goalCommandNotice the answer of a /goal command for the result.
	turnGoal          *llm.GoalTurn
	goalCommandNotice string

	// Messages is the conversation history.
	Messages []llm.Message

	// msgRev counts every change to Messages and msgEditRev only those that
	// are not a plain append. Persistence reads the pair to tell "nothing
	// moved" from "the tail grew" without re-encoding the history to find out;
	// every write to Messages must bump them through the helpers below, under
	// the same lock that made the change.
	msgRev     uint64
	msgEditRev uint64

	// historyRewriteID identifies the last rewind or undo persisted with Messages.
	historyRewriteID string

	// persistID tells this State apart from any other over the same bundle.
	// The counters above start at zero in every State, so a session that was
	// closed and reopened can reach a revision its predecessor already wrote;
	// without an identity a store would read that as "nothing moved" and skip
	// writing a history that is not on disk.
	persistOnce sync.Once
	persistID   uint64

	// diskMsgs and diskMeta record what this State last read or wrote. They let
	// persistence detect a newer writer over the same bundle.
	diskMsgs diskStamp
	diskMeta diskStamp
	// persistedMeta is the metadata this process last read or wrote.
	persistedMeta *SessionMeta
	// Sidecar revisions let a stale save write only local sidecar changes.
	sidecarRev      sidecarRevisions
	savedSidecarRev sidecarRevisions

	// UILog holds UI-only transcript lines (errors, etc.); excluded from LLM prompts.
	UILog []UILogEntry

	// hookNotices remembers which hooks-file notices this live session has
	// already recorded (see MarkHookNoticeShown); not persisted.
	hookNotices map[string]bool

	// configuredMCPClients come from config.yaml and are replaced on hot reload.
	configuredMCPClients []*mcp.Client
	// sessionMCPClients come from ACP session/new or session/load parameters.
	sessionMCPClients []*mcp.Client
	// mcpClosed marks the session as torn down so a concurrent settings reload
	// closes the servers it just dialed instead of attaching them to a dead session.
	mcpClosed bool
	// mcpReloadPending records a configured-MCP reload that arrived while a turn
	// held the turn lock. Swapping clients mid-turn would strand the tool
	// definitions the turn already sent to the model, so the reload is parked
	// here and drained when the turn releases the lock.
	mcpReloadPending bool
	// mcpDeferred marks a session restored from disk whose configured MCP
	// servers have not been started yet: the first turn starts them
	// (connectDeferredMCPServers), and reloads and switches leave it alone.
	mcpDeferred bool
	// mcpServersPending names configured servers whose switch or trust changed
	// while a turn held the turn lock, or whose dial ran out of time
	// (RefreshMCPServer, startConfiguredMCPServers). A turn's release closes
	// those that should no longer run, the next turn's start dials the rest; a
	// full reload covers them all.
	mcpServersPending map[string]struct{}
	// mcpNoAnswer names the configured servers whose dial got no answer
	// within the per-server bound (Manager.noteConfiguredDial); an answer, a
	// reload or the server's switch clears the name. mcpServersRetry are the
	// ones of them waiting for their one more try, which only the start of
	// the session's next turn takes (applyParkedMCPServers): unlike a
	// switch's parked server, no reconcile picks them up before that.
	mcpNoAnswer     map[string]struct{}
	mcpServersRetry map[string]struct{}
	// mcpConnect is the progress of a background dial of the configured
	// servers (mcp_background.go); mcpConnectRecorded says one was started.
	// mcpConnectDone is closed when it settles, mcpConnectCancel ends it
	// early, and mcpClientsGen tells a late result from a superseded dial.
	mcpConnect         MCPConnectUpdate
	mcpConnectRecorded bool
	mcpConnectDone     chan struct{}
	mcpConnectCancel   context.CancelFunc
	mcpClientsGen      uint64
	// mcpConnectRev counts the changes of mcpConnect; every snapshot carries
	// it (MCPConnectUpdate.Generation), so a surface can drop one that was
	// read before a change it has already applied.
	mcpConnectRev uint64

	// pendingReadyNotify holds session updates that must not reach the client
	// before the response carrying this session id is on the wire. Only
	// session/new reopening a persisted bundle parks work here: the client
	// learns the id from that response. A real session/load needs no deferral,
	// because the client supplied the id and ACP requires the replayed history
	// to arrive before the response.
	pendingReadyNotify func()

	// MCPFilterFactory builds a fresh per-turn MCP tool filter (set by the
	// Manager; may be nil = allow all). Re-reading config and .coddy/mcp.json
	// on every build lets enable/disable toggles apply to live sessions.
	MCPFilterFactory func() func(server, tool string) bool

	// Skills are the loaded slash skills.
	Skills []*skills.Skill

	// RulesCatalog is discovered project rules for the session CWD.
	RulesCatalog []*rules.Rule
	// rulesGeneration counts the catalogs this session has had: every
	// ReplaceRulesCatalog starts a new generation. rulesPrompt is the standing
	// part of the system prompt rendered for the current one, whatever template
	// a turn runs on (rules_load.go).
	rulesGeneration uint64
	rulesPrompt     *RulesPrompt
	// LastContextBreakdown is the latest per-category token estimate for the UI.
	LastContextBreakdown *ContextBreakdown
	// contextWindows reads the provider-reported context windows cached by
	// the manager that registered this session; nil for a state no manager
	// built. Set at construction and never changed (context_window.go).
	contextWindows providerContextWindows

	// ephemeral marks a state Manager.NewEphemeralState built: one stateless
	// model call, with no bundle and no place among the live sessions.
	ephemeral bool
	desktop   desktopState

	// Plan holds the current todo list entries.
	Plan []acp.PlanEntry
	// This opaque revision is valid only for the lifetime of the loaded state.
	runtimePlanRevision string

	// AgentMemory is optional session notes included in the system prompt template (.Memory).
	AgentMemory string

	// TitlePinned, when set, is written to session.json and overrides derived titles from the first user message.
	TitlePinned           string
	titlePinnedGenerated  bool
	filingFresh           bool
	filingTitleRev        uint64
	filingTagsRev         uint64
	filingCancel          context.CancelFunc
	filingPendingTitle    bool
	filingPendingTags     bool
	filingPendingTitleRev uint64
	filingPendingTagsRev  uint64

	// titleNotify publishes a change of the title the session is listed under,
	// whoever moved it: the model naming the conversation, an operator
	// renaming it, a surface filing it. titleLast is the title the client last
	// heard, so one change is announced once and a save that moves nothing
	// announces nothing. Neither moves until titleArmed is set - before the
	// response naming the session to the client is on the wire, an
	// announcement would be about a session the client has not registered.
	// titlePublishMu orders the announcements themselves, so a rename landing
	// while the ready announcement is between its read and its send still
	// publishes after it: out-of-order sends would leave the client on the
	// older name until the next change.
	titleNotify    func(title string)
	titleLast      string
	titleArmed     bool
	titlePublishMu sync.Mutex

	// Tags are the session's labels, kept normalized (see NormalizeTags) so
	// every reader compares the same spelling.
	Tags []string

	// Archived takes the session out of the working list without removing the
	// bundle; ArchivedAt records the moment it was put aside.
	Archived   bool
	ArchivedAt string

	// Origin names the surface that started the session; see SessionMeta.Origin.
	Origin string

	httpWakeProfile HTTPWakeProfile

	// Pinned keeps the session at the top of every listing; PinnedAt records
	// the moment it was pinned, and PinnedRank the place the operator dragged
	// it to among the other pins (lower is higher up; 0 means never placed).
	Pinned     bool
	PinnedAt   string
	PinnedRank int

	// pendingPlanContext is injected into the agent system prompt of the turn a
	// plan run started, and mirrored into the bundle (pending_plan_context.json)
	// so a turn continued after a restart still carries it.
	pendingPlanContext string

	// pendingImageParts are image attachments for the next user message (from inline_files in agent mode); not persisted.
	pendingImageParts []llm.ImagePart
	// surfaceSystemPrompt is the block the surface running the current turn
	// contributed to the system prompt; turn-scoped and never persisted.
	surfaceSystemPrompt string
	surfaceWorktree     bool
	// surfaceTurnContext is the section the surface running the current turn
	// contributed to the turn context block; turn-scoped and never persisted.
	surfaceTurnContext string
	// turnRestriction is what the surface running the current turn took away
	// from it; turn-scoped and never persisted.
	turnRestriction *TurnRestriction
	// turnImageGeneration is the per-turn opt-in for native image generation:
	// true only while a turn the caller enabled it on is in flight;
	// turn-scoped and never persisted.
	turnImageGeneration bool
	// turnLang is the language of the surface running the current turn (the
	// web UI's locale, the terminal's); turn-scoped and never persisted.
	turnLang string
	// turnWake is the background wake the current turn was started for, until
	// the agent takes it to mark the turn's first message; turn-scoped.
	turnWake *llm.BackgroundWake

	// promptSuggestionFork is the completed turn's provider context for the
	// next-prompt side call. It is process-local and never persisted.
	promptSuggestionFork *promptSuggestionFork

	// turnSend is the shape of the last request this session put on the wire
	// (turn_send.go), which is what a compaction repeats so the provider reads
	// the history back from its prompt cache. Process-local, never persisted.
	turnSend *TurnSend

	// SessionDir is the persisted session bundle directory (<sessionsRoot>/<id>/).
	SessionDir string

	// Scheduler job session: the session every run of one scheduler job is a
	// child of. It never runs a turn of its own - a read-only transcript for
	// every surface - and is written to session.json as schedulerRun and
	// schedulerJobId, which is what keeps it out of the working list.
	SchedulerRun   bool
	SchedulerJobID string
	// SchedulerJobWorkspace is the canonical workspace of a project job's
	// session; empty for a user job. It is what keeps a user job and a project
	// job of the same id from finding each other's session.
	SchedulerJobWorkspace string

	// PermissionMode is the session's permission mode: the default of new
	// sessions when it was created (Manager.DefaultPermissionMode), then
	// whatever it was switched to; kept in its session.json (#512).
	// Empty means use the config default. Values: "ask", "accept_edits", "bypass".
	// It lives in process memory only: a restart returns to the configuration.
	PermissionMode string

	// turn holds the settings that belong to turns rather than to the session
	// (settings_state.go): overrides armed by --once / --count=N, what the
	// running turn holds, what the last operator turn held. settingsMu guards
	// it alone; it is never taken together with mu.
	settingsMu       sync.Mutex
	settingsChangeMu sync.Mutex
	turn             turnSettings
	// settingsRev is the number of the last change of a setting a model
	// request reads (SettingsRevision).
	settingsRev atomic.Uint64
	// publishedSettings is the version of the last snapshot published.
	publishedSettings atomic.Uint64

	// subagent is set for a child session spawned by another session (see
	// subagent.go), a scheduled run included; nil for ordinary chats and for
	// the job session a scheduled run hangs under.
	subagent *SubagentMeta
	// childRun marks the state a run of the subagent runtime works on, from
	// CreateSubagentSession to RetireSubagentSession, as opposed to a finished
	// child's transcript a surface loaded to show it. Set before the state is
	// published and never changed, so it is read without the lock.
	childRun bool
	// superseded is raised on a loaded copy of a child's transcript when a
	// resumed run takes its live entry over: from then on the copy's persist
	// hook writes nothing, since the run's state owns the bundle.
	superseded atomic.Bool
	// bundleDeferred says the session's bundle waits for its first prompt
	// (Manager.SetDeferNewSessionBundle): SessionDir is empty until then.
	bundleDeferred atomic.Bool

	// sessionMCPDecls are the ACP client-supplied MCP declarations this session
	// dialed, kept so a child session can redial them: they exist nowhere in
	// the configuration, only on the wire that opened this session.
	sessionMCPDecls []config.MCPServerConfig

	// PermissionCommandGrants are session-scoped shell commands approved via "allow always", matched more strictly than tools.command_allowlist (see permission.CommandAllowedWithSession).
	PermissionCommandGrants []string
	// PermissionWriteGrants are keys "toolName|absolutePath" for filesystem tools approved via "allow always".
	PermissionWriteGrants []string
	// PermissionHTTPGrants are the http_request approvals given via an "always"
	// answer: a destination ("origin|..." or "url|...") and what a request to it
	// carried ("file|...", "proxy|...", "insecure|...", "output|..."). The keys
	// are built and matched by internal/permission.
	PermissionHTTPGrants []string

	// activitySeq increments when an agent turn finishes (persisted in session.json).
	// readActivitySeq is advanced when the user marks the session read (PATCH markActivityRead).
	// lastErrorSeq is the activity generation of the latest real failure, or zero
	// when the latest outcome was not an error.
	activitySeq     uint64
	readActivitySeq uint64
	lastErrorSeq    uint64

	// persist is invoked after persisted fields change (set by Manager; may be nil).
	persist func()

	// cancel cancels the active prompt turn.
	cancel context.CancelFunc

	turnMessageStart int

	// userCancelledTurn is set when the user explicitly requested cancellation (via Stop or cross-process signal).
	// Cleared at the start of each new turn via SetCancel. Used to distinguish intentional stop from unexpected interruption.
	userCancelledTurn bool

	// turnStopNotice is why the running turn stopped before its answer (its
	// step limit, the model's output limit), set by the agent and taken by
	// the manager once the turn is over (TakeTurnStopNotice).
	turnStopNotice string

	// queue holds the follow-ups written while the current turn runs, read by
	// the ReAct loop at its next step (turn_queue.go). queueOpen gates admission;
	// after_turn messages can remain after Stop, but none survives a restart.
	queueMu   sync.Mutex
	queue     []QueuedMessage
	queueOpen bool
	// queueInterrupt owns an opt-in child-run handoff; retained IDs protect
	// its unread rows from the legacy close's steer discard.
	queueInterrupt *queuedTurnInterrupt
	queueRetained  map[string]bool
	// queueVersion counts the changes, so a client told about the queue down
	// two different connections can tell which answer is the newer one.
	queueVersion uint64
	steerReady   chan struct{}
	// queueNotify is what the manager installed to announce a change; it runs
	// after every mutation, with queueMu released.
	queueNotify func()
	// queueMentions resolves the "@" references of a follow-up the turn reads
	// (SetQueuedMentionResolver); turn-scoped like the queue.
	queueMentions func([]acp.ContentBlock) []acp.ContentBlock

	// turnSender is where the current turn publishes its updates, kept so a
	// queue change made from outside the turn's goroutine reaches the clients
	// watching that turn. Turn-scoped, never persisted.
	turnSender acp.UpdateSender

	// progress is the running turn's clock and token count (turn_progress.go).
	// It has a lock of its own: the loop writes it while a call streams, and
	// nothing there should wait on a reader of the history.
	progressMu  sync.Mutex
	progress    TurnProgress
	progressSet bool
}

// GetID returns the session ID.
func (s *State) GetID() string {
	return s.ID
}

// GetCWD returns the session working directory.
func (s *State) GetCWD() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.CWD
}

// CWDForPersist returns the original stored workspace when a deleted managed
// worktree was recovered to an effective parent-checkout workspace.
func (s *State) CWDForPersist() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.persistedCWD != "" {
		return s.persistedCWD
	}
	return s.CWD
}

// RestoreRecoveredCWD sets an effective fallback without changing the path
// an ordinary persistence operation writes. SetCWD clears this override.
func (s *State) RestoreRecoveredCWD(effective, persisted string) {
	s.mu.Lock()
	s.CWD = effective
	s.persistedCWD = persisted
	s.mu.Unlock()
}

// SetCWD updates the session working directory (persisted in session.json).
func (s *State) SetCWD(dir string) {
	s.mu.Lock()
	s.CWD = dir
	s.persistedCWD = ""
	s.mu.Unlock()
	s.touchPersist()
}

// GetAdditionalDirectories returns a copy of the extra workspace roots the
// session works in, on top of CWD. The copy keeps a caller from reaching back
// into the state through the slice it was handed.
func (s *State) GetAdditionalDirectories() []string {
	s.mu.RLock()
	roots := slices.Clone(s.additionalDirectories)
	g := s.workspaceGroup
	s.mu.RUnlock()
	if g != nil {
		for _, f := range g.Folders {
			if (f.Access == "workspace" || f.Access == "read_only") && groupPathAvailable(f.Path) {
				roots = append(roots, f.Path)
			}
		}
	}
	return roots
}

// SetAdditionalDirectories replaces the extra workspace roots and persists
// session metadata when a store is attached.
func (s *State) SetAdditionalDirectories(dirs []string) {
	s.SetAdditionalDirectoriesWithoutPersist(dirs)
	s.touchPersist()
}

// SetAdditionalDirectoriesWithoutPersist restores the extra workspace roots
// from a snapshot without writing.
func (s *State) SetAdditionalDirectoriesWithoutPersist(dirs []string) {
	cleaned := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if t := strings.TrimSpace(d); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	s.mu.Lock()
	if len(cleaned) == 0 {
		s.additionalDirectories = nil
	} else {
		s.additionalDirectories = cleaned
	}
	s.mu.Unlock()
}

// AdditionalDirectoriesForPersist is the stored form of the extra roots: nil
// for a session that carries none, so session.json keeps the key out.
func (s *State) AdditionalDirectoriesForPersist() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.additionalDirectories) == 0 {
		return nil
	}
	return append([]string(nil), s.additionalDirectories...)
}

// GetACPSystemPrompt returns the system-level block the client asked for when
// it opened the session, "" when it asked for none.
func (s *State) GetACPSystemPrompt() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.acpSystemPrompt
}

// SetACPSystemPrompt records that block; it persists session metadata when a
// store is attached, which is what keeps a reopened session on the same
// instructions.
func (s *State) SetACPSystemPrompt(text string) {
	s.SetACPSystemPromptWithoutPersist(text)
	s.touchPersist()
}

// SetACPSystemPromptWithoutPersist restores the block from a snapshot without
// writing it back.
func (s *State) SetACPSystemPromptWithoutPersist(text string) {
	s.mu.Lock()
	s.acpSystemPrompt = strings.TrimSpace(text)
	s.mu.Unlock()
}

// setSessionDir records the bundle directory once it exists (child sessions
// register before their bundle is laid out).
func (s *State) setSessionDir(dir string) {
	s.mu.Lock()
	s.SessionDir = dir
	s.mu.Unlock()
}

// BundleDeferred reports whether the session's bundle still waits for its
// first prompt (Manager.SetDeferNewSessionBundle): nothing of it is on disk.
func (s *State) BundleDeferred() bool {
	return s.bundleDeferred.Load()
}

// GetPersistedSessionDir returns the filesystem bundle dir if persistence is enabled.
func (s *State) GetPersistedSessionDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SessionDir
}

// SetSchedulerJobWithoutPersist marks this state as the session of a scheduler
// job. It does not persist by itself: the manager saves the state right after
// building it, and a load restores the mark from session.json.
func (s *State) SetSchedulerJobWithoutPersist(jobID string) {
	s.mu.Lock()
	s.SchedulerRun = true
	s.SchedulerJobID = strings.TrimSpace(jobID)
	s.mu.Unlock()
}

func (s *State) renameSchedulerJobWithoutPersist(jobID string) bool {
	jobID = strings.TrimSpace(jobID)
	s.mu.Lock()
	changed := s.renameSchedulerJobLocked(jobID)
	s.mu.Unlock()
	return changed
}

func (s *State) renameSchedulerJobLocked(jobID string) bool {
	if !s.SchedulerRun {
		return false
	}
	s.SchedulerJobID = jobID
	if !s.titlePinnedGenerated {
		return false
	}
	changed := s.TitlePinned != jobID
	s.TitlePinned = jobID
	return changed
}

// SetSchedulerJobWorkspaceWithoutPersist records the workspace of a project
// job's session (see SchedulerJobWorkspace); empty for a user job.
func (s *State) SetSchedulerJobWorkspaceWithoutPersist(workspace string) {
	s.mu.Lock()
	s.SchedulerJobWorkspace = strings.TrimSpace(workspace)
	s.mu.Unlock()
}

// GetSchedulerJobWorkspace returns the workspace of a project job's session,
// "" for a user job or an ordinary session.
func (s *State) GetSchedulerJobWorkspace() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SchedulerJobWorkspace
}

// IsSchedulerJob reports whether this session belongs to a scheduler job: the
// parent of that job's runs, never a chat.
func (s *State) IsSchedulerJob() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SchedulerRun
}

// GetSchedulerJobID returns the scheduler job this session belongs to, or ""
// for an ordinary session.
func (s *State) GetSchedulerJobID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SchedulerJobID
}

// IsReadOnlyTranscript reports whether no surface may start a turn on this
// session: a child spawned by another session (its one turn is its own task
// turn) and the session of a scheduler job (nothing ever talks to it).
func (s *State) IsReadOnlyTranscript() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.subagent != nil || s.SchedulerRun
}

// GetSkills returns the loaded skills.
func (s *State) GetSkills() []*skills.Skill {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Skills
}

// GetMCPClients returns the connected MCP clients.
func (s *State) GetMCPClients() []*mcp.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	clients := make([]*mcp.Client, 0, len(s.configuredMCPClients)+len(s.sessionMCPClients))
	clients = append(clients, s.configuredMCPClients...)
	clients = append(clients, s.sessionMCPClients...)
	return clients
}

func (s *State) addConfiguredMCPClient(client *mcp.Client) {
	if client == nil {
		return
	}
	s.mu.Lock()
	if s.mcpClosed {
		s.mu.Unlock()
		_ = client.Close()
		return
	}
	s.configuredMCPClients = append(s.configuredMCPClients, client)
	s.mu.Unlock()
}

// RememberSessionMCPDeclaration records a client-supplied MCP declaration so a
// child session spawned from this one can redial the same server.
func (s *State) RememberSessionMCPDeclaration(srv config.MCPServerConfig) {
	s.mu.Lock()
	s.sessionMCPDecls = append(s.sessionMCPDecls, srv)
	s.mu.Unlock()
}

// SessionMCPDeclarations returns a copy of the client-supplied MCP
// declarations this session dialed.
func (s *State) SessionMCPDeclarations() []config.MCPServerConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]config.MCPServerConfig, len(s.sessionMCPDecls))
	copy(out, s.sessionMCPDecls)
	return out
}

// SubagentMeta describes a child session spawned by another session: who
// spawned it, which pool task represents it, how deep it sits, and what role
// and tool set the runtime gave it.
type SubagentMeta struct {
	// Name is the subagent definition name.
	Name string
	// Builtin marks a built-in definition; it is not persisted.
	Builtin bool
	// ParentSessionID is the session whose turn spawned this child; the pool
	// task representing the child lives under that session.
	ParentSessionID string
	// TaskID is the background task id of the run.
	TaskID string
	// Depth is the nesting level: 1 for a child of an ordinary session.
	Depth int
	// MaxTurns caps the child's ReAct rounds; 0 uses the configured default.
	MaxTurns int
	// Role is the definition body the child's system prompt carries. Not
	// persisted: a restored child is a read-only transcript.
	Role string
	// Tools is the effective tool set the child may call. Not persisted.
	Tools []string
	// AllowSkills is the effective allowlist for this run. Nil is unrestricted.
	// Not persisted: the next run resolves its policy against the current definition.
	AllowSkills []string
	// SkillsOverride is persisted, including an explicit empty list.
	SkillsOverride []string
	// ProjectMCPTools is non-nil on delegated projects, even if no server is allowed.
	ProjectMCPTools []string
	// Spawns is the spawn allowlist the child's definition declared: the
	// names this session itself may delegate to, including at
	// subagents.max_depth. Not persisted.
	Spawns []string
	// Kind marks a child whose tools or prompt the runtime shapes of its own
	// accord (SubagentKindMemory, SubagentKindGoalVerifier); empty for an
	// ordinary spawn_agent child. The tool registration, the system flag
	// of the task and the manager's shortcuts key on it. Not persisted.
	Kind string
	// PromptTemplate, when set, is the system prompt template source a system
	// child renders instead of the mode template. Not persisted.
	PromptTemplate string
	// MaxTokens clamps the child's completion size; 0 keeps the model's own
	// bound. Not persisted.
	MaxTokens int
	// FallbackModels are the models[].model ids the child's provider moves to
	// when the one before them fails before answering. Not persisted.
	FallbackModels []string
	// Scheduler is set when the child is a run the scheduler started rather
	// than a delegate a model spawned: the job it belongs to, and how the run
	// was triggered. Persisted, so a transcript read from disk still says
	// which job it was.
	Scheduler *SchedulerRunMeta
}

// SkillAllowlist returns the run's effective allowlist, or nil for an unrestricted
// session. System children never have skills. The returned list is read-only.
func (m *SubagentMeta) SkillAllowlist() []string {
	if m == nil {
		return nil
	}
	if m.Kind != "" {
		return []string{}
	}
	return m.AllowSkills
}

// SchedulerRunMeta is the origin of a scheduled run.
type SchedulerRunMeta struct {
	// JobID is the scheduler job (the basename of its *.md file).
	JobID string
	// Workspace is the canonical workspace of a project job; empty for a
	// user job.
	Workspace string
	// Trigger is "cron" for a run the tick started, "manual" for one asked
	// for through the API or a tool.
	Trigger string
	// FireSlot is the UTC minute the cron fire was committed for; zero for a
	// manual run.
	FireSlot time.Time
}

// clone copies the origin so a caller never shares a pointer with the state.
func (m *SchedulerRunMeta) clone() *SchedulerRunMeta {
	if m == nil {
		return nil
	}
	out := *m
	return &out
}

// SubagentKindMemory is the Kind of the child spawned under the bundled
// memory definition: the agent package registers the six coddy_memory_*
// tools for it and renders its own prompt template.
const SubagentKindMemory = "memory"

// SubagentKindGoalVerifier is the Kind of the goal verifier, the child the
// session supervisor starts to confirm a met goal against the workspace
// (internal/agent/goal_verifier.go).
const SubagentKindGoalVerifier = "goal-verifier"

// SetSubagentMeta marks the session as a child run. It does not persist by
// itself: the manager saves the state right after building it.
func (s *State) SetSubagentMeta(meta SubagentMeta) {
	meta.Tools = append([]string(nil), meta.Tools...)
	meta.AllowSkills = slices.Clone(meta.AllowSkills)
	meta.SkillsOverride = slices.Clone(meta.SkillsOverride)
	meta.ProjectMCPTools = slices.Clone(meta.ProjectMCPTools)
	meta.Spawns = append([]string(nil), meta.Spawns...)
	meta.FallbackModels = append([]string(nil), meta.FallbackModels...)
	meta.Scheduler = meta.Scheduler.clone()
	s.mu.Lock()
	s.subagent = &meta
	s.mu.Unlock()
}

// SetSubagentTools replaces the child's effective tool set. The manager calls
// it for a run whose set is decided only once its MCP clients are up, before
// the run's turn starts.
func (s *State) SetSubagentTools(tools []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subagent == nil {
		return
	}
	s.subagent.Tools = append([]string(nil), tools...)
}

// Subagent returns a copy of the child-run metadata, or nil for an ordinary
// session.
func (s *State) Subagent() *SubagentMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.subagent == nil {
		return nil
	}
	out := *s.subagent
	out.Tools = append([]string(nil), s.subagent.Tools...)
	out.AllowSkills = slices.Clone(s.subagent.AllowSkills)
	out.SkillsOverride = slices.Clone(s.subagent.SkillsOverride)
	out.ProjectMCPTools = slices.Clone(s.subagent.ProjectMCPTools)
	out.Spawns = append([]string(nil), s.subagent.Spawns...)
	out.FallbackModels = append([]string(nil), s.subagent.FallbackModels...)
	out.Scheduler = s.subagent.Scheduler.clone()
	return &out
}

// supersede marks the state as replaced in the live map by another state of
// the same session, which owns the bundle from now on.
func (s *State) supersede() { s.superseded.Store(true) }

// IsSubagentRun reports whether this session is a child spawned by another
// session, and therefore a read-only transcript for everyone but its own run.
func (s *State) IsSubagentRun() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.subagent != nil
}

// AddSessionMCPClient attaches a client-supplied MCP connection to the session.
// Unlike the configured ones it survives a settings reload, because only the
// ACP client that opened the session can recreate it.
func (s *State) AddSessionMCPClient(client *mcp.Client) {
	if client == nil {
		return
	}
	s.mu.Lock()
	if s.mcpClosed {
		s.mu.Unlock()
		_ = client.Close()
		return
	}
	s.sessionMCPClients = append(s.sessionMCPClients, client)
	s.mu.Unlock()
}

// replaceConfiguredMCPClients atomically swaps hot-reloaded config clients and
// gives the previous ones back without disturbing ACP session-provided clients.
// The configured clients are leases on the manager's shared servers, so a
// server the new set still names keeps its process: the new lease was taken
// before the old one goes. A session torn down while the new servers were
// still being dialed keeps none of them, so the reload cannot orphan a lease.
func (s *State) replaceConfiguredMCPClients(clients []*mcp.Client) {
	s.mu.Lock()
	if s.mcpClosed {
		s.mu.Unlock()
		for _, client := range clients {
			_ = client.Close()
		}
		return
	}
	s.cancelBackgroundMCPLocked()
	// The record of the background connect no longer describes what the
	// session runs: a surface that adopts the session from now on shows no
	// connect notices rather than stale ones.
	s.mcpConnectRecorded = false
	s.mcpConnect = MCPConnectUpdate{}
	previous := s.configuredMCPClients
	s.configuredMCPClients = append([]*mcp.Client(nil), clients...)
	s.mu.Unlock()
	for _, client := range previous {
		_ = client.Close()
	}
}

// markMCPReloadPending parks a configured-MCP reload for a session whose turn
// lock is currently held. A closed session drops it: there is nothing left to
// reload.
func (s *State) markMCPReloadPending() {
	s.mu.Lock()
	if !s.mcpClosed {
		s.mcpReloadPending = true
	}
	s.mu.Unlock()
}

// hasPendingMCPReload reports whether a parked reload or a parked server is
// waiting, without clearing it. It lets the turn-lock release skip the lock
// dance on the common path where nothing is parked.
func (s *State) hasPendingMCPReload() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mcpReloadPending || len(s.mcpServersPending) > 0
}

// hasPendingMCPServers reports whether single servers are parked for the
// session's next turn, without clearing them.
func (s *State) hasPendingMCPServers() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.mcpServersPending) > 0
}

// deferConfiguredMCP marks the configured MCP servers as not started yet.
func (s *State) deferConfiguredMCP() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.mcpClosed {
		s.mcpDeferred = true
	}
}

// configuredMCPDeferred reports whether the configured MCP servers still wait
// for the session's first turn.
func (s *State) configuredMCPDeferred() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mcpDeferred
}

// takeDeferredConfiguredMCP clears the mark and reports whether it was set, so
// exactly one turn starts the servers.
func (s *State) takeDeferredConfiguredMCP() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	deferred := s.mcpDeferred
	s.mcpDeferred = false
	return deferred
}

// markMCPServerPending parks one configured server for reconciliation. A
// closed session drops it: there is nothing left to reconcile.
func (s *State) markMCPServerPending(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mcpClosed {
		return
	}
	if s.mcpServersPending == nil {
		s.mcpServersPending = make(map[string]struct{})
	}
	s.mcpServersPending[name] = struct{}{}
}

// takeMCPServersPending clears the parked servers and returns their names in
// order, so exactly one of several racing drainers reconciles them.
func (s *State) takeMCPServersPending() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.mcpServersPending))
	for name := range s.mcpServersPending {
		names = append(names, name)
	}
	s.mcpServersPending = nil
	sort.Strings(names)
	return names
}

// recordMCPDial keeps the record of the configured servers that did not
// answer in time after one of them was dialed (Manager.noteConfiguredDial):
// an answer clears the server, and a dial that ended in errMCPNoAnswer keeps
// it for one more try the first time (retry) and gives up the second
// (gaveUp). Any other failure leaves the record as it is.
func (s *State) recordMCPDial(name string, err error) (retry, gaveUp bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordMCPDialLocked(name, err)
}

// recordMCPDialLocked is recordMCPDial for a caller that holds s.mu.
func (s *State) recordMCPDialLocked(name string, err error) (retry, gaveUp bool) {
	if err == nil {
		delete(s.mcpNoAnswer, name)
		delete(s.mcpServersRetry, name)
		return false, false
	}
	if !errors.Is(err, errMCPNoAnswer) || s.mcpClosed {
		return false, false
	}
	if _, seen := s.mcpNoAnswer[name]; seen {
		return false, true
	}
	if s.mcpNoAnswer == nil {
		s.mcpNoAnswer = make(map[string]struct{})
	}
	if s.mcpServersRetry == nil {
		s.mcpServersRetry = make(map[string]struct{})
	}
	s.mcpNoAnswer[name] = struct{}{}
	s.mcpServersRetry[name] = struct{}{}
	return true, false
}

// clearMCPNoAnswer forgets that the server did not answer in time: it
// answered, or its switch or trust changed.
func (s *State) clearMCPNoAnswer(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.mcpNoAnswer, name)
	delete(s.mcpServersRetry, name)
}

// resetMCPNoAnswer forgets every server that did not answer in time and
// every one more try waiting, before a reload dials the configuration
// afresh.
func (s *State) resetMCPNoAnswer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mcpNoAnswer = nil
	s.mcpServersRetry = nil
}

// moveMCPRetriesToPending hands the servers waiting for their one more try
// to the parked set a turn's start dials.
func (s *State) moveMCPRetriesToPending() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.mcpServersRetry) == 0 || s.mcpClosed {
		return
	}
	if s.mcpServersPending == nil {
		s.mcpServersPending = make(map[string]struct{})
	}
	for name := range s.mcpServersRetry {
		s.mcpServersPending[name] = struct{}{}
	}
	s.mcpServersRetry = nil
}

// configuredMCPClientDeclared reports whether a configured server of that name
// is connected to the session, and the fingerprint of the declaration it was
// started from.
func (s *State) configuredMCPClientDeclared(name string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, client := range s.configuredMCPClients {
		if client.Name() == name {
			return client.Declared(), true
		}
	}
	return "", false
}

// configuredMCPClientsSnapshot returns the session's configured clients.
func (s *State) configuredMCPClientsSnapshot() []*mcp.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]*mcp.Client(nil), s.configuredMCPClients...)
}

// endedConfiguredMCPServers names the configured servers whose connection
// ended under the session: the server exited or dropped the connection.
func (s *State) endedConfiguredMCPServers() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var names []string
	for _, client := range s.configuredMCPClients {
		if !client.Alive() {
			names = append(names, client.Name())
		}
	}
	return names
}

// closeConfiguredMCPClient disconnects one configured server from the session,
// leaving every other client connected. The client is a lease on a shared
// server: the server stops once no session holds it and the process does not
// keep it.
func (s *State) closeConfiguredMCPClient(name string) {
	s.mu.Lock()
	kept := make([]*mcp.Client, 0, len(s.configuredMCPClients))
	var closing []*mcp.Client
	for _, client := range s.configuredMCPClients {
		if client.Name() == name {
			closing = append(closing, client)
			continue
		}
		kept = append(kept, client)
	}
	s.configuredMCPClients = kept
	s.mu.Unlock()
	for _, client := range closing {
		_ = client.Close()
	}
}

// setPendingReadyNotify parks session updates until the response that first
// tells the client this session id has been written.
func (s *State) setPendingReadyNotify(notify func()) {
	s.mu.Lock()
	s.pendingReadyNotify = notify
	s.mu.Unlock()
}

// takePendingReadyNotify atomically clears and returns the parked updates, so
// they are published exactly once.
func (s *State) takePendingReadyNotify() func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	notify := s.pendingReadyNotify
	s.pendingReadyNotify = nil
	return notify
}

// takeMCPReloadPending atomically clears the parked-reload flag and reports
// whether it was set, so exactly one of several racing drainers applies it.
func (s *State) takeMCPReloadPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.mcpReloadPending
	s.mcpReloadPending = false
	return pending
}

// GetMCPToolFilter builds the current MCP tool filter. Without a factory the
// filter allows everything (ACP-supplied servers, tests).
func (s *State) GetMCPToolFilter() func(server, tool string) bool {
	s.mu.RLock()
	factory := s.MCPFilterFactory
	s.mu.RUnlock()
	if factory == nil {
		return func(string, string) bool { return true }
	}
	return factory()
}

// SetPersistHook registers a callback after state that is written to disk changes.
func (s *State) SetPersistHook(fn func()) {
	s.mu.Lock()
	s.persist = fn
	s.mu.Unlock()
}

func (s *State) touchPersist() {
	s.mu.RLock()
	fn := s.persist
	s.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// SetMode updates the session mode (accepts string for interface compatibility).
func (s *State) SetMode(mode string) {
	s.mu.Lock()
	s.Mode = Mode(mode)
	s.mu.Unlock()
	s.bumpSettingsRevision()
	s.touchPersist()
}

// GetMode returns the current mode as a string.
func (s *State) GetMode() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return string(s.Mode)
}

// SetPermissionMode updates the session-level permission mode override.
func (s *State) SetPermissionMode(mode string) {
	s.mu.Lock()
	s.PermissionMode = mode
	s.mu.Unlock()
	s.bumpSettingsRevision()
	s.touchPersist()
}

// RestorePermissionModeWithoutPersist puts back the permission mode a
// session.json recorded for the session, ignoring a value that is not a
// permission mode, so a damaged file falls back to the default of new
// sessions.
func (s *State) RestorePermissionModeWithoutPersist(mode string) {
	switch mode = strings.ToLower(strings.TrimSpace(mode)); mode {
	case config.PermModeAsk, config.PermModeAcceptEdits, config.PermModeBypass:
	default:
		mode = ""
	}
	s.mu.Lock()
	s.PermissionMode = mode
	s.mu.Unlock()
	s.bumpSettingsRevision()
}

// GetPermissionMode returns the session-level permission mode override (empty = use config default).
func (s *State) GetPermissionMode() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.PermissionMode
}

// GetSelectedModelID returns the session model override, or empty if defaults apply.
func (s *State) GetSelectedModelID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SelectedModelID
}

// SetSelectedModelID sets the session model override (empty to use config defaults per mode).
func (s *State) SetSelectedModelID(id string) {
	s.mu.Lock()
	s.SelectedModelID = id
	s.mu.Unlock()
	s.bumpSettingsRevision()
	s.touchPersist()
}

// GetHookContext returns the context SessionStart hooks handed to the session.
func (s *State) GetHookContext() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.HookContext
}

// SetHookContext replaces the SessionStart hook context and persists it.
func (s *State) SetHookContext(text string) {
	s.mu.Lock()
	s.HookContext = strings.TrimSpace(text)
	s.mu.Unlock()
	s.touchPersist()
}

// RestoreHookContextWithoutPersist sets the hook context from disk (session load).
func (s *State) RestoreHookContextWithoutPersist(text string) {
	s.mu.Lock()
	s.HookContext = strings.TrimSpace(text)
	s.mu.Unlock()
}

// GetSelectedReasoning returns the session reasoning override, or empty.
func (s *State) GetSelectedReasoning() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SelectedReasoning
}

// SetSelectedReasoning sets the session reasoning override (empty to use the model default).
func (s *State) SetSelectedReasoning(level string) {
	s.mu.Lock()
	s.SelectedReasoning = level
	s.mu.Unlock()
	s.bumpSettingsRevision()
	s.touchPersist()
}

// GetSelectedToolset returns the toolset the session picked, or empty.
func (s *State) GetSelectedToolset() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SelectedToolset
}

// SetSelectedToolset stores the session's pick of a toolset: a preset by
// name, "default" for none, "" to follow the session's model again.
func (s *State) SetSelectedToolset(name string) {
	s.mu.Lock()
	s.SelectedToolset = name
	s.mu.Unlock()
	s.bumpSettingsRevision()
	s.touchPersist()
}

// EffectiveToolset is the toolset choice the session's next request is built
// with: the running turn's own (--once, --count=N), else the session's pick;
// "" when neither picked one, which follows the model (config.ResolveToolset).
func (s *State) EffectiveToolset() string {
	if turn := s.TurnSetting(SettingToolset); turn != "" {
		return turn
	}
	return s.GetSelectedToolset()
}

// EffectiveReasoning returns the reasoning level for LLM calls for this session.
// Returns empty when the effective model has no reasoning support. The running
// turn's own level wins, then the session's selection when the model offers it
// ("off" included where the provider can turn thinking off), then the model's
// default level.
func (s *State) EffectiveReasoning(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	ent := cfg.FindModelEntry(s.EffectiveModelID(cfg))
	if ent == nil {
		return ""
	}
	choices := cfg.ReasoningChoicesFor(ent)
	if len(choices) == 0 {
		return ""
	}
	if turn := s.TurnSetting(SettingReasoning); turn != "" {
		if turn == config.ReasoningDefault {
			return cfg.DefaultReasoningLevelFor(ent)
		}
		if containsLevel(choices, turn) {
			return turn
		}
	}
	s.mu.RLock()
	sel := strings.TrimSpace(s.SelectedReasoning)
	s.mu.RUnlock()
	if containsLevel(choices, sel) {
		return sel
	}
	return cfg.DefaultReasoningLevelFor(ent)
}

// ContextWindow resolves the context window of the session's effective model:
// its max_context_tokens, then the window its provider's model listing
// reported to the manager that owns the session, then
// config.DefaultContextWindowTokens. It is the window GET /v1/models hands the
// web UI for the same model. tokens is 0 when the model is not configured.
func (s *State) ContextWindow(cfg *config.Config) (tokens int, source string) {
	if s == nil || cfg == nil {
		return 0, ""
	}
	return resolveContextWindow(cfg, s.EffectiveModelID(cfg), s.contextWindows)
}

// EffectiveModelID returns the model id used for LLM calls for this session.
func (s *State) EffectiveModelID(cfg *config.Config) string {
	// The running turn's own model wins while the configuration still knows it.
	if turn := s.TurnSetting(SettingModel); turn != "" && cfg != nil && cfg.FindChatModel(turn) != nil {
		return turn
	}
	s.mu.RLock()
	sel := s.SelectedModelID
	s.mu.RUnlock()
	return ResolveModelID(cfg, sel)
}

// ResolveModelID is the model a session selecting this one runs on: the selection
// when the config knows it, the config's agent model when nothing is selected. A
// caller that names what a session will run before the session exists (the row of a
// scheduled run) asks here, so it names the same model the session then picks.
func ResolveModelID(cfg *config.Config, selected string) string {
	if sel := strings.TrimSpace(selected); sel != "" {
		return normalizeModelID(cfg, sel)
	}
	return normalizeModelID(cfg, strings.TrimSpace(cfg.Agent.Model))
}

// ResolveReasoningLevel is the reasoning level a session running modelID at the
// selected level calls its model with: the selection when the model offers it,
// the model's default level otherwise, "" when the model offers none. Like
// ResolveModelID it is for a caller that names a run's level before the run's
// session exists (the row of a subagent or a scheduled run), so the row says
// what EffectiveReasoning then picks.
func ResolveReasoningLevel(cfg *config.Config, modelID, selected string) string {
	if cfg == nil {
		return ""
	}
	ent := cfg.FindModelEntry(ResolveModelID(cfg, modelID))
	if ent == nil {
		return ""
	}
	choices := cfg.ReasoningChoicesFor(ent)
	if len(choices) == 0 {
		return ""
	}
	if sel := strings.TrimSpace(selected); containsLevel(choices, sel) {
		return sel
	}
	return cfg.DefaultReasoningLevelFor(ent)
}

func normalizeModelID(cfg *config.Config, id string) string {
	if id == "" {
		return ""
	}
	if cfg.FindChatModel(id) != nil || len(cfg.Models) == 0 {
		return id
	}
	if models := cfg.ChatModels(); len(models) > 0 {
		return models[0].Model
	}
	return ""
}

// AddMessage appends a message to the conversation history. A row stored
// while the session's goal is active carries the goal's id (llm.Message.Goal).
func (s *State) AddMessage(msg llm.Message) {
	s.mu.Lock()
	placePendingArtifacts(s.Messages, &msg)
	s.stampGoalLocked(&msg)
	s.Messages = append(s.Messages, msg)
	s.markMessagesAppended()
	s.mu.Unlock()
	s.touchPersist()
	// The title derived from the first user message appears with it: this is
	// the moment a conversation nobody named gets its name.
	s.notifyTitleIfChanged()
}

// markMessagesAppended records that messages were added at the end and nothing
// else moved. Callers hold s.mu.
func (s *State) markMessagesAppended() { s.msgRev++ }

// markMessagesEdited records a change that is not a plain append: an existing
// message was rewritten, or the history was replaced wholesale. Callers hold
// s.mu.
func (s *State) markMessagesEdited() { s.msgRev++; s.msgEditRev++ }

// statePersistIDs hands out process-local identities for live State instances.
var statePersistIDs atomic.Uint64

// RuntimeID distinguishes live instances without using or retaining the session ID.
func (s *State) RuntimeID() uint64 {
	s.persistOnce.Do(func() { s.persistID = statePersistIDs.Add(1) })
	return s.persistID
}

// MessagesForPersist returns the history together with the two revisions and
// this State's identity, read under one lock so a store cannot pair a history
// with revisions from either side of a concurrent change.
//
// The copy is deep where a message can still be changed underneath it: a
// PlanDocument is a pointer, and an in-place plan edit would otherwise rewrite
// content this snapshot is already encoding, pairing it with the revision from
// before the edit.
func (s *State) MessagesForPersist() (msgs []llm.Message, rev, editRev, id uint64, rewriteID string) {
	id = s.RuntimeID()
	s.mu.RLock()
	defer s.mu.RUnlock()
	msgs = make([]llm.Message, len(s.Messages))
	copy(msgs, s.Messages)
	for i := range msgs {
		if pd := msgs[i].PlanDocument; pd != nil {
			snapshot := *pd
			msgs[i].PlanDocument = &snapshot
		}
	}
	return msgs, s.msgRev, s.msgEditRev, id, s.historyRewriteID
}

// GetMessages returns a copy of the message history. The copy is shallow: a
// message's PlanDocument is the same object the session holds, so a caller
// must treat what it gets back as read-only. Changing it would change the
// session's history without moving the revisions persistence reads, and the
// change would not reach disk. MessagesForPersist is the deep variant.
func (s *State) GetMessages() []llm.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	msgs := make([]llm.Message, len(s.Messages))
	copy(msgs, s.Messages)
	return msgs
}

// MessagesRev is the revision of the message history: it moves on every append and
// every edit. A client that loaded the history at one revision holds everything a
// stream frame written before it described.
func (s *State) MessagesRev() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.msgRev
}

// MessagesWithRev returns a copy of the history with the revision it reflects, read
// under one lock so the two cannot come from either side of a change.
func (s *State) MessagesWithRev() ([]llm.Message, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	msgs := make([]llm.Message, len(s.Messages))
	copy(msgs, s.Messages)
	return msgs, s.msgRev
}

// GetAgentMemory returns session memory text for prompt templates.
func (s *State) GetAgentMemory() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.AgentMemory
}

// SetAgentMemory sets session notes included in rendered system prompts.
func (s *State) SetAgentMemory(text string) {
	s.mu.Lock()
	s.AgentMemory = text
	s.mu.Unlock()
	s.touchPersist()
}

// ConversationTitle returns the pinned title, or the one derived from the
// first user message (the value session.json records).
func (s *State) ConversationTitle() string {
	return persistedConversationTitle(s)
}

// ConversationTitleFromMessages is ConversationTitle for a full history snapshot
// the caller already holds, avoiding a second copy of the messages.
func (s *State) ConversationTitleFromMessages(msgs []llm.Message) string {
	if p := strings.TrimSpace(s.GetTitlePinned()); p != "" {
		return p
	}
	return titleFromMessages(msgs)
}

// GetTitlePinned returns the user-pinned session title shown in snapshots, if any.
func (s *State) GetTitlePinned() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.TitlePinned
}

// SetTitlePinned sets the pinned title and persists session metadata when a store is attached.
func (s *State) SetTitlePinned(text string) {
	_ = s.ReplaceTitlePinned(text)
}

// ReplaceTitlePinned sets the pinned title and reports whether it moved. A
// caller that has to say what a write changed gets the answer from the write
// itself rather than reading the field first, which would be a different value
// by the time it wrote.
func (s *State) ReplaceTitlePinned(text string) bool {
	next := strings.TrimSpace(text)
	s.mu.Lock()
	s.filingTitleRev++
	changed := s.TitlePinned != next
	generated := s.titlePinnedGenerated
	s.titlePinnedGenerated = false
	if !changed {
		s.mu.Unlock()
		if generated {
			s.touchPersist()
		}
		return false
	}
	s.TitlePinned = next
	s.mu.Unlock()
	s.touchPersist()
	s.notifyTitleIfChanged()
	return true
}

// SetTitlePinnedIfUnset names the session only while it has no pinned title of
// its own, and answers the title it carries afterwards with whether this call
// wrote it. "Name it unless it has a name" is one step on purpose: the caller
// is the suggestion a describe call made seconds ago, racing whoever named the
// session in the meantime, and a read followed by a write is exactly the race
// it is trying to avoid.
func (s *State) SetTitlePinnedIfUnset(text string) (title string, written bool) {
	next := strings.TrimSpace(text)
	s.mu.Lock()
	s.filingTitleRev++
	if existing := strings.TrimSpace(s.TitlePinned); existing != "" {
		s.mu.Unlock()
		return existing, false
	}
	if s.TitlePinned == next {
		s.mu.Unlock()
		return next, false
	}
	s.TitlePinned = next
	s.titlePinnedGenerated = false
	s.mu.Unlock()
	s.touchPersist()
	s.notifyTitleIfChanged()
	return next, true
}

// SetTitlePinnedWithoutPersist restores pinned title from disk without writing.
func (s *State) SetTitlePinnedWithoutPersist(text string) {
	s.mu.Lock()
	if s.TitlePinned != strings.TrimSpace(text) {
		s.filingTitleRev++
	}
	s.TitlePinned = strings.TrimSpace(text)
	s.titlePinnedGenerated = false
	s.mu.Unlock()
}

func (s *State) setTitlePinnedGeneratedWithoutPersist(generated bool) {
	s.mu.Lock()
	s.titlePinnedGenerated = generated
	s.mu.Unlock()
}

func (s *State) titlePinnedGeneratedForPersist() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.titlePinnedGenerated
}

// SetTitleNotifier installs what a change of the listed title calls once the
// state lock is released: the manager publishes it (manager.go).
func (s *State) SetTitleNotifier(fn func(title string)) {
	s.mu.Lock()
	s.titleNotify = fn
	s.mu.Unlock()
}

// ArmTitleNotify lets title changes reach the client and announces the title
// the session carries right now, once. Everything before this was a change to
// a session the client had not registered yet, so announcing it would have
// been an update for a session id the client did not know; a session nobody
// has named announces nothing here and is named by its first message instead.
func (s *State) ArmTitleNotify() {
	s.titlePublishMu.Lock()
	defer s.titlePublishMu.Unlock()
	s.mu.Lock()
	s.titleArmed = true
	next := s.effectiveTitleLocked()
	s.titleLast = next
	fn := s.titleNotify
	s.mu.Unlock()
	if next != "" && fn != nil {
		fn(next)
	}
}

// notifyTitleIfChanged publishes the title the session is listed under when it
// has moved since the client last heard it. Callers run it after the write
// that could have moved it, outside the lock that write took.
func (s *State) notifyTitleIfChanged() {
	// Held across the read and the send together, so a rename landing while
	// the ready announcement of ArmTitleNotify is in flight cannot publish
	// ahead of it and be overwritten by the older name.
	s.titlePublishMu.Lock()
	defer s.titlePublishMu.Unlock()
	s.mu.Lock()
	fn := s.titleNotify
	if !s.titleArmed || fn == nil {
		s.mu.Unlock()
		return
	}
	next := s.effectiveTitleLocked()
	if next == s.titleLast {
		s.mu.Unlock()
		return
	}
	s.titleLast = next
	s.mu.Unlock()
	fn(next)
}

// effectiveTitleLocked is the title the session is listed under: the pinned
// one when there is one, else the one derived from the first user message.
// Callers hold s.mu.
func (s *State) effectiveTitleLocked() string {
	if p := strings.TrimSpace(s.TitlePinned); p != "" {
		return p
	}
	return titleFromMessages(s.Messages)
}

// GetTags returns a copy of the session tags, so a caller cannot reach back
// into the state through the slice it was handed.
func (s *State) GetTags() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.Tags) == 0 {
		return nil
	}
	return append([]string(nil), s.Tags...)
}

// SetTags replaces the session tags and persists metadata when a store is
// attached. The values are normalized here, so nothing downstream has to
// wonder which spelling reached it. Writing the set it already has changes
// nothing and costs no write.
func (s *State) SetTags(tags []string) {
	_, _ = s.ReplaceTags(tags)
}

// ReplaceTags stores the whole set and answers what the session carries
// afterwards, with whether this call moved it.
func (s *State) ReplaceTags(tags []string) (stored []string, changed bool) {
	next := NormalizeTags(tags)
	s.mu.Lock()
	s.filingTagsRev++
	if slices.Equal(s.Tags, next) {
		s.mu.Unlock()
		return append([]string(nil), next...), false
	}
	s.Tags = next
	s.mu.Unlock()
	s.touchPersist()
	return append([]string(nil), next...), true
}

// UpdateTags adds and removes labels around the ones the session already
// carries, and answers the set it holds afterwards. The merge happens under the
// lock: "keep the rest" is the whole promise of an add, and a caller that reads
// the tags, merges and writes them back drops whatever another surface filed in
// between - which is the one thing this shape of call is for.
func (s *State) UpdateTags(add, remove []string) (stored []string, changed bool) {
	s.mu.Lock()
	s.filingTagsRev++
	next := MergeTags(s.Tags, add, remove)
	if slices.Equal(s.Tags, next) {
		s.mu.Unlock()
		return append([]string(nil), next...), false
	}
	s.Tags = next
	s.mu.Unlock()
	s.touchPersist()
	return append([]string(nil), next...), true
}

// SetTagsWithoutPersist restores tags from disk without writing.
func (s *State) SetTagsWithoutPersist(tags []string) {
	next := NormalizeTags(tags)
	s.mu.Lock()
	if !slices.Equal(s.Tags, next) {
		s.filingTagsRev++
	}
	s.Tags = next
	s.mu.Unlock()
}

// GetArchived reports whether the session was put aside.
func (s *State) GetArchived() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Archived
}

// GetArchivedAt returns when the session was archived, empty while it is not.
func (s *State) GetArchivedAt() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ArchivedAt
}

// ArchiveState returns the flag and its stamp together. They are one fact, and
// a writer that reads them under two locks can be caught between the two halves
// of a change - persisting "archived with no stamp", or a stamp on a session
// that is no longer archived.
func (s *State) ArchiveState() (archived bool, at string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Archived, s.ArchivedAt
}

// SetArchived moves the session in or out of the archive and persists metadata
// when a store is attached. The stamp is taken on the way in and cleared on the
// way out; archiving a session that is already archived leaves the original
// stamp standing, because that is when it was put aside.
func (s *State) SetArchived(archived bool) {
	s.mu.Lock()
	if s.Archived == archived {
		// Already where it is being put: nothing to write, and in particular no
		// new stamp - when it was put aside is when it was put aside.
		s.mu.Unlock()
		return
	}
	if archived {
		s.Archived = true
		s.ArchivedAt = time.Now().UTC().Format(time.RFC3339Nano)
	} else {
		s.Archived, s.ArchivedAt = false, ""
	}
	s.mu.Unlock()
	s.touchPersist()
}

// SetArchivedWithoutPersist restores the archive flag and its stamp from disk
// without writing.
func (s *State) SetArchivedWithoutPersist(archived bool, at string) {
	s.mu.Lock()
	s.Archived = archived
	if archived {
		s.ArchivedAt = strings.TrimSpace(at)
	} else {
		s.ArchivedAt = ""
	}
	s.mu.Unlock()
}

// PinState returns the pin flag and its stamp together, for the same reason
// ArchiveState does: they are one fact and a writer must not catch half of it.
func (s *State) PinState() (pinned bool, at string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Pinned, s.PinnedAt
}

// PinPlacement returns the pin, its stamp and its hand-placed rank together:
// three halves of one fact, for the same reason ArchiveState returns two.
func (s *State) PinPlacement() (pinned bool, at string, rank int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Pinned, s.PinnedAt, s.PinnedRank
}

// SetPinnedRank records where among the pins the operator dragged this one.
// It means nothing for a session that is not pinned, so it is ignored there.
func (s *State) SetPinnedRank(rank int) {
	s.mu.Lock()
	if !s.Pinned || s.PinnedRank == rank {
		s.mu.Unlock()
		return
	}
	s.PinnedRank = rank
	s.mu.Unlock()
	s.touchPersist()
}

// SetPinned keeps the session at the top of every listing, or lets it back into
// the order. Pinning a pinned session changes nothing and costs no write, and
// in particular leaves the original stamp standing.
func (s *State) SetPinned(pinned bool) {
	s.mu.Lock()
	if s.Pinned == pinned {
		s.mu.Unlock()
		return
	}
	if pinned {
		s.Pinned = true
		s.PinnedAt = time.Now().UTC().Format(time.RFC3339Nano)
	} else {
		// Unpinning forgets the placement too: pinning again is a new pin, and
		// a new pin goes where new pins go rather than to a seat it once had.
		s.Pinned, s.PinnedAt, s.PinnedRank = false, "", 0
	}
	s.mu.Unlock()
	s.touchPersist()
}

// SetPinnedWithoutPersist restores the pin, its stamp and its rank from disk.
func (s *State) SetPinnedWithoutPersist(pinned bool, at string, rank int) {
	s.mu.Lock()
	s.Pinned = pinned
	if pinned {
		s.PinnedAt, s.PinnedRank = strings.TrimSpace(at), rank
	} else {
		s.PinnedAt, s.PinnedRank = "", 0
	}
	s.mu.Unlock()
}

// GetOrigin returns the surface that started the session, empty for a session
// a person opened on this host.
func (s *State) GetOrigin() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Origin
}

// SetOrigin records the surface that started the session and persists metadata
// when a store is attached. It is written once, by the surface that created the
// session: a conversation does not change where it came from, and a later
// writer must not relabel somebody else's chat.
//
// An empty origin means "not recorded" rather than "opened on this host", which
// is also what every bundle stored before the field existed carries. That is why
// the guard here cannot be the whole protection: a caller stamps a session only
// when it is the one creating it (see the Telegram gateway's ensureSession),
// and this guard catches the repeat calls that follow.
func (s *State) SetOrigin(origin string) {
	s.mu.Lock()
	if strings.TrimSpace(s.Origin) != "" {
		s.mu.Unlock()
		return
	}
	s.Origin = strings.TrimSpace(origin)
	s.mu.Unlock()
	s.touchPersist()
}

// SetOriginWithoutPersist restores the origin from disk without writing.
func (s *State) SetOriginWithoutPersist(origin string) {
	s.mu.Lock()
	s.Origin = strings.TrimSpace(origin)
	s.mu.Unlock()
}

// SetPendingPlanContext sets design plan text for the agent turn about to
// start, and stores it in the session bundle beside the permission gate. That
// turn can stop on a permission prompt and be continued after the process has
// been restarted, and the continuation renders the same system prompt.
func (s *State) SetPendingPlanContext(text string) {
	s.mu.Lock()
	s.pendingPlanContext = strings.TrimSpace(text)
	text = s.pendingPlanContext
	dir := strings.TrimSpace(s.SessionDir)
	s.mu.Unlock()
	if dir == "" {
		return
	}
	if text == "" {
		_ = ClearPendingPlanContext(dir)
		return
	}
	_ = WritePendingPlanContext(dir, text)
}

// PendingPlanContext returns the hand-off of the turn in flight without
// consuming it. Reading it destructively is what used to lose it: the first
// system prompt of the turn took it, and everything rendered after a permission
// prompt - a rebuild after compaction, the continuation the user's answer
// starts - carried on without it. ClearPendingPlanContext releases it once the
// turn is really over.
func (s *State) PendingPlanContext() string {
	s.mu.RLock()
	out := s.pendingPlanContext
	dir := strings.TrimSpace(s.SessionDir)
	s.mu.RUnlock()
	if out != "" || dir == "" {
		return out
	}
	// Nothing in memory: this process did not start the turn. The bundle did.
	return ReadPendingPlanContext(dir)
}

// ClearPendingPlanContext releases the hand-off, in memory and in the bundle.
func (s *State) ClearPendingPlanContext() {
	s.mu.Lock()
	s.pendingPlanContext = ""
	dir := strings.TrimSpace(s.SessionDir)
	s.mu.Unlock()
	if dir != "" {
		_ = ClearPendingPlanContext(dir)
	}
}

// HTTPWakeProfile is the server-owned rendering profile of the last HTTP operator
// turn that reached the model. It records no request text, browser context or permissions.
// A zero value also represents a bundle written before profiles were saved.
type HTTPWakeProfile struct {
	WebUI    bool `json:"webUI,omitempty"`
	Worktree bool `json:"worktree,omitempty"`
}

// HTTPWakeProfile returns the saved profile for a wake hosted by HTTP.
func (s *State) HTTPWakeProfile() HTTPWakeProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.httpWakeProfile
}

func (s *State) setHTTPWakeProfile(profile HTTPWakeProfile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.httpWakeProfile = profile
}

type httpWakeProfileKey struct{}

type pendingHTTPWakeProfile struct {
	state  *State
	commit func()
}

func withHTTPWakeProfile(ctx context.Context, st *State, profile *HTTPWakeProfile) context.Context {
	if profile == nil {
		return ctx
	}
	value := *profile
	return context.WithValue(ctx, httpWakeProfileKey{}, pendingHTTPWakeProfile{
		state:  st,
		commit: sync.OnceFunc(func() { st.setHTTPWakeProfile(value) }),
	})
}

// HTTPModelTurnRecorder returns the turn-scoped callback to run when the
// main model request is dispatched. The turn saves the profile with its
// messages and activity before releasing the lock.
func (s *State) HTTPModelTurnRecorder(ctx context.Context) func() {
	if pending, ok := ctx.Value(httpWakeProfileKey{}).(pendingHTTPWakeProfile); ok && pending.state == s {
		return pending.commit
	}
	return nil
}

// SetSurfaceSystemPrompt records the system prompt block the surface running
// the current turn contributed. It is turn-scoped state, held only while the
// turn lock is: nothing writes it to the bundle, so what a session keeps does
// not depend on where its last turn came from.
func (s *State) SetSurfaceSystemPrompt(block string) {
	s.mu.Lock()
	s.surfaceSystemPrompt = strings.TrimSpace(block)
	s.mu.Unlock()
}

// SetSurfaceWorktree records the Web UI's worktree preference for this turn.
// This affects prompt guidance only; it does not grant tool permissions.
func (s *State) SetSurfaceWorktree(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.surfaceWorktree = on
}

func (s *State) GetSurfaceWorktree() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.surfaceWorktree
}

// SetTurnLang records the language of the surface running the current turn:
// the documentation the turn's @coddy: mentions attach and the agent's
// documentation tools read is in that language. Turn-scoped like
// SetSurfaceSystemPrompt; "" clears it.
func (s *State) SetTurnLang(lang string) {
	s.mu.Lock()
	s.turnLang = strings.TrimSpace(lang)
	s.mu.Unlock()
}

// GetTurnLang returns the current turn's language, "" when its surface named
// none.
func (s *State) GetTurnLang() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.turnLang
}

// SetTurnRestriction records what the surface running the current turn takes
// away from it; nil clears it.
func (s *State) SetTurnRestriction(r *TurnRestriction) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turnRestriction = r
}

// GetTurnRestriction returns the current turn's restriction, or nil.
func (s *State) GetTurnRestriction() *TurnRestriction {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return tabRestriction(s.workspaceTab, groupRestriction(s.workspaceGroup, s.turnRestriction))
}

// SetTurnImageGeneration records the per-turn opt-in for native image
// generation; false clears it.
func (s *State) SetTurnImageGeneration(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turnImageGeneration = on
}

// GetTurnImageGeneration reports whether the current turn carries the native
// image generation opt-in. The turn's own provider calls read it and ask for
// the tool explicitly; side calls (compaction folds, prompt suggestions,
// naming, subagent runs) never see it, since it is held on the session rather
// than on their context.
func (s *State) GetTurnImageGeneration() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.turnImageGeneration
}

// SetSurfaceTurnContext records the section the surface running the current
// turn contributed to the turn context block; "" clears it. Turn-scoped like
// SetSurfaceSystemPrompt.
func (s *State) SetSurfaceTurnContext(section string) {
	s.mu.Lock()
	s.surfaceTurnContext = strings.TrimSpace(section)
	s.mu.Unlock()
}

// GetSurfaceTurnContext returns that section, or "" when the turn came from a
// surface that adds none.
func (s *State) GetSurfaceTurnContext() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.surfaceTurnContext
}

// GetSurfaceSystemPrompt returns that block, or "" when the turn came from a
// surface that asks for nothing.
func (s *State) GetSurfaceSystemPrompt() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.surfaceSystemPrompt
}

// SetTurnWake records that the current turn was started by finished background
// tasks rather than by somebody typing. The agent takes it once, when it turns
// the prompt into the turn's first message (TakeTurnWake); the manager clears
// whatever is left when the turn is released. Nil clears it.
func (s *State) SetTurnWake(wake *llm.BackgroundWake) {
	s.mu.Lock()
	s.turnWake = wake
	s.mu.Unlock()
}

// TakeTurnWake returns the wake the current turn was started for and forgets
// it, so a continuation of the same admitted turn (a queued follow-up) is not
// marked a second time. Nil for a turn somebody typed.
func (s *State) TakeTurnWake() *llm.BackgroundWake {
	s.mu.Lock()
	defer s.mu.Unlock()
	wake := s.turnWake
	s.turnWake = nil
	return wake
}

// SetTurnSender records where the running turn publishes its session updates.
//
// Most updates are sent by the turn's own goroutine, which holds the sender
// already. A message queue change is the exception: it is made by whoever is
// watching - an HTTP request, a console keystroke - and still has to reach
// every client attached to that turn's stream. Turn-scoped, cleared when the
// turn releases, never persisted.
func (s *State) SetTurnSender(sender acp.UpdateSender) {
	s.mu.Lock()
	s.turnSender = sender
	s.mu.Unlock()
}

// TurnSender returns that sender, or nil when no turn is running.
func (s *State) TurnSender() acp.UpdateSender {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.turnSender
}

// SetPendingImageParts stores image parts to be attached to the next user message.
func (s *State) SetPendingImageParts(parts []llm.ImagePart) {
	s.mu.Lock()
	s.pendingImageParts = parts
	s.mu.Unlock()
}

// TakePendingImageParts returns and clears the pending image parts.
func (s *State) TakePendingImageParts() []llm.ImagePart {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.pendingImageParts
	s.pendingImageParts = nil
	return out
}

// AppendPlanDocument adds a UI transcript row for a design plan file. Like any
// stored row it carries the id of the session's goal while that goal is active.
func (s *State) AppendPlanDocument(doc plans.Document) {
	s.mu.Lock()
	updated := ""
	if !doc.UpdatedAt.IsZero() {
		updated = doc.UpdatedAt.UTC().Format(time.RFC3339)
	}
	path := ""
	if sd := strings.TrimSpace(s.SessionDir); sd != "" {
		if p, err := plans.FilePath(sd, doc.Slug); err == nil {
			path = p
		}
	}
	row := llm.Message{
		Role: llm.RoleAssistant,
		PlanDocument: &llm.PlanDocumentSnapshot{
			Slug:      doc.Slug,
			Name:      doc.Name,
			Overview:  doc.Overview,
			Content:   doc.Content,
			Body:      doc.Body,
			Path:      path,
			UpdatedAt: updated,
		},
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	s.stampGoalLocked(&row)
	s.Messages = append(s.Messages, row)
	s.markMessagesAppended()
	s.mu.Unlock()
	s.touchPersist()
}

// PlanDocumentContentBySlug returns the last transcript snapshot content for slug, if any.
func (s *State) PlanDocumentContentBySlug(slug string) string {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.Messages) - 1; i >= 0; i-- {
		pd := s.Messages[i].PlanDocument
		if pd == nil || pd.Slug != slug {
			continue
		}
		return strings.TrimSpace(pd.Content)
	}
	return ""
}

// UpdatePlanDocumentFromWrite refreshes plan_document rows after a design plan file save.
func (s *State) UpdatePlanDocumentFromWrite(doc plans.Document) {
	slug := strings.TrimSpace(doc.Slug)
	if slug == "" {
		return
	}
	updated := ""
	if !doc.UpdatedAt.IsZero() {
		updated = doc.UpdatedAt.UTC().Format(time.RFC3339)
	}
	path := ""
	if sd := strings.TrimSpace(s.SessionDir); sd != "" {
		if p, err := plans.FilePath(sd, slug); err == nil {
			path = p
		}
	}
	s.mu.Lock()
	for i := range s.Messages {
		pd := s.Messages[i].PlanDocument
		if pd == nil || pd.Slug != slug {
			continue
		}
		s.Messages[i].PlanDocument.Name = doc.Name
		s.Messages[i].PlanDocument.Overview = doc.Overview
		s.Messages[i].PlanDocument.Content = doc.Content
		s.Messages[i].PlanDocument.Body = doc.Body
		if path != "" {
			s.Messages[i].PlanDocument.Path = path
		}
		if updated != "" {
			s.Messages[i].PlanDocument.UpdatedAt = updated
		}
		s.markMessagesEdited()
	}
	s.mu.Unlock()
	s.touchPersist()
}

// MarkPlanDocumentDiscarded flags transcript rows for slug as discarded (UI + plan-mode prompt).
func (s *State) MarkPlanDocumentDiscarded(slug string) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return
	}
	s.mu.Lock()
	for i := range s.Messages {
		pd := s.Messages[i].PlanDocument
		if pd == nil || pd.Slug != slug {
			continue
		}
		s.Messages[i].PlanDocument.Discarded = true
		s.markMessagesEdited()
	}
	s.mu.Unlock()
	s.touchPersist()
}

// DiscardedPlanSlugs returns unique slugs from discarded plan_document transcript rows.
func (s *State) DiscardedPlanSlugs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := make(map[string]struct{})
	var out []string
	for _, m := range s.Messages {
		pd := m.PlanDocument
		if pd == nil || !pd.Discarded {
			continue
		}
		slug := strings.TrimSpace(pd.Slug)
		if slug == "" {
			continue
		}
		if _, ok := seen[slug]; ok {
			continue
		}
		seen[slug] = struct{}{}
		out = append(out, slug)
	}
	return out
}

// GetPlan returns a copy of the current plan entries.
func (s *State) GetPlan() []acp.PlanEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]acp.PlanEntry, len(s.Plan))
	copy(result, s.Plan)
	return result
}

// RuntimePlanSnapshot reads the plan and its model-facing invalidation token
// together. A cold load has no token to restore; it issues a new one on demand.
func (s *State) RuntimePlanSnapshot() ([]acp.PlanEntry, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Plan) == 0 {
		return nil, ""
	}
	if s.runtimePlanRevision == "" {
		s.runtimePlanRevision = rand.Text()
	}
	return slices.Clone(s.Plan), s.runtimePlanRevision
}

func (s *State) setPlanLocked(entries []acp.PlanEntry) {
	if !slices.EqualFunc(s.Plan, entries, func(a, b acp.PlanEntry) bool {
		return strings.TrimSpace(a.Content) == strings.TrimSpace(b.Content) &&
			strings.TrimSpace(a.Priority) == strings.TrimSpace(b.Priority) && strings.TrimSpace(a.Status) == strings.TrimSpace(b.Status)
	}) {
		s.runtimePlanRevision = ""
	}
	s.Plan = slices.Clone(entries)
}

// SetPlan replaces the current plan entries.
func (s *State) SetPlan(entries []acp.PlanEntry) {
	s.mu.Lock()
	s.setPlanLocked(entries)
	s.sidecarRev.plan++
	s.mu.Unlock()
	s.touchPersist()
}

// SetPlanWithoutPersist assigns the plan without touching disk (bootstrap from snapshot).
func (s *State) SetPlanWithoutPersist(entries []acp.PlanEntry) {
	s.mu.Lock()
	s.setPlanLocked(entries)
	s.mu.Unlock()
}

// ReplaceMessagesWithoutPersist replaces conversation history without persisting (bootstrap).
//
// The plan documents are copied rather than adopted. Handed another State's
// messages, this would otherwise share those pointers with it, and an edit
// there would change this history without touching its revisions - which
// persistence reads as "nothing moved".
func (s *State) ReplaceMessagesWithoutPersist(msgs []llm.Message) {
	s.replaceMessagesWithRewrite(msgs, false, nil)
}

// ReplaceMessagesFromClient replaces the history with the one a client sent
// along with a request (POST /v1/chat/completions), without persisting.
//
// A client cannot send what the server stamped on a row - the goal's id and
// the risk acknowledgement are never on the wire - so a replacement taken as
// it comes would erase the evidence the goal's risk gate reads. The rows of
// msgs that are the stored rows, matched in the stored order (the same role,
// text, tool call id and tool calls, each stored row once), keep their Goal; a
// row the client wrote, changed or moved ahead of the stored one carries none,
// since nothing says the goal stored it. Losing the stamp is the dangerous
// direction, so it is carried greedily. The acknowledgement is carried only
// when the match is unambiguous - the matched row is the only stored row equal
// to the client's - since a client that trims or reorders the history can make
// the first of several identical rows stand for a later one nobody accepted;
// a dropped acknowledgement blocks the goal again. Rows only the UI shows,
// which a client has no way to send, are skipped over.
func (s *State) ReplaceMessagesFromClient(msgs []llm.Message) {
	s.replaceMessagesWithRewrite(msgs, true, nil)
}

// replaceMessagesWithRewrite is the one replacement both entry points share:
// it owns a copy of msgs, plan documents included, and swaps it in under the lock.
func (s *State) replaceMessagesWithRewrite(msgs []llm.Message, keepGoalStamps bool, rewriteID *string) {
	owned := make([]llm.Message, len(msgs))
	copy(owned, msgs)
	for i := range owned {
		if keepGoalStamps {
			// Provider replay attachments are owned by the original local row,
			// never by a client replacement of the conversation.
			owned[i].ResponsesReplay = nil
		}
		if pd := owned[i].PlanDocument; pd != nil {
			snapshot := *pd
			owned[i].PlanDocument = &snapshot
		}
	}
	s.mu.Lock()
	if keepGoalStamps {
		carryGoalStamps(owned, s.Messages)
	}
	s.Messages = owned
	if rewriteID != nil {
		s.historyRewriteID = *rewriteID
	}
	s.markMessagesEdited()
	s.mu.Unlock()
	// A history replaced from its start may begin with another user message.
	s.notifyTitleIfChanged()
}

// carryGoalStamps copies Goal from the stored rows to the rows of next that
// repeat them, walking both in order: a stored row is matched at most once and
// only by a row after the one matched before it. RiskAcknowledged goes along
// only when no other stored row is equal to the matched one. A tool result
// keeps its Goal only when the assistant row that owned the stored result is
// the stored row the replayed assistant row before it was matched to: a
// provider may reuse a call id, and a stamped refusal moved next to an earlier
// call of the same id would otherwise prove that call never ran.
func carryGoalStamps(next, stored []llm.Message) {
	matched := make([]int, len(next))
	j := 0
	for i := range next {
		matched[i] = -1
		for k := j; k < len(stored); k++ {
			if !sameWireRow(next[i], stored[k]) {
				continue
			}
			j, matched[i] = k+1, k
			if next[i].Role == llm.RoleTool {
				owner := resultOwner(stored, k)
				if owner < 0 || owner != matchedOwner(next, matched, i) {
					break
				}
			}
			next[i].Goal = stored[k].Goal
			next[i].RiskAcknowledged = stored[k].RiskAcknowledged && soleWireRow(stored, k)
			break
		}
	}
}

// resultOwner is the index of the assistant row whose tool call the tool
// result at msgs[k] answers: the row that heads the run of results the row
// sits in (rows only the UI shows may sit between them), when it made a call
// with the result's id. It is -1 when there is no such row.
func resultOwner(msgs []llm.Message, k int) int {
	o := k - 1
	for o >= 0 && (msgs[o].Role == llm.RoleTool || isUIOnlyRow(msgs[o])) {
		o--
	}
	if o < 0 || msgs[o].Role != llm.RoleAssistant {
		return -1
	}
	for _, call := range msgs[o].ToolCalls {
		if call.ID == msgs[k].ToolCallID {
			return o
		}
	}
	return -1
}

// matchedOwner is the stored row the owner of the replayed result next[i] was
// matched to, or -1 when it has no owner or the client wrote or changed it.
func matchedOwner(next []llm.Message, matched []int, i int) int {
	if o := resultOwner(next, i); o >= 0 {
		return matched[o]
	}
	return -1
}

// soleWireRow says no stored row other than stored[k] is equal to it on what a
// client can send back.
func soleWireRow(stored []llm.Message, k int) bool {
	for l := range stored {
		if l != k && sameWireRow(stored[k], stored[l]) {
			return false
		}
	}
	return true
}

// sameWireRow says two rows agree on everything a client can send back of a
// message: its role, text, tool call id and tool calls.
func sameWireRow(a, b llm.Message) bool {
	return a.Role == b.Role && a.Content == b.Content && a.ToolCallID == b.ToolCallID && slices.Equal(a.ToolCalls, b.ToolCalls)
}

// RestoreMetaWithoutPersist restores mode, model/reasoning and memory from disk
// (no persistence callback). The permission-mode override is never restored:
// it lasts as long as the process.
func (s *State) RestoreMetaWithoutPersist(mode Mode, selectedModelID, selectedReasoning, selectedServiceTier, agentMemory string) {
	s.mu.Lock()
	s.Mode = mode
	s.SelectedModelID = selectedModelID
	s.SelectedReasoning = selectedReasoning
	s.SelectedServiceTier = selectedServiceTier
	s.AgentMemory = agentMemory
	s.mu.Unlock()
}

// RestoreToolsetWithoutPersist restores the session's pick of a toolset from
// disk (no persistence callback).
func (s *State) RestoreToolsetWithoutPersist(name string) {
	s.mu.Lock()
	s.SelectedToolset = name
	s.mu.Unlock()
}

func (s *State) skipsSkillLoading() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	allowlist := s.subagent.SkillAllowlist()
	return allowlist != nil && len(allowlist) == 0
}

// ReplaceSkills replaces loaded skills without touching disk (used when rebuilding session).
func (s *State) ReplaceSkills(sk []*skills.Skill) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Skills = skills.FilterAllowed(sk, s.subagent.SkillAllowlist())
}

// GetRulesCatalog returns discovered rules.
func (s *State) GetRulesCatalog() []*rules.Rule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.RulesCatalog
}

// ReplaceRulesCatalog sets the rules catalog and starts a new rules
// generation, so the next turn renders the standing part of its system prompt
// from the files again (RulesPrompt).
func (s *State) ReplaceRulesCatalog(cat []*rules.Rule) {
	s.mu.Lock()
	s.RulesCatalog = cat
	s.rulesGeneration++
	s.rulesPrompt = nil
	s.mu.Unlock()
}

// GetLastContextBreakdown returns the latest context breakdown for UI.
func (s *State) GetLastContextBreakdown() *ContextBreakdown {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.LastContextBreakdown == nil {
		return nil
	}
	cp := *s.LastContextBreakdown
	return &cp
}

// SetLastContextBreakdown stores the latest breakdown.
func (s *State) SetLastContextBreakdown(b *ContextBreakdown) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b == nil {
		s.LastContextBreakdown = nil
		return
	}
	cp := *b
	s.LastContextBreakdown = &cp
}

// SetCancel stores a cancel function for the active prompt turn and resets the user-cancelled flag.
func (s *State) SetCancel(cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = cancel
	s.userCancelledTurn = false
}

// SetUserCancelledTurn marks the current turn as explicitly cancelled by the user.
func (s *State) SetUserCancelledTurn() {
	s.mu.Lock()
	s.userCancelledTurn = true
	s.mu.Unlock()
}

// SetTurnStopNotice records why the running turn stopped before its answer,
// in words for the user.
func (s *State) SetTurnStopNotice(msg string) {
	s.mu.Lock()
	s.turnStopNotice = msg
	s.mu.Unlock()
}

// TakeTurnStopNotice returns the notice SetTurnStopNotice recorded and clears
// it, so it belongs to one turn.
func (s *State) TakeTurnStopNotice() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	msg := s.turnStopNotice
	s.turnStopNotice = ""
	return msg
}

// IsUserCancelledTurn reports whether the current turn was explicitly cancelled by the user.
func (s *State) IsUserCancelledTurn() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.userCancelledTurn
}

func (s *State) cancelUserTurn() {
	s.mu.Lock()
	cancel := s.cancel
	s.userCancelledTurn = true
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Cancel cancels the active prompt turn if any.
func (s *State) Cancel() {
	s.mu.RLock()
	cancel := s.cancel
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
}

// CloseAll releases the desktop and all MCP clients. The session's own ACP
// servers stop, and leases on the shared configured servers are returned. The
// session is left marked as closed so a settings reload racing this teardown
// does not reattach fresh servers.
func (s *State) CloseAll() {
	defer s.closeDesktop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mcpClosed = true
	if s.filingCancel != nil {
		s.filingCancel()
		s.filingCancel = nil
	}
	s.cancelBackgroundMCPLocked()
	for _, c := range s.configuredMCPClients {
		_ = c.Close()
	}
	for _, c := range s.sessionMCPClients {
		_ = c.Close()
	}
	s.configuredMCPClients = nil
	s.sessionMCPClients = nil
}

// RestorePermissionGrantsWithoutPersist loads grants from disk snapshot (session/load).
func (s *State) RestorePermissionGrantsWithoutPersist(commands, writes, httpKeys []string) {
	s.mu.Lock()
	s.PermissionCommandGrants = append([]string(nil), commands...)
	s.PermissionWriteGrants = append([]string(nil), writes...)
	s.PermissionHTTPGrants = append([]string(nil), httpKeys...)
	s.mu.Unlock()
}

// RestoreActivityFromSnapshot merges activity counters from disk (session/load).
// A disk read can be older than a live turn that finished while the read was in
// flight, so restoring is deliberately monotonic and never rolls counters back.
// The optional third argument keeps older in-process callers source compatible;
// snapshots without the field restore a zero error generation.
func (s *State) RestoreActivityFromSnapshot(activitySeq, readActivitySeq uint64, lastError ...uint64) {
	lastErrorSeq := uint64(0)
	if len(lastError) > 0 {
		lastErrorSeq = lastError[0]
	}
	s.mu.Lock()
	if activitySeq > s.activitySeq {
		s.activitySeq = activitySeq
		s.lastErrorSeq = lastErrorSeq
	} else if activitySeq == s.activitySeq && lastErrorSeq > s.lastErrorSeq {
		s.lastErrorSeq = lastErrorSeq
	}
	if readActivitySeq > s.readActivitySeq {
		s.readActivitySeq = readActivitySeq
	}
	if s.readActivitySeq > s.activitySeq {
		s.readActivitySeq = s.activitySeq
	}
	s.mu.Unlock()
}

// GetActivitySeq returns the persisted activity generation counter.
func (s *State) GetActivitySeq() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.activitySeq
}

// GetReadActivitySeq returns the last read activity generation.
func (s *State) GetReadActivitySeq() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readActivitySeq
}

// GetLastErrorSeq returns the activity generation of the latest real failure.
func (s *State) GetLastErrorSeq() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastErrorSeq
}

// ActivityOutcome describes how an admitted agent turn ended.
type ActivityOutcome uint8

const (
	ActivityOutcomeSuccess ActivityOutcome = iota
	ActivityOutcomeFailure
	ActivityOutcomeCanceled
)

// RecordActivityOutcome atomically advances the activity generation and records
// the outcome before persistence is invoked. Cancellation deliberately keeps
// the previous error marker while retaining the existing activity increment.
func (s *State) RecordActivityOutcome(outcome ActivityOutcome) {
	s.mu.Lock()
	s.activitySeq++
	switch outcome {
	case ActivityOutcomeFailure:
		s.lastErrorSeq = s.activitySeq
	case ActivityOutcomeSuccess:
		s.lastErrorSeq = 0
	case ActivityOutcomeCanceled:
		// Preserve the previous failure marker.
	}
	s.mu.Unlock()
	s.touchPersist()
}

// BumpActivitySeq increments the activity counter after a completed agent turn and persists.
// It is kept for callers that only know about the historical success operation.
func (s *State) BumpActivitySeq() {
	s.RecordActivityOutcome(ActivityOutcomeSuccess)
}

// MarkActivityReadSynced sets readActivitySeq to the current activitySeq in memory.
// Persist to disk via FileStore.PatchSessionMetaActivitySync (HTTP) so updatedAt is not bumped.
func (s *State) MarkActivityReadSynced() {
	s.mu.Lock()
	s.readActivitySeq = s.activitySeq
	s.mu.Unlock()
}

// GetPermissionCommandGrants returns a copy of session command grants.
func (s *State) GetPermissionCommandGrants() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.PermissionCommandGrants))
	copy(out, s.PermissionCommandGrants)
	return out
}

// GetPermissionWriteGrants returns a copy of session write grant keys.
func (s *State) GetPermissionWriteGrants() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.PermissionWriteGrants))
	copy(out, s.PermissionWriteGrants)
	return out
}

// GetPermissionHTTPGrants returns a copy of the session's http_request grant keys.
func (s *State) GetPermissionHTTPGrants() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.PermissionHTTPGrants))
	copy(out, s.PermissionHTTPGrants)
	return out
}

// AddHTTPGrantIfNew appends an http_request grant key if not already present.
func (s *State) AddHTTPGrantIfNew(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	s.mu.Lock()
	for _, g := range s.PermissionHTTPGrants {
		if g == key {
			s.mu.Unlock()
			return
		}
	}
	s.PermissionHTTPGrants = append(s.PermissionHTTPGrants, key)
	s.sidecarRev.grants++
	s.mu.Unlock()
	s.touchPersist()
}

// AddCommandGrantIfNew appends a command pattern if not already matched by existing grants.
func (s *State) AddCommandGrantIfNew(cmd string) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return
	}
	s.mu.Lock()
	for _, g := range s.PermissionCommandGrants {
		if g == cmd {
			s.mu.Unlock()
			return
		}
	}
	s.PermissionCommandGrants = append(s.PermissionCommandGrants, cmd)
	s.sidecarRev.grants++
	s.mu.Unlock()
	s.touchPersist()
}

// AddWriteGrantIfNew appends a write grant key if not already present.
func (s *State) AddWriteGrantIfNew(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	s.mu.Lock()
	for _, g := range s.PermissionWriteGrants {
		if g == key {
			s.mu.Unlock()
			return
		}
	}
	s.PermissionWriteGrants = append(s.PermissionWriteGrants, key)
	s.sidecarRev.grants++
	s.mu.Unlock()
	s.touchPersist()
}

// ---- background MCP connect (mcp_background.go) ----

// beginBackgroundMCP records the servers a background dial is about to
// connect and returns the generation the dial belongs to and the context it
// runs under. The context is the state's own: a teardown or a settings
// reload cancels it, a request ending does not. A session already torn down
// records nothing and reports false: there is nothing to dial for.
func (s *State) beginBackgroundMCP(servers []MCPServerConnect) (uint64, context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mcpClosed {
		return 0, nil, false
	}
	s.cancelBackgroundMCPLocked()
	s.mcpClientsGen++
	ctx, cancel := context.WithCancel(context.Background())
	s.mcpConnect = MCPConnectUpdate{Servers: append([]MCPServerConnect(nil), servers...)}
	s.touchMCPConnectLocked()
	s.mcpConnectRecorded = true
	s.mcpConnectDone = make(chan struct{})
	s.mcpConnectCancel = cancel
	return s.mcpClientsGen, ctx, true
}

// settleBackgroundMCP records how one server of the dial of generation gen
// ended: its entry in the progress record and, from its dial error, the
// record of servers that did not answer in time (recordMCPDialLocked) - both
// under one lock and only for the current dial, so a late result of a dial a
// reload superseded touches neither. A server kept for one more try gets the
// hint that says so. It reports whether the result was taken, and what the
// no-answer record made of it.
func (s *State) settleBackgroundMCP(gen uint64, i int, entry MCPServerConnect, dialErr error) (taken, retry, gaveUp bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.mcpClientsGen || i < 0 || i >= len(s.mcpConnect.Servers) {
		return false, false, false
	}
	retry, gaveUp = s.recordMCPDialLocked(entry.Name, dialErr)
	if retry {
		entry.Hint = mcpRetryHint
	}
	s.mcpConnect.Servers[i] = entry
	s.touchMCPConnectLocked()
	return true, retry, gaveUp
}

// dropBackgroundMCPEntry marks a server of the dial of generation gen as
// not installed after all: its switch went off or its approval was withdrawn
// while it was being dialed. It reports whether the dial is still the
// current one, so the entry was changed.
func (s *State) dropBackgroundMCPEntry(gen uint64, i int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.mcpClientsGen || i < 0 || i >= len(s.mcpConnect.Servers) {
		return false
	}
	s.mcpConnect.Servers[i] = MCPServerConnect{Name: s.mcpConnect.Servers[i].Name, State: MCPConnectStateCancelled}
	s.touchMCPConnectLocked()
	return true
}

// finishBackgroundMCP installs the clients the dial of generation gen
// connected and marks it done, releasing the turns waiting for it. A dial a
// reload or a teardown superseded keeps nothing: its clients are closed, and
// it reports false.
func (s *State) finishBackgroundMCP(gen uint64, clients []*mcp.Client) bool {
	s.mu.Lock()
	if gen != s.mcpClientsGen || s.mcpClosed {
		s.mu.Unlock()
		for _, client := range clients {
			_ = client.Close()
		}
		return false
	}
	s.configuredMCPClients = append(s.configuredMCPClients, clients...)
	s.mcpConnect.Done = true
	s.touchMCPConnectLocked()
	done, cancel := s.mcpConnectDone, s.mcpConnectCancel
	s.mcpConnectDone, s.mcpConnectCancel = nil, nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		close(done)
	}
	return true
}

// cancelBackgroundMCPLocked ends a background dial still running, marks its
// record done so a waiting turn proceeds with what there is, and moves the
// generation on so the dial's late result is closed instead of installed.
// The servers still connecting are marked cancelled: whoever ended the dial
// (a reload, a teardown) decides what runs now. It reports whether a dial was
// running. The caller holds s.mu.
func (s *State) cancelBackgroundMCPLocked() bool {
	running := s.mcpConnectDone != nil
	if s.mcpConnectCancel != nil {
		s.mcpConnectCancel()
		s.mcpConnectCancel = nil
	}
	if s.mcpConnectDone != nil {
		close(s.mcpConnectDone)
		s.mcpConnectDone = nil
	}
	if s.mcpConnectRecorded && !s.mcpConnect.Done {
		for i := range s.mcpConnect.Servers {
			if s.mcpConnect.Servers[i].State == MCPConnectStateConnecting {
				s.mcpConnect.Servers[i].State = MCPConnectStateCancelled
			}
		}
		s.mcpConnect.Done = true
		s.touchMCPConnectLocked()
	}
	s.mcpClientsGen++
	return running
}

// cancelBackgroundMCPConnect ends a background dial still running for the
// session (see cancelBackgroundMCPLocked) and reports whether one was.
func (s *State) cancelBackgroundMCPConnect() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelBackgroundMCPLocked()
}

// updateBackgroundMCPEntry keeps the record of a settled background connect
// true to what a later dial of one server did - its one more try, its
// switch, its approval - so a surface that adopts the session afterwards
// does not show a stale failure or approval notice. A server the record
// does not name, or a connect still running, is left alone.
func (s *State) updateBackgroundMCPEntry(entry MCPServerConnect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.mcpConnectRecorded || !s.mcpConnect.Done {
		return
	}
	for i := range s.mcpConnect.Servers {
		if s.mcpConnect.Servers[i].Name == entry.Name {
			s.mcpConnect.Servers[i] = entry
			s.touchMCPConnectLocked()
			return
		}
	}
}

// touchMCPConnectLocked stamps a change of the connect record with the next
// revision. The caller holds s.mu.
func (s *State) touchMCPConnectLocked() {
	s.mcpConnectRev++
	s.mcpConnect.Generation = s.mcpConnectRev
}

// backgroundMCPRunning reports whether a background dial of the configured
// servers has not settled yet.
func (s *State) backgroundMCPRunning() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mcpConnectDone != nil
}

// MCPConnectSnapshot returns a copy of the background connect's progress and
// whether the session ever started one. A session created with connects in
// the foreground reports false, and its surface shows nothing.
func (s *State) MCPConnectSnapshot() (MCPConnectUpdate, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.mcpConnectRecorded {
		return MCPConnectUpdate{}, false
	}
	return s.mcpConnect.clone(), true
}

// WaitMCPConnect blocks until the session's background MCP dial has settled,
// or ctx ends. A session with no dial pending returns at once. The dial is
// bounded by the per-server connect timeout, so the wait is too.
func (s *State) WaitMCPConnect(ctx context.Context) error {
	s.mu.RLock()
	done := s.mcpConnectDone
	s.mu.RUnlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// HasACPCommandGrant checks an ACP-only, process-local session grant.
func (s *State) HasACPCommandGrant(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.acpCommandGrants[key]
	return key != "" && ok
}

// AddACPCommandGrant records an ACP-only, process-local session grant.
func (s *State) AddACPCommandGrant(key string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.acpCommandGrants == nil {
		s.acpCommandGrants = make(map[string]struct{})
	}
	s.acpCommandGrants[key] = struct{}{}
}
