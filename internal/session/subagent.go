package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
)

// ErrSubagentReadOnly is returned for any prompt against a child session that
// does not come from the child's own task turn: no surface messages a
// subagent, so its transcript is read-only for every surface. Only the parent
// that spawned it goes on with it, as a new run of the runtime (spawn_agent
// resume, SubagentSpec.Resume).
var ErrSubagentReadOnly = errors.New("subagent sessions are read-only transcripts")

// ErrSessionDeleting is returned to a turn that arrives while DeleteSessionTree
// is removing the session.
var ErrSessionDeleting = errors.New("session is being deleted")

// ErrTurnNotSettled is returned by DeleteSessionTree when a cancelled turn of
// the tree is still running after the settle timeout; nothing was removed.
var ErrTurnNotSettled = errors.New("a turn of the session did not stop in time; nothing was deleted")

// ErrSessionGone is returned to a turn whose session state is no longer the
// live entry: it was deleted or forgotten between the caller resolving it and
// the turn being admitted.
var ErrSessionGone = errors.New("session is no longer live")

// ErrTreeUnstable is returned by DeleteSessionTree when descendants kept
// appearing across the maximum number of rescans; nothing was removed.
var ErrTreeUnstable = errors.New("session tree kept growing while it was being marked; nothing was deleted")

// ErrForeignSessionTask reports a live process task not owned by the deleting pool.
var ErrForeignSessionTask = errors.New("session has a foreign active task")

// SessionDeleteConflict identifies the session that prevented deletion.
type SessionDeleteConflict struct {
	SessionID string
	Cause     error
}

func (e *SessionDeleteConflict) Error() string {
	return fmt.Sprintf("session %s: %s", e.SessionID, e.Cause)
}
func (e *SessionDeleteConflict) Unwrap() error { return e.Cause }

// SessionRemovalError reports a failure while removing a bundle from disk.
// Earlier removals, or the failed RemoveAll itself, may have removed files.
type SessionRemovalError struct {
	SessionID string
	Cause     error
}

func (e *SessionRemovalError) Error() string {
	return fmt.Sprintf("remove session %s: %v", e.SessionID, e.Cause)
}
func (e *SessionRemovalError) Unwrap() error { return e.Cause }

func sessionTaskStopError(sessionID, taskID string, err error) error {
	if errors.Is(err, bgtask.ErrStopNotSettled) {
		return &SessionDeleteConflict{SessionID: sessionID, Cause: err}
	}
	return fmt.Errorf("stop task %s for session %s: %w", taskID, sessionID, err)
}

// maxTreeRescans bounds DeleteSessionTree's mark-and-rescan loop. Every round
// marks the nodes found so far and a child under a marked parent is refused,
// so each round can only add a deeper generation; the bound is far above any
// depth subagents.max_depth allows in practice.
const maxTreeRescans = 1024

// subagentMCPDialTimeout bounds the MCP handshakes a child performs while it is
// created. A hung server must not hold the launch, the limiter slot and the
// parent's foreground wait hostage; a dial that runs out of time is logged and
// skipped like a failed one.
const subagentMCPDialTimeout = mcpReloadTimeout

func (m *Manager) connectProjectSubagentMCP(ctx context.Context, state *State, names []string) {
	servers := make(map[string]bool)
	for _, name := range names {
		server, tool, ok := strings.Cut(name, "__")
		if ok && server != "" && tool != "" {
			servers[server] = true
		}
	}
	cwd := state.GetCWD()
	targets, held := m.configuredTargets(m.activeCfg(), cwd)
	selected := make([]mcpDialTarget, 0, len(targets))
	for _, target := range targets {
		if target.Server.Origin == mcp.OriginProject && servers[target.Server.Config.Name] {
			selected = append(selected, target)
		}
	}
	for _, h := range held {
		if h.Server.Origin == mcp.OriginProject && servers[h.Server.Config.Name] {
			m.logHeld(cwd, h)
		}
	}
	for _, result := range m.dialConcurrently(ctx, selected, nil) {
		if !result.CutShort {
			m.logDial(result)
		}
		if result.Err == nil && result.Client != nil {
			state.addConfiguredMCPClient(result.Client)
		}
	}
	m.installMCPFilter(state)
}

// SubagentSpec describes the child session the runtime asks the manager to
// create. Every decision (narrowed mode and permission mode, model, tool set,
// role) is made by the runtime before this call; the manager only builds and
// registers the session.
type SubagentSpec struct {
	// ID is the pre-generated child session id (NewSessionID).
	ID string
	// ParentSessionID is the spawning session.
	ParentSessionID string
	// Name is the subagent definition name.
	Name string
	// Builtin marks a built-in definition; it is not persisted.
	Builtin bool
	// TaskID is the pool task representing this run, assigned before creation.
	TaskID string
	// CWD is the working directory, normally the parent's.
	CWD string
	// Mode is agent, plan or ask, already narrowed against the parent: a
	// read-only parent (plan, ask) forces its own mode on the child.
	Mode string
	// PermissionMode is the effective permission mode (already narrowed).
	PermissionMode string
	// SelectedModelID is the child's model, or empty to follow the config.
	SelectedModelID string
	// SelectedReasoning is the child's reasoning level, or empty for its
	// model's default.
	SelectedReasoning   string
	SelectedServiceTier string
	// Title is pinned as the session title (the task label).
	Title string
	// Role is the definition body the child's system prompt carries.
	Role string
	// Tools is the effective tool set the child may call.
	Tools []string
	// AllowSkills is the definition's default; nil admits all enabled skills.
	AllowSkills []string
	// SkillsOverride is the caller's explicit choice, including an empty
	// list. On resume, nil keeps any explicit choice saved in the bundle.
	SkillsOverride []string
	// Spawns is the spawn allowlist of the child's definition (already
	// scope-filtered by the runtime): the names the child itself may
	// delegate to, including one level past subagents.max_depth.
	Spawns []string
	// Depth is the child's nesting level.
	Depth int
	// MaxTurns caps the child's ReAct rounds; 0 uses the configured default.
	MaxTurns int
	// ConnectMCP dials configured MCP servers (through the trust gate) and the
	// client-supplied declarations below. Off when the child's tool set cannot
	// contain MCP tools, avoiding unnecessary MCP server processes.
	ConnectMCP bool
	// ProjectMCPTools limits a cross-project child to explicitly named tools
	// from project-local declarations. A non-nil slice disables ACP redials.
	ProjectMCPTools []string
	// ClientMCPServers are the parent's ACP client-supplied declarations to
	// redial; they exist nowhere in the configuration.
	ClientMCPServers []config.MCPServerConfig
	// Kind marks a child whose session the runtime shapes of its own accord
	// (SubagentKindMemory, a spawn under the bundled memory definition;
	// SubagentKindGoalVerifier); empty for an ordinary spawn_agent child.
	// Such a child gets no skills and no rules catalog: its prompt renders
	// neither, and the I/O would be spent inside the parent's wait.
	Kind string
	// PromptTemplate is the system prompt template source of a Kind child.
	PromptTemplate string
	// MaxTokens clamps the child's completion size; 0 keeps the model's bound.
	MaxTokens int
	// FallbackModels are the models[].model ids the child falls back to.
	FallbackModels []string
	// ResolveTools decides the effective tool set once the child's MCP
	// clients are up, for a run that has no parent to copy the names from (a
	// scheduled run). It receives every MCP tool name the child can call and
	// returns the set; a nil resolver keeps Tools as given. A resolver that
	// returns nothing fails the creation, as an empty allowlist fails a spawn.
	ResolveTools func(mcpTools []string) []string
	// Scheduler marks a run the scheduler started rather than a model's
	// delegate: the job and the trigger, kept on the child's metadata and in
	// its bundle.
	Scheduler *SchedulerRunMeta
	// Resume reopens the finished child ID of ParentSessionID instead of
	// creating it: the run continues the transcript the earlier runs left in
	// the child's bundle. Everything else in the spec is this run's own and
	// replaces the earlier run's, except the title and an omitted skill override.
	Resume bool
}

// ErrChildLive is returned by RemoveRetiredChild for a child session that is
// still live or still owns a running task.
var ErrChildLive = errors.New("child session is still live")

// CreateSubagentSession builds, registers and persists a child session. The
// live entry is what transcript reads see while the child runs; afterwards
// RetireSubagentSession drops it and the bundle serves the transcript.
//
// With spec.Resume it reopens a finished child of spec.ParentSessionID
// instead (issue #389): the bundle an earlier run left is read back, so the
// run continues that transcript rather than starting from an empty context.
// A copy of the transcript a surface loaded to show it gives way to the run;
// a child that is still running is refused with ErrChildLive, and so is
// anything that is not a spawned child of that parent.
func (m *Manager) CreateSubagentSession(ctx context.Context, spec SubagentSpec) (*State, error) {
	if m.store == nil {
		return nil, fmt.Errorf("subagents need session persistence")
	}
	id := strings.TrimSpace(spec.ID)
	if err := ValidateFolderSessionID(id); err != nil {
		return nil, err
	}
	parentID := strings.TrimSpace(spec.ParentSessionID)
	if parentID == "" {
		return nil, fmt.Errorf("subagent session needs a parent session id")
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return nil, fmt.Errorf("subagent session needs a definition name")
	}

	// prior is the bundle a resumed run continues; nil for a new child.
	var prior *LoadedSnapshot
	fallbackCWD := m.defaultCWD
	if spec.Resume {
		// A run still working on the child is refused before its bundle is
		// read: until that run's first save the bundle may hold nothing but
		// the layout, and its metadata would not say whose child it is.
		if m.childRunning(id) {
			return nil, fmt.Errorf("%w: subagent session %s is still running", ErrChildLive, id)
		}
		snap, err := m.resumableChildSnapshot(id, parentID, name)
		if err != nil {
			// A run that got the child between the check above and the
			// read may have left a bundle that does not name it yet: say
			// what is going on rather than what the half-written bundle says.
			if m.childRunning(id) {
				return nil, fmt.Errorf("%w: subagent session %s is still running", ErrChildLive, id)
			}
			return nil, err
		}
		prior = snap
		if kept := strings.TrimSpace(snap.Meta.CWD); kept != "" {
			fallbackCWD = kept
		}
	}

	cwd, err := EffectiveSessionCWD(spec.CWD, fallbackCWD)
	if err != nil {
		return nil, fmt.Errorf("subagent cwd: %w", err)
	}
	// The transcript's paths and results belong to the folder the child
	// worked in; the runtime refuses a resume from another one before it gets
	// here, and this holds for a task record that did not say where.
	if prior != nil {
		if kept := strings.TrimSpace(prior.Meta.CWD); kept != "" && !SameDirectory(kept, cwd) {
			return nil, fmt.Errorf("resume subagent session %s: it worked in %s, not in %s", id, kept, cwd)
		}
	}

	active := m.activeCfg()
	system := strings.TrimSpace(spec.Kind) != ""
	override := spec.SkillsOverride
	if override == nil && prior != nil {
		override = prior.Meta.SubagentSkillsOverride
	}
	allowSkills := subagents.EffectiveSkills(spec.AllowSkills, override)

	mode := ModeAgent
	switch strings.ToLower(strings.TrimSpace(spec.Mode)) {
	case string(ModePlan):
		mode = ModePlan
	case string(ModeAsk):
		mode = ModeAsk
	}
	state := &State{
		ID:                  id,
		CWD:                 cwd,
		Mode:                mode,
		SelectedModelID:     strings.TrimSpace(spec.SelectedModelID),
		SelectedReasoning:   strings.TrimSpace(spec.SelectedReasoning),
		SelectedServiceTier: spec.SelectedServiceTier,
		PermissionMode:      strings.TrimSpace(spec.PermissionMode),
		contextWindows:      m,
		childRun:            true,
	}
	if prior != nil {
		state.SelectedServiceTier = InheritedServiceTier(active, ResolveModelID(active, prior.Meta.SelectedModelID), state.EffectiveModelID(active), prior.Meta.SelectedServiceTier)
	} else if spec.SelectedServiceTier == "" {
		if parent := m.getSession(parentID); parent != nil {
			state.SelectedServiceTier = InheritedServiceTier(active, parent.EffectiveModelID(active), state.EffectiveModelID(active), parent.EffectiveServiceTier(active))
		}
	}
	// The child metadata is attached before the state is visible anywhere:
	// every reader that finds the live entry must already see a read-only
	// child, never an ordinary session that turns into one later.
	state.SetSubagentMeta(SubagentMeta{
		Name:            name,
		Builtin:         spec.Builtin,
		ParentSessionID: parentID,
		TaskID:          strings.TrimSpace(spec.TaskID),
		Depth:           spec.Depth,
		MaxTurns:        spec.MaxTurns,
		Role:            spec.Role,
		Tools:           spec.Tools,
		AllowSkills:     allowSkills,
		SkillsOverride:  override,
		ProjectMCPTools: spec.ProjectMCPTools,
		Spawns:          spec.Spawns,
		Kind:            strings.TrimSpace(spec.Kind),
		PromptTemplate:  spec.PromptTemplate,
		MaxTokens:       spec.MaxTokens,
		FallbackModels:  spec.FallbackModels,
		Scheduler:       spec.Scheduler,
	})
	loadedSkills, err := m.loadSkillsForState(state, active)
	if err != nil {
		m.log.Warn("failed to load skills for subagent", "error", err)
	}
	state.ReplaceSkills(loadedSkills)
	title := strings.TrimSpace(spec.Title)
	if prior != nil {
		restoreChildTranscript(state, prior)
		// The title names the task the child was spawned for; a follow-up
		// run of the same child does not rename it.
		if kept := strings.TrimSpace(prior.Meta.TitlePinned); kept != "" {
			title = kept
		}
	}
	if title != "" {
		state.SetTitlePinnedWithoutPersist(title)
	}
	if !system {
		state.ReplaceRulesCatalog(DiscoverRules(active, cwd))
	}
	state.SetPersistHook(m.makePersist(state))

	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("subagent session creation cancelled: %w", err)
	}

	// Reserve the live entry before the bundle exists on disk. The HTTP read
	// path serves a live session when it finds one and loads the bundle
	// otherwise; registering first means a transcript read racing this call
	// finds the one state the child will run with, never a second state built
	// from a half-written bundle.
	// The parent must be live and not under deletion at the moment of the
	// publish, decided under the same lock DeleteSessionTree's rescan reads,
	// so a child cannot slip in between the delete's snapshot and its removal.
	if hook := m.testHooks.beforeSubagentPublish; hook != nil {
		hook(state)
	}
	m.mu.Lock()
	var displaced *State
	if occupant, occupied := m.sessions[id]; occupied {
		switch {
		case prior == nil:
			m.mu.Unlock()
			return nil, fmt.Errorf("subagent session id already active: %s", id)
		case occupant.childRun:
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: subagent session %s is still running", ErrChildLive, id)
		}
		// A copy of the finished transcript a surface loaded to show it: the
		// run takes the entry over, so every later read follows the run, and
		// the copy never writes the bundle again (supersede).
		displaced = occupant
	}
	if _, live := m.sessions[parentID]; !live {
		m.mu.Unlock()
		return nil, fmt.Errorf("subagent parent session is not live: %s", parentID)
	}
	if m.isDeleting(parentID) {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: parent %s", ErrSessionDeleting, parentID)
	}
	if m.isDeleting(id) {
		// A resumed child that is being deleted on its own.
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: %s", ErrSessionDeleting, id)
	}
	if displaced != nil {
		displaced.supersede()
	}
	m.sessions[id] = state
	m.mu.Unlock()
	if displaced != nil {
		displaced.CloseAll()
	}
	if hook := m.testHooks.afterSubagentPublish; hook != nil {
		hook(state)
	}

	// Everything after the publish rolls back on failure: the live entry goes,
	// and so does a bundle this call created, so no half-built child snapshot
	// without its metadata survives to be listed or loaded later. The child
	// belongs to the parent's bundle, so its path is the parent's plus the
	// child folder - known here, before the layout exists. A resumed child's
	// bundle is the earlier runs' record and is never removed here.
	sessionPath := filepath.Join(m.store.SessionPath(parentID), ChildSessionsDirName, id)
	if prior != nil {
		sessionPath = prior.Dir
	}
	_, statErr := os.Stat(sessionPath)
	createdBundle := prior == nil && os.IsNotExist(statErr)
	failed := true
	defer func() {
		if !failed {
			return
		}
		m.mu.Lock()
		if m.sessions[id] == state {
			delete(m.sessions, id)
		}
		m.mu.Unlock()
		state.CloseAll()
		if createdBundle {
			_ = os.RemoveAll(sessionPath)
			m.store.ForgetChildDir(id)
			// Building the layout creates the folders above it too, so a
			// delete that removed the parent between the checks would find
			// its bundle back. Remove refuses a directory that holds
			// anything, so this prunes what this call resurrected and never
			// touches a parent that is still there.
			childrenDir := filepath.Dir(sessionPath)
			_ = os.Remove(childrenDir)
			_ = os.Remove(filepath.Dir(childrenDir))
		}
	}()

	// The child's bundle is built inside the parent's, so writing it recreates
	// the parent's own folder when a delete has just removed it. The mark is
	// read once more here, before anything reaches the disk.
	if err := m.refuseIfParentDeleting(id, state, parentID); err != nil {
		return nil, err
	}
	// A resumed child read its bundle before the publish. A delete that ran to
	// its end in between removed it; writing the transcript read before would
	// bring a deleted session back. From the publish on, a delete sees the
	// live run and stops it before it removes anything.
	if prior != nil {
		if _, err := os.Stat(filepath.Join(prior.Dir, sessionMetaFile)); os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s was deleted before it could be resumed", ErrSessionGone, id)
		} else if err != nil {
			return nil, fmt.Errorf("resume subagent session %s: %w", id, err)
		}
	}

	var sessionDir string
	if prior != nil {
		// The child's own bundle, where the earlier run left it and built its
		// layout. It is only used, never rebuilt: building a layout writes a
		// session.json where none is, which would bring back a bundle a delete
		// removed in the meantime.
		sessionDir = prior.Dir
	} else {
		sessionDir, err = m.store.EnsureChildLayout(parentID, id)
		if err != nil {
			return nil, fmt.Errorf("subagent session layout: %w", err)
		}
	}
	state.setSessionDir(sessionDir)
	if prior != nil {
		restoreContextBreakdown(state)
	}

	if spec.ConnectMCP {
		dialCtx, cancel := context.WithTimeout(ctx, subagentMCPDialTimeout)
		if spec.ProjectMCPTools != nil {
			m.connectProjectSubagentMCP(dialCtx, state, spec.ProjectMCPTools)
		} else {
			m.connectConfiguredMCPServers(dialCtx, state)
			m.connectSessionMCPServers(dialCtx, state, spec.ClientMCPServers)
		}
		cancel()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("subagent session creation cancelled: %w", err)
	}

	// A run without a parent to inherit names from decides its tool set here,
	// with the MCP names known, and before the first save. The turn starts
	// only after this call returns, so the empty set stored above is never
	// what the model is offered.
	if spec.ResolveTools != nil {
		resolved := spec.ResolveTools(mcpToolNames(state))
		if len(resolved) == 0 {
			return nil, fmt.Errorf("subagent %q would have no tools at all on model %s: its definition, its mode and the toolset the model names (models[].toolset) leave nothing",
				name, state.EffectiveModelID(m.Cfg()))
		}
		state.SetSubagentTools(resolved)
	}

	// A deletion that ran while this call was in flight has dropped the live
	// entry or marked the parent; the bundle must not be written after that,
	// or it would outlive the tree it belongs to.
	if err := m.refuseIfParentDeleting(id, state, parentID); err != nil {
		return nil, err
	}

	// The first save is what makes the bundle a child on disk; without it a
	// later read would load a generic session, so it is fatal, not a warning.
	// A resumed child's bundle already is one, and it is not written before
	// the run holds the child's turn lock: the run's first message saves it,
	// so a second process resuming the same child at the same moment is
	// refused at that lock with nothing of its own on disk.
	if prior == nil {
		if err := m.store.Save(state); err != nil {
			return nil, fmt.Errorf("initial subagent session save: %w", err)
		}
	}
	failed = false
	if prior != nil {
		m.log.Info("subagent session resumed", "id", id, "parent", parentID, "agent", name, "task", spec.TaskID, "messages", len(prior.Messages))
	} else {
		m.log.Info("subagent session created", "id", id, "parent", parentID, "agent", name, "task", spec.TaskID)
	}
	return state, nil
}

// ChildTranscriptOnDisk reports whether the bundle of childID inside the
// bundle at parentSessionDir holds a run of the subagent name: the transcript
// a resumed run would continue. A run whose child session was never created
// left no bundle, a child deleted since has none any more, and a process that
// died between building the layout and the child's first save left a bare
// layout whose session.json names no subagent; all three answer false. An
// error is a bundle that is there but cannot be read, which is not the same
// as one that is gone.
func ChildTranscriptOnDisk(parentSessionDir, childID, name string) (bool, error) {
	dir := strings.TrimSpace(parentSessionDir)
	id := strings.TrimSpace(childID)
	if dir == "" || ValidateFolderSessionID(id) != nil {
		return false, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, ChildSessionsDirName, id, sessionMetaFile))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var meta SessionMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return false, fmt.Errorf("session.json of %s: %w", id, err)
	}
	return strings.TrimSpace(meta.SubagentName) == strings.TrimSpace(name), nil
}

// SameDirectory reports whether two paths name one directory. When both exist
// it asks the file system (os.SameFile), which also settles a case-insensitive
// file system's different spellings of one folder; otherwise it compares the
// absolute, cleaned paths with symlinks resolved where they can be, ignoring
// case on Windows.
func SameDirectory(a, b string) bool {
	if fa, err := os.Stat(a); err == nil {
		if fb, err := os.Stat(b); err == nil {
			return os.SameFile(fa, fb)
		}
	}
	canon := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		return filepath.Clean(p)
	}
	ca, cb := canon(a), canon(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// childRunning reports whether a run of the subagent runtime holds id live,
// as opposed to a surface's copy of a finished child's transcript.
func (m *Manager) childRunning(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	occupant := m.sessions[id]
	return occupant != nil && occupant.childRun
}

// resumableChildSnapshot reads the bundle of the child a run resumes and
// checks it is one: a child spawned by parentID under the definition name,
// not a scheduled run and not a session somebody started.
func (m *Manager) resumableChildSnapshot(id, parentID, name string) (*LoadedSnapshot, error) {
	snap, err := m.store.ReadSnapshot(id)
	if err != nil {
		return nil, fmt.Errorf("resume subagent session %s: %w", id, err)
	}
	switch {
	case !snap.Meta.IsSubagentRun():
		return nil, fmt.Errorf("resume subagent session: %s is not a subagent session", id)
	case strings.TrimSpace(snap.Meta.ParentSessionID) != parentID ||
		filepath.Dir(snap.Dir) != filepath.Join(m.store.SessionPath(parentID), ChildSessionsDirName):
		// The metadata and the place of the bundle both say whose child it
		// is; the run writes into that bundle, so both must name this parent.
		return nil, fmt.Errorf("resume subagent session: %s is a child of %s, not of %s", id, snap.Meta.ParentSessionID, parentID)
	case strings.TrimSpace(snap.Meta.SchedulerJobID) != "":
		return nil, fmt.Errorf("resume subagent session: %s is a run of scheduler job %q", id, snap.Meta.SchedulerJobID)
	case strings.TrimSpace(snap.Meta.SubagentName) != name:
		return nil, fmt.Errorf("resume subagent session: %s is a run of subagent %q, not %q", id, snap.Meta.SubagentName, name)
	}
	return snap, nil
}

// restoreChildTranscript seeds a resumed child with what its bundle holds, so
// the first save of the resumed run keeps the transcript, the log and the plan
// the earlier runs left instead of writing an empty session over them.
// Permission grants are left behind on purpose: a grant belongs to the run it
// was given in, and the resumed run is decided afresh against the parent and
// the definition as they are now, so nothing an earlier run was allowed
// carries over.
func restoreChildTranscript(st *State, snap *LoadedSnapshot) {
	// The stored transcript is seeded as written, holes included: unanswered
	// calls of the earlier run are closed only on the outbound projection
	// (RepairMissingToolResults in the resumed run's request building), so the
	// file keeps saying no result was recorded instead of gaining one.
	st.ReplaceMessagesWithoutPersist(snap.Messages)
	st.SetPlanWithoutPersist(snap.Plan)
	st.RestoreUILogWithoutPersist(snap.UILog)
	st.RestoreActivityFromSnapshot(snap.Meta.ActivitySeq, snap.Meta.ReadActivitySeq, snap.Meta.LastErrorSeq)
	st.RestoreHookContextWithoutPersist(snap.Meta.HookContext)
	st.SetTagsWithoutPersist(snap.Meta.Tags)
	st.SetOriginWithoutPersist(snap.Meta.Origin)
}

// mcpToolNames lists every MCP tool the session can call, in the server__tool
// spelling the registry and the tool set use, honouring the session's filter.
func mcpToolNames(st *State) []string {
	allowed := st.GetMCPToolFilter()
	var names []string
	for _, client := range st.GetMCPClients() {
		for _, t := range client.Tools() {
			if !allowed(client.Name(), t.Name) {
				continue
			}
			names = append(names, client.Name()+"__"+t.Name)
		}
	}
	return names
}

// refuseIfParentDeleting answers ErrSessionDeleting when the child's live entry
// is gone or its parent - or, for a resumed child, the child itself - is being
// removed, so nothing of the child is written into a tree that is on its way
// out.
func (m *Manager) refuseIfParentDeleting(id string, state *State, parentID string) error {
	m.mu.Lock()
	stillLive := m.sessions[id] == state
	parentDeleting := m.isDeleting(parentID)
	childDeleting := m.isDeleting(id)
	m.mu.Unlock()
	if !stillLive || parentDeleting {
		return fmt.Errorf("%w: parent %s", ErrSessionDeleting, parentID)
	}
	if childDeleting {
		return fmt.Errorf("%w: %s", ErrSessionDeleting, id)
	}
	return nil
}

// isDeleting reports whether DeleteSessionTree is removing the session.
func (m *Manager) isDeleting(id string) bool {
	m.deletingMu.Lock()
	defer m.deletingMu.Unlock()
	return m.deleting[strings.TrimSpace(id)] > 0
}

// markDeleting raises or lowers the deletion mark of each id. The mark is a
// count, so concurrent deletes covering the same session keep it raised until
// the last one finishes.
func (m *Manager) markDeleting(ids []string, on bool) {
	m.deletingMu.Lock()
	defer m.deletingMu.Unlock()
	if m.deleting == nil {
		m.deleting = map[string]int{}
	}
	for _, id := range ids {
		if on {
			m.deleting[id]++
			continue
		}
		if m.deleting[id] > 1 {
			m.deleting[id]--
		} else {
			delete(m.deleting, id)
		}
	}
}

// deleteSettleTimeout bounds how long DeleteSessionTree waits for a cancelled
// turn to release. A turn still running afterwards aborts the deletion: a
// runner that ignores its context is a bug elsewhere, and removing the bundle
// under it would only turn that bug into a resurrected session.
var deleteSettleTimeout = 15 * time.Second

// cancelAndAwaitTurns cancels the running turn of every node and waits until
// none of them is active in this process, so no persist hook fires after the
// bundle is gone. It returns ErrTurnNotSettled when a turn outlives the wait.
func (m *Manager) cancelAndAwaitTurns(nodes []SessionTreeNode) error {
	for _, n := range nodes {
		if st := m.getSession(n.ID); st != nil {
			st.SetUserCancelledTurn()
			st.Cancel()
		}
	}
	deadline := time.Now().Add(deleteSettleTimeout)
	for {
		busy := ""
		for _, n := range nodes {
			if m.SessionTurnActiveInProcess(n.ID) {
				busy = n.ID
				break
			}
		}
		if busy == "" {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("%w: %s", ErrTurnNotSettled, busy)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// RunSubagentTurn runs the child's one and only prompt turn through the normal
// prompt path (turn lock, activity edges, cross-process cancel, persistence),
// carrying the internal option that lets it past the read-only guard.
func (m *Manager) RunSubagentTurn(ctx context.Context, sessionID string, prompt []acp.ContentBlock, sender acp.UpdateSender) (*acp.SessionPromptResult, error) {
	lock, _ := ctx.Value(subagentResumeLockKey{}).(subagentResumeLock)
	parts, _ := ctx.Value(subagentTurnPartsKey{}).([]acp.ImagePartRef)
	ctx = WithSubagentTurnParts(ctx, nil)
	return m.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{
		SessionID:  sessionID,
		Prompt:     prompt,
		ImageParts: parts,
	}, sender, &PromptRunOpts{subagentTurn: true, SkipTurnLock: lock.manager == m && lock.childID == sessionID})
}

// RetireSubagentSession drops a finished child from the live map, closing its
// MCP clients. The bundle stays on disk and serves the transcript from now on.
// Callers stop the tasks the child owns before retiring it.
func (m *Manager) RetireSubagentSession(sessionID string) {
	m.ForgetLiveSession(strings.TrimSpace(sessionID))
}

// RemoveRetiredChild deletes the bundle of a finished child session together
// with any descendants: retention of memory runs uses it to drop the oldest
// ones. It refuses, with ErrChildLive and nothing removed, a session of the
// tree that is still live in this process or still owns a running task; a
// session that is not a child at all is refused too, so a caller can never
// reach a chat through it.
func (m *Manager) RemoveRetiredChild(childID string, pool *bgtask.Pool) error {
	id := strings.TrimSpace(childID)
	if err := ValidateFolderSessionID(id); err != nil {
		return err
	}
	if m.store == nil || m.store.Root == "" {
		return fmt.Errorf("session store unavailable")
	}
	nodes, err := m.SessionTree(id)
	if err != nil {
		return err
	}
	dir := m.store.SessionPath(id)
	if !nodes[0].SubagentRun {
		// Nothing on disk and nothing live: the bundle is already gone, and
		// removing it again is a no-op. A session that exists but is not a
		// child is refused.
		if _, statErr := os.Stat(dir); os.IsNotExist(statErr) && m.getSession(id) == nil {
			return nil
		}
		return fmt.Errorf("session %s is not a child session", id)
	}
	for _, n := range nodes {
		if m.getSession(n.ID) != nil {
			return fmt.Errorf("%w: %s", ErrChildLive, n.ID)
		}
		if pool == nil {
			continue
		}
		for _, t := range pool.List(n.ID) {
			if !t.Status.Finished() {
				return fmt.Errorf("%w: %s owns the running task %s", ErrChildLive, n.ID, t.ID)
			}
		}
	}
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove child session %s: %w", id, err)
	}
	for _, n := range nodes {
		m.store.ForgetChildDir(n.ID)
	}
	return nil
}

// subagentParentOf names the parent for error messages.
func subagentParentOf(st *State) string {
	if meta := st.Subagent(); meta != nil && meta.ParentSessionID != "" {
		return meta.ParentSessionID
	}
	return "an unknown parent session"
}

// liveSubagentTaskID is the task of the run working on a child right now, or
// "" when no run holds it. A resumed child's bundle still names the earlier
// run's task until the new run's first save, and the task a delete has to
// stop is the one running.
func (m *Manager) liveSubagentTaskID(id string) string {
	st := m.getSession(id)
	if st == nil || !st.childRun {
		return ""
	}
	if meta := st.Subagent(); meta != nil {
		return strings.TrimSpace(meta.TaskID)
	}
	return ""
}

// SessionTreeNode is one session in a delete tree: the requested root or a
// descendant spawned under it.
type SessionTreeNode struct {
	ID              string
	ParentSessionID string
	SubagentTaskID  string
	SubagentRun     bool
}

// SessionTree returns rootID followed by every descendant child session,
// breadth first (parents before their children). A child bundle is stored
// inside its parent's, so the tree on disk is the directory tree under the
// root's own bundle; a child published but not yet persisted is added from
// the live map.
func (m *Manager) SessionTree(rootID string) ([]SessionTreeNode, error) {
	if m.store == nil || m.store.Root == "" {
		return nil, fmt.Errorf("session store unavailable")
	}
	rootID = strings.TrimSpace(rootID)
	if err := ValidateFolderSessionID(rootID); err != nil {
		return nil, err
	}

	children := map[string][]SessionTreeNode{}
	indexed := map[string]bool{}
	var walk func(parentID, dir string, depth int)
	walk = func(parentID, dir string, depth int) {
		if depth >= maxChildNesting {
			return
		}
		for _, childDir := range m.store.childBundleDirs(dir) {
			if !isBundleDir(childDir) {
				continue
			}
			id := filepath.Base(childDir)
			node := SessionTreeNode{ID: id, ParentSessionID: parentID, SubagentTaskID: m.liveSubagentTaskID(id), SubagentRun: true}
			if node.SubagentTaskID == "" {
				if snap, err := m.store.readSnapshotAt(childDir, id); err == nil {
					node.SubagentTaskID = strings.TrimSpace(snap.Meta.SubagentTaskID)
				}
			}
			children[parentID] = append(children[parentID], node)
			indexed[id] = true
			walk(id, childDir, depth+1)
		}
	}
	walk(rootID, m.store.SessionPath(rootID), 0)
	// A child that is published but not yet persisted exists only in the
	// live map; the tree must see it too, or a delete racing its creation
	// would leave it behind.
	m.mu.RLock()
	for id, st := range m.sessions {
		if indexed[id] {
			continue
		}
		meta := st.Subagent()
		if meta == nil || strings.TrimSpace(meta.ParentSessionID) == "" {
			continue
		}
		parent := strings.TrimSpace(meta.ParentSessionID)
		children[parent] = append(children[parent], SessionTreeNode{
			ID:              id,
			ParentSessionID: parent,
			SubagentTaskID:  strings.TrimSpace(meta.TaskID),
			SubagentRun:     true,
		})
		indexed[id] = true
	}
	m.mu.RUnlock()

	root := SessionTreeNode{ID: rootID}
	if snap, err := m.store.ReadSnapshot(rootID); err == nil && snap.Meta.IsSubagentRun() {
		root.SubagentRun = true
		root.ParentSessionID = strings.TrimSpace(snap.Meta.ParentSessionID)
		root.SubagentTaskID = m.liveSubagentTaskID(rootID)
		if root.SubagentTaskID == "" {
			root.SubagentTaskID = strings.TrimSpace(snap.Meta.SubagentTaskID)
		}
	} else if st := m.getSession(rootID); st != nil {
		if meta := st.Subagent(); meta != nil {
			root.SubagentRun = true
			root.ParentSessionID = meta.ParentSessionID
			root.SubagentTaskID = meta.TaskID
		}
	}

	out := []SessionTreeNode{root}
	seen := map[string]bool{rootID: true}
	for i := 0; i < len(out); i++ {
		for _, child := range children[out[i].ID] {
			if seen[child.ID] {
				continue
			}
			seen[child.ID] = true
			out = append(out, child)
		}
	}
	return out, nil
}

// DeleteSessionTree removes a session together with every child session it
// spawned, in an order that leaves no writer behind:
//
//  0. every node is marked as deleting (new turns are refused) and its active
//     turn, if any, is cancelled and awaited; a turn that does not stop within
//     the settle timeout aborts the deletion with ErrTurnNotSettled;
//  1. every node's representing task is stopped and awaited, root to leaf
//     (a child's task lives under its parent session, so this reaches a
//     running child and a running descendant alike);
//  2. every remaining task of every node is stopped (background commands the
//     children left running);
//  3. live entries are dropped and bundles removed deepest first, the
//     requested session last.
//
// pool may be nil when no task pool exists (tests without a pool).
func (m *Manager) DeleteSessionTree(rootID string, pool *bgtask.Pool) error {
	nodes, err := m.SessionTree(rootID)
	if err != nil {
		return err
	}
	if hook := m.testHooks.afterTreeScan; hook != nil {
		hook(rootID)
	}
	// From here on a new turn against any node is refused, a new child under
	// any node is refused, and an active turn is cancelled and awaited: a turn
	// that outlived the delete would recreate the bundle through its persist
	// hook (atomic writes MkdirAll their target). The tree is rescanned after
	// marking until no unmarked node appears, so a child published between
	// the first snapshot and the mark is caught rather than orphaned.
	marked := map[string]bool{}
	mark := func(ns []SessionTreeNode) {
		ids := make([]string, 0, len(ns))
		for _, n := range ns {
			if !marked[n.ID] {
				marked[n.ID] = true
				ids = append(ids, n.ID)
			}
		}
		m.markDeleting(ids, true)
	}
	mark(nodes)
	defer func() {
		ids := make([]string, 0, len(marked))
		for id := range marked {
			ids = append(ids, id)
		}
		m.markDeleting(ids, false)
	}()
	stable := false
	for round := 0; round < maxTreeRescans; round++ {
		again, err := m.SessionTree(rootID)
		if err != nil {
			return err
		}
		fresh := 0
		for _, n := range again {
			if !marked[n.ID] {
				fresh++
			}
		}
		nodes = again
		if fresh == 0 {
			stable = true
			break
		}
		mark(again)
	}
	if !stable {
		return fmt.Errorf("%w: %s", ErrTreeUnstable, rootID)
	}
	if err := m.cancelAndAwaitTurns(nodes); err != nil {
		return err
	}
	locks := make(map[string]func())
	defer func() {
		for _, unlock := range locks {
			unlock()
		}
	}()
	for round := 0; ; round++ {
		if round >= maxTreeRescans {
			return fmt.Errorf("%w: %s", ErrTreeUnstable, rootID)
		}
		for _, n := range nodes {
			if _, ok := locks[n.ID]; ok {
				continue
			}
			dir := m.store.SessionPath(n.ID)
			if _, err := os.Stat(dir); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return fmt.Errorf("stat session %s: %w", n.ID, err)
			}
			unlock, err := m.acquireDeleteTurnLock(n.ID, dir)
			if err != nil {
				if errors.Is(err, ErrSessionTurnBusy) {
					return &SessionDeleteConflict{SessionID: n.ID, Cause: ErrSessionTurnBusy}
				}
				return fmt.Errorf("lock session %s: %w", n.ID, err)
			}
			locks[n.ID] = unlock
		}
		again, err := m.SessionTree(rootID)
		if err != nil {
			return err
		}
		fresh := false
		for _, n := range again {
			if !marked[n.ID] {
				fresh = true
			}
		}
		if !fresh {
			nodes = again
			break
		}
		mark(again)
		if err := m.cancelAndAwaitTurns(again); err != nil {
			return err
		}
		nodes = again
	}
	for _, n := range nodes {
		if err := m.refuseForeignTasks(n.ID, pool); err != nil {
			return err
		}
		if n.SubagentRun && n.ParentSessionID != "" && n.SubagentTaskID != "" {
			if err := m.refuseForeignTask(n.ParentSessionID, n.SubagentTaskID, pool); err != nil {
				return err
			}
		}
	}
	if pool != nil {
		for _, n := range nodes {
			if n.SubagentRun && n.ParentSessionID != "" && n.SubagentTaskID != "" {
				for _, task := range pool.List(n.ParentSessionID) {
					if task.ID != n.SubagentTaskID {
						continue
					}
					if _, err := pool.StopWithTimeout(n.ParentSessionID, task.ID, deleteSettleTimeout); err != nil && !errors.Is(err, bgtask.ErrNotFound) {
						return sessionTaskStopError(n.ID, task.ID, err)
					}
					break
				}
			}
		}
		for _, n := range nodes {
			for _, task := range pool.List(n.ID) {
				if task.Status.Finished() {
					continue
				}
				if _, err := pool.StopWithTimeout(n.ID, task.ID, deleteSettleTimeout); err != nil && !errors.Is(err, bgtask.ErrNotFound) {
					return sessionTaskStopError(n.ID, task.ID, err)
				}
			}
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		m.ForgetLiveSession(n.ID)
		if err := os.RemoveAll(m.store.SessionPath(n.ID)); err != nil && !os.IsNotExist(err) {
			return &SessionRemovalError{SessionID: n.ID, Cause: err}
		}
		// The bundle is gone; the index must not answer for it again, or an
		// id minted later could be resolved to the path this one had.
		m.store.ForgetChildDir(n.ID)
	}
	m.publishExtensionSessionEvent("session.deleted", rootID)
	return nil
}

func (m *Manager) refuseForeignTasks(id string, pool *bgtask.Pool) error {
	return m.refuseForeignTask(id, "", pool)
}

func (m *Manager) refuseForeignTask(id, taskID string, pool *bgtask.Pool) error {
	managed := map[string]bgtask.Snapshot{}
	if pool != nil {
		for _, task := range pool.List(id) {
			managed[task.ID] = task
		}
	}
	for _, task := range bgtask.LoadPersisted(m.store.SessionPath(id)) {
		if taskID != "" && task.ID != taskID {
			continue
		}
		if task.Status != bgtask.StatusOrphaned || task.PID <= 0 {
			continue
		}
		if own, ok := managed[task.ID]; ok && own.PID == task.PID && own.ProcessStartedAt.Equal(task.ProcessStartedAt) {
			continue
		}
		if platform.ProcessGroupAlive(task.PID, task.ProcessStartedAt) {
			return &SessionDeleteConflict{SessionID: id, Cause: ErrForeignSessionTask}
		}
	}
	return nil
}
