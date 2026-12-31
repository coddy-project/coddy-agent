// Package remote implements a client for a remote coddy serve server: it
// speaks the OpenAI-compatible SSE surface plus the /coddy REST routes and
// exposes them behind the same handler methods session.Manager offers, so the
// console and ACP surfaces can run against a remote agent unchanged.
package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// Options configures a remote coddy connection.
type Options struct {
	// BaseURL is the remote server origin, e.g. "http://nas02:19980".
	BaseURL string
	// Token is the optional bearer credential (httpserver.auth_token on the server).
	Token string
	// Log receives client diagnostics; nil uses slog.Default().
	Log *slog.Logger
	// HTTPClient overrides the transport; nil uses a dedicated client.
	HTTPClient *http.Client
	// LocalCWD scopes --continue to the launch folder when using private IPC.
	LocalCWD string
	// Insecure marks a plain-http non-loopback target: the bearer token
	// travels cleartext, so surfaces warn the operator once.
	Insecure bool
}

// Handler is a remote-backed implementation of the session handler surface
// (acp.Handler plus the extras the console uses on session.Manager).
type Handler struct {
	opts Options
	hc   *http.Client
	log  *slog.Logger

	mu       sync.Mutex
	sender   acp.UpdateSender
	sessions map[string]*sessionState
	// closed holds the ids this client closed on the connection: the server
	// keeps those sessions, so a prompt answering -32002 is how the closed
	// session stays closed here until a load, a resume or a new turn of the
	// operator's reopens it. Guarded by mu.
	closed    map[string]bool
	preferred string
	// nextOrigin is the origin the next HandleSessionNew asks the server to
	// record on a session it creates (SetNextSessionOrigin).
	nextOrigin  string
	models      []remoteModel
	profiles    []acp.SessionMode
	defModel    string
	controlCtx  context.Context
	controlStop context.CancelFunc
	activitySeq uint64
	// serverToolsets are the presets GET /coddy/info named with the catalog.
	serverToolsets []string

	// serverPermission is the server's default for new sessions as the last
	// settings snapshot named it: what a session the server has not pinned
	// yet runs under. Guarded by mu.
	serverPermission string

	// cancelWG tracks server-side cancels posted from HandleSessionCancel.
	cancelWG sync.WaitGroup

	// usageState caches which providers the server reported as having no
	// usage source (usage.go).
	usageState

	// eventsState is the background subscription to the server's event stream
	// (events.go), which is how this client hears about a shared session.
	eventsState

	// detachedPromptsState holds the permission prompts of background
	// subagents the server announced on that stream (detached_prompts.go).
	detachedPromptsState

	// followState is the woken turns this client follows on the composer
	// relay (follow.go).
	followState
}

type sessionState struct {
	// createOrigin is the origin the server is asked to record when the first
	// prompt creates this session (X-Coddy-Session-Origin); empty for a
	// session that exists on the server already.
	createOrigin       string
	mode               string
	modelID            string
	reasoning          string
	serviceTier        string
	serviceTierChoices []string
	// permissionMode mirrors the server session's permission mode, and
	// settingsVersion the last settings snapshot adopted (settings.go).
	permissionMode  string
	settingsVersion uint64
	// pendingSettings are changes held for a session the server has not
	// created yet; they ride in at the start of its first prompt.
	pendingSettings  []session.SettingsChange
	pendingReplay    []messageRow
	pendingUILog     []session.UILogEntry
	turn             *remoteTurn
	activityRevision uint64
	queue            queueOrder
	// historyRev is the messagesRev of the transcript this client loaded, and
	// historyLoaded whether it loaded one (follow.go).
	historyRev    uint64
	historyLoaded bool
	// Only session/new can mark a chat client-only. A missing or deleted ID
	// must never implicitly turn an append into a create.
	clientOnly bool

	// reasoningChoices are the levels the last snapshot offered for
	// choicesModel: the model's own plus off where its provider can turn
	// thinking off, which the model list does not name.
	reasoningChoices []string
	choicesModel     string
	// toolset and toolsetChoices mirror the last snapshot's; no choices
	// means the server has no preset.
	toolset        string
	toolsetChoices []string
	// overrides are what the last snapshot said the session changed for its
	// running and next turns.
	overrides []acp.TurnOverride

	// goal mirrors the session goal and goalVersion the version of the
	// snapshot adopted last (goal.go).
	goal        *acp.SessionGoal
	goalVersion uint64
}

// remoteTurn is the identity of one locally admitted request, not the server's
// activity: a browser-owned turn has no local request or cancellation hook.
type remoteTurn struct {
	cancel    context.CancelFunc
	cancelled bool
	sender    acp.UpdateSender
}

type remoteModel struct {
	ID                 string
	OwnedBy            string
	Multimodal         bool
	ServiceTierChoices []string
	ReasoningLevels    []string
	ReasoningDefault   string
	Toolset            string
}

// NewHandler validates options and returns a disconnected handler; the first
// session call performs the initial catalog fetch.
func NewHandler(opts Options) (*Handler, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("remote: base URL is required")
	}
	opts.BaseURL = base
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	controlCtx, controlStop := context.WithCancel(context.Background())
	return &Handler{
		opts:        opts,
		hc:          hc,
		log:         log,
		sessions:    map[string]*sessionState{},
		controlCtx:  controlCtx,
		controlStop: controlStop,
	}, nil
}

// SetServer registers the surface sender that receives session updates and
// answers permission or question prompts (mirrors Manager.SetServer).
func (h *Handler) SetServer(sender acp.UpdateSender) {
	h.mu.Lock()
	h.sender = sender
	h.mu.Unlock()
}

// BaseURL reports the remote origin (for banners and diagnostics).
func (h *Handler) BaseURL() string { return h.opts.BaseURL }

// session returns (creating if needed) the local state for a session id.
func (h *Handler) session(id string) *sessionState {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, ok := h.sessions[id]
	if !ok {
		st = &sessionState{mode: "agent"}
		h.sessions[id] = st
	}
	return st
}

// beginTurn registers the cancel hook for one in-flight turn.
func (h *Handler) beginTurn(st *sessionState, cancel context.CancelFunc, sender acp.UpdateSender) (*remoteTurn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st.turn != nil {
		return nil, fmt.Errorf("remote coddy: the session is busy (another local request is running)")
	}
	turn := &remoteTurn{cancel: cancel, sender: sender}
	st.turn = turn
	return turn, nil
}

// endTurn drops the cancel hook and reports whether the turn was cancelled.
func (h *Handler) endTurn(st *sessionState, turn *remoteTurn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st.turn == turn {
		st.turn = nil
	}
	return turn.cancelled
}

// rememberEffectiveModel records the model the server reports for a turn so
// later config options show the real selection.
func (h *Handler) rememberEffectiveModel(id, model string) {
	st := h.session(id)
	h.mu.Lock()
	if st.modelID == "" {
		st.modelID = model
	}
	h.mu.Unlock()
}

// currentSender returns the registered surface sender.
func (h *Handler) currentSender() acp.UpdateSender {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sender
}

// ---- acp.Handler ----

// HandleInitialize advertises the same capabilities as a local agent; the
// remote server owns tools, skills, and MCP.
func (h *Handler) HandleInitialize(_ context.Context, params acp.InitializeParams) (*acp.InitializeResult, error) {
	h.log.Info("initialize (remote)", "client", params.ClientInfo, "remote", h.opts.BaseURL)
	return &acp.InitializeResult{
		ProtocolVersion: acp.ProtocolVersion,
		AgentCapabilities: acp.AgentCapabilities{
			LoadSession: true,
			// The remote server lists, deletes and resumes sessions, and this
			// handler proxies all three. additionalDirectories is left out:
			// the remote dialect does not carry the extra roots yet, so
			// advertising it would promise a scoping this connection cannot
			// report back.
			SessionCapabilities: &acp.SessionCaps{
				List:   &acp.SessionListCapabilities{},
				Delete: &acp.SessionDeleteCapabilities{},
				Resume: &acp.SessionResumeCapabilities{},
				Close:  &acp.SessionCloseCapabilities{},
			},
			PromptCapabilities: &acp.PromptCapabilities{EmbeddedContext: true},
		},
		AgentInfo: acp.ImplementationInfo{
			Name:    acp.AgentName,
			Title:   acp.AgentTitle + " (remote)",
			Version: version.Get(),
		},
		AuthMethods: []acp.AuthMethod{},
	}, nil
}

// HandleSessionNew mints a session id for the remote server. A preferred id
// (console --session-id / -c) that already exists remotely is reopened: its
// transcript replays once the surface signals readiness.
func (h *Handler) HandleSessionNew(ctx context.Context, params acp.SessionNewParams) (*acp.SessionNewResult, error) {
	if err := h.ensureModels(ctx); err != nil {
		return nil, err
	}
	h.mu.Lock()
	preferred := h.preferred
	h.preferred = ""
	origin := h.nextOrigin
	h.nextOrigin = ""
	h.mu.Unlock()

	id := preferred
	if id == "" {
		// The same shape every session carries; the server pins the bundle
		// under this exact id on the first prompt (EnsureHTTPSession).
		id = session.NewSessionID()
	} else if err := session.ValidateFolderSessionID(id); err != nil {
		return nil, fmt.Errorf("session/new: %w", err)
	}

	st := h.session(id)
	fresh := preferred == ""
	if preferred != "" {
		msgs, err := h.sessionMessages(ctx, id)
		switch {
		case isNotFound(err):
			// no such session remotely: a fresh one starts under this id
			fresh = true
		case err != nil:
			return nil, fmt.Errorf("session/new: reopen %s: %w", id, err)
		case err == nil:
			h.mu.Lock()
			st.pendingReplay = msgs.Messages
			st.pendingUILog = msgs.UILog
			st.historyRev, st.historyLoaded = msgs.MessagesRev, true
			if msgs.Settings == nil {
				if msgs.SelectedModelID != "" {
					st.modelID = msgs.SelectedModelID
				}
				st.reasoning = msgs.SelectedReasoning
				st.serviceTier = msgs.SelectedServiceTier
				if msgs.Mode != "" {
					st.mode = msgs.Mode
				}
			}
			h.mu.Unlock()
			if msgs.Settings != nil {
				h.mirrorSettings(id, *msgs.Settings)
			}
			if msgs.Goal != nil {
				h.mirrorGoal(id, msgs.Goal.Goal, msgs.Goal.Version)
			}
		}
	}

	h.mu.Lock()
	st.clientOnly = fresh
	if fresh && origin != "" {
		// The server creates the bundle on the first prompt, and records the
		// origin only then: the header is harmless on any later one.
		st.createOrigin = origin
	}
	h.mu.Unlock()

	h.log.Info("remote session created", "id", id, "remote", h.opts.BaseURL)
	// A session a close put away comes back when the operator opens it again
	// under the same id.
	h.reopenSession(id)
	// A reopened session may have a background subagent already waiting.
	h.offerDetachedPromptsFor(id)
	return &acp.SessionNewResult{
		SessionID:     id,
		Modes:         h.modeState(st),
		ConfigOptions: h.configOptions(st),
	}, nil
}

// HandleSessionLoad replays a remote session transcript to the sender.
func (h *Handler) HandleSessionLoad(ctx context.Context, params acp.SessionLoadParams) (*acp.SessionLoadResult, error) {
	msgs, st, err := h.openRemoteSession(ctx, params.SessionID)
	if err != nil {
		return nil, fmt.Errorf("session/load: %w", err)
	}
	h.replayMessages(params.SessionID, msgs.Messages, msgs.UILog)
	// A background subagent of this session may have asked before the console
	// opened it; the server announced that prompt then, and it is shown now.
	h.offerDetachedPromptsFor(params.SessionID)
	return &acp.SessionLoadResult{
		Modes:         h.modeState(st),
		ConfigOptions: h.configOptions(st),
	}, nil
}

// HandleSessionResume brings a remote session back without replaying its
// transcript, for a client that keeps its own copy of the history.
func (h *Handler) HandleSessionResume(ctx context.Context, params acp.SessionResumeParams) (*acp.SessionResumeResult, error) {
	_, st, err := h.openRemoteSession(ctx, params.SessionID)
	if err != nil {
		return nil, fmt.Errorf("session/resume: %w", err)
	}
	// The transcript stays with the client, but a prompt a background subagent
	// of this session is waiting on is not history: it is shown as on a load.
	h.offerDetachedPromptsFor(params.SessionID)
	return &acp.SessionResumeResult{
		Modes:         h.modeState(st),
		ConfigOptions: h.configOptions(st),
	}, nil
}

// HandleSessionDelete removes a session and everything it spawned on the
// remote server, which is what an editor's delete of a session/list row means.
func (h *Handler) HandleSessionDelete(ctx context.Context, params acp.SessionDeleteParams) (*acp.SessionDeleteResult, error) {
	id := strings.TrimSpace(params.SessionID)
	if id == "" {
		return nil, fmt.Errorf("session/delete: empty session id")
	}
	if err := h.DeleteSession(ctx, id); err != nil {
		return nil, fmt.Errorf("session/delete: %w", err)
	}
	h.mu.Lock()
	delete(h.sessions, id)
	h.mu.Unlock()
	return &acp.SessionDeleteResult{}, nil
}

// HandleSessionClose lets go of the local mirror of a remote session. The
// server keeps the session and its bundle: closing is a statement about what
// this client holds, not about what exists on the server, so the two halves are
// the cancel the session would have got from session/cancel and the mirror this
// process drops. The id is remembered, because the mirror is built on demand
// and a prompt would otherwise start a fresh turn on a session the client just
// put away; loading or resuming it clears that. Like the server's own close it
// is idempotent, so a session this client never opened answers with the same
// empty object.
func (h *Handler) HandleSessionClose(ctx context.Context, params acp.SessionCloseParams) (*acp.SessionCloseResult, error) {
	id := strings.TrimSpace(params.SessionID)
	if id == "" {
		return nil, acp.InvalidParams("session/close: sessionId is required")
	}
	// The turn the server is running for this session is cancelled off the
	// caller's goroutine, as session/cancel does, and tracked so a surface
	// about to exit can wait for it.
	h.cancelWG.Add(1)
	go func() {
		defer h.cancelWG.Done()
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := h.cancelSession(cctx, id); err != nil {
			h.log.Debug("session/close cancel", "session", id, "error", err)
		}
	}()
	h.mu.Lock()
	delete(h.sessions, id)
	if h.closed == nil {
		h.closed = map[string]bool{}
	}
	h.closed[id] = true
	h.mu.Unlock()
	return &acp.SessionCloseResult{}, nil
}

// reopenSession marks a closed session live again, which a load, a resume or a
// session/new of the same id does.
func (h *Handler) reopenSession(id string) {
	h.mu.Lock()
	delete(h.closed, id)
	h.mu.Unlock()
}

// closedSession reports whether this client closed session id and nothing has
// reopened it since.
func (h *Handler) closedSession(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closed[id]
}

// openRemoteSession fetches a session's transcript and installs its settings on
// the local mirror, which is everything a load and a resume share: the two
// differ only in whether the transcript is then replayed to the client.
func (h *Handler) openRemoteSession(ctx context.Context, sessionID string) (*messagesResponse, *sessionState, error) {
	if err := h.ensureModels(ctx); err != nil {
		return nil, nil, err
	}
	id := strings.TrimSpace(sessionID)
	// Opening a session is what reopens it after a close.
	h.reopenSession(id)
	msgs, err := h.sessionMessages(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	st := h.session(id)
	h.mu.Lock()
	// The snapshot is the session's own settings, the permission mode among
	// them: what the console shows on entering the session. The top-level
	// selectedReasoning names what a running turn holds, so it stands in
	// only for a server that sends no snapshot.
	if msgs.Settings == nil {
		if msgs.SelectedModelID != "" {
			st.modelID = msgs.SelectedModelID
		}
		st.reasoning = msgs.SelectedReasoning
		st.serviceTier = msgs.SelectedServiceTier
		if msgs.Mode != "" {
			st.mode = msgs.Mode
		}
	}
	st.historyRev, st.historyLoaded = msgs.MessagesRev, true
	st.clientOnly = false
	h.mu.Unlock()
	if msgs.Settings != nil {
		h.mirrorSettings(id, *msgs.Settings)
	}
	// The goal is the session's too: the footer shows it on entering.
	if msgs.Goal != nil {
		h.mirrorGoal(id, msgs.Goal.Goal, msgs.Goal.Version)
	}
	return msgs, st, nil
}

// HandleSessionList lists the remote server's sessions (newest first). The
// local cwd filter does not apply: remote sessions live in the remote
// workspace.
func (h *Handler) HandleSessionList(ctx context.Context, params acp.SessionListParams) (*acp.SessionListResult, error) {
	cursor := ""
	if params.Cursor != nil {
		cursor = *params.Cursor
	}
	cwd := ""
	if params.CWD != nil {
		cwd = strings.TrimSpace(*params.CWD)
	}
	res, err := h.listSessions(ctx, cursor, cwd, false)
	if err != nil {
		return nil, err
	}
	out := &acp.SessionListResult{Sessions: []acp.SessionListInfo{}}
	for _, row := range res.Sessions {
		info := acp.SessionListInfo{SessionID: row.ID, CWD: row.CWD}
		if row.Title != "" {
			t := row.Title
			info.Title = &t
		}
		if row.UpdatedAt != "" {
			u := row.UpdatedAt
			info.UpdatedAt = &u
		}
		out.Sessions = append(out.Sessions, info)
	}
	if res.NextCursor != "" {
		c := res.NextCursor
		out.NextCursor = &c
	}
	return out, nil
}

// LatestSessionID is the session the server changed last, for --continue.
// The listing puts pinned sessions first whatever its order, so the answer is
// the newest stamp of the page rather than its first row; includePrint counts
// the runs of one-shot print mode, which only a print run continues.
func (h *Handler) LatestSessionID(ctx context.Context, includePrint bool) (string, error) {
	res, err := h.listSessions(ctx, "", h.opts.LocalCWD, includePrint)
	if err != nil {
		return "", fmt.Errorf("list remote sessions: %w", err)
	}
	latest, latestAt := "", time.Time{}
	for _, row := range res.Sessions {
		at, err := time.Parse(time.RFC3339Nano, row.UpdatedAt)
		if err != nil {
			at = time.Time{}
		}
		if latest == "" || at.After(latestAt) {
			latest, latestAt = row.ID, at
		}
	}
	if latest == "" {
		if h.opts.LocalCWD != "" {
			return "", fmt.Errorf("no previous session in %s (start one with `coddy` or use --resume)", h.opts.LocalCWD)
		}
		return "", errors.New(`no previous session on the remote server (run one first, e.g. coddy --remote <server> -p "...")`)
	}
	return latest, nil
}

// HandleSessionPrompt runs a turn against the registered surface sender.
func (h *Handler) HandleSessionPrompt(ctx context.Context, params acp.SessionPromptParams) (*acp.SessionPromptResult, error) {
	return h.HandleSessionPromptWithSender(ctx, params, h.currentSender(), nil)
}

// HandleSessionSetMode switches the agent/plan profile used for the next
// prompt. The mode lives client-side: the HTTP surface selects it per turn.
func (h *Handler) HandleSessionSetMode(_ context.Context, params acp.SessionSetModeParams) error {
	if !session.IsValidMode(params.ModeID) && !session.IsExtensionMode(params.ModeID) {
		return fmt.Errorf("unknown mode: %s", params.ModeID)
	}
	st := h.session(params.SessionID)
	h.mu.Lock()
	st.mode = params.ModeID
	h.mu.Unlock()
	if sender := h.currentSender(); sender != nil {
		_ = sender.SendSessionUpdate(params.SessionID, acp.ModeUpdate{
			SessionUpdate: acp.UpdateTypeCurrentModeUpdate,
			CurrentModeID: params.ModeID,
		})
		_ = sender.SendSessionUpdate(params.SessionID, acp.ConfigOptionUpdate{
			SessionUpdate: acp.UpdateTypeConfigOptionUpdate,
			ConfigOptions: h.configOptions(st),
		})
	}
	return nil
}

// HandleSessionSetConfigOption adjusts mode, model, reasoning or the
// permission mode; the last goes through the server's setter like its
// browser's.
func (h *Handler) HandleSessionSetConfigOption(ctx context.Context, params acp.SessionSetConfigOptionParams) (*acp.SessionSetConfigOptionResult, error) {
	st := h.session(params.SessionID)
	switch params.ConfigID {
	case "mode":
		if err := h.HandleSessionSetMode(ctx, acp.SessionSetModeParams{SessionID: params.SessionID, ModeID: params.Value}); err != nil {
			return nil, err
		}
		return &acp.SessionSetConfigOptionResult{ConfigOptions: h.configOptions(st)}, nil
	case "model":
		if err := h.ensureModels(ctx); err != nil {
			return nil, err
		}
		h.mu.Lock()
		known := false
		for _, m := range h.models {
			if m.ID == params.Value {
				known = true
				break
			}
		}
		h.mu.Unlock()
		if !known {
			return nil, fmt.Errorf("unknown model value: %q", params.Value)
		}
		h.mu.Lock()
		st.modelID = params.Value
		for _, model := range h.models {
			if model.ID == params.Value && !hasReasoningLevel(model.ServiceTierChoices, st.serviceTier) {
				st.serviceTier = ""
			}
		}
		h.mu.Unlock()
		// Persist for the remote UI too; a session that has not run yet does
		// not exist server-side, so a 404 here is expected and harmless.
		if err := h.patchSelectedModel(ctx, params.SessionID, params.Value); err != nil {
			h.log.Debug("remote selected model patch", "error", err)
		}
		if sender := h.currentSender(); sender != nil {
			_ = sender.SendSessionUpdate(params.SessionID, acp.ConfigOptionUpdate{
				SessionUpdate: acp.UpdateTypeConfigOptionUpdate,
				ConfigOptions: h.configOptions(st),
			})
		}
		return &acp.SessionSetConfigOptionResult{ConfigOptions: h.configOptions(st)}, nil
	case "service_tier":
		if err := h.ensureModels(ctx); err != nil {
			return nil, err
		}
		snap, err := h.SessionSettings(params.SessionID)
		if err != nil {
			return nil, err
		}
		value := llm.NormalizeServiceTier(params.Value)
		if value != "" && !hasReasoningLevel(snap.ServiceTierChoices, value) {
			return nil, acp.InvalidParams("unknown service tier: %q", value)
		}
		if _, err := h.ApplySessionSettings(ctx, params.SessionID, session.SettingsChange{ServiceTier: &value, Source: "remote"}); err != nil {
			return nil, err
		}
		options := h.configOptions(st)
		if sender := h.currentSender(); sender != nil {
			_ = sender.SendSessionUpdate(params.SessionID, acp.ConfigOptionUpdate{SessionUpdate: acp.UpdateTypeConfigOptionUpdate, ConfigOptions: options})
		}
		return &acp.SessionSetConfigOptionResult{ConfigOptions: options}, nil
	case "reasoning":
		if err := h.ensureModels(ctx); err != nil {
			return nil, err
		}
		value := strings.TrimSpace(params.Value)
		h.mu.Lock()
		modelID := st.modelID
		if modelID == "" {
			modelID = h.defModel
		}
		var levels []string
		for _, model := range h.models {
			if model.ID == modelID {
				levels = model.ReasoningLevels
				break
			}
		}
		// The server's snapshot names off where the provider can turn
		// thinking off; the model list does not.
		if st.choicesModel == modelID && len(st.reasoningChoices) > 0 {
			levels = st.reasoningChoices
		}
		h.mu.Unlock()
		if len(levels) == 0 {
			return nil, fmt.Errorf("reasoning is not available for model %q", modelID)
		}
		if value != "" {
			known := false
			for _, level := range levels {
				if level == value {
					known = true
					break
				}
			}
			if !known {
				return nil, fmt.Errorf("unknown reasoning value: %q", value)
			}
		}
		if err := h.patchSelectedReasoning(ctx, params.SessionID, value); err != nil && !isNotFound(err) {
			return nil, err
		}
		h.mu.Lock()
		st.reasoning = value
		h.mu.Unlock()
		if sender := h.currentSender(); sender != nil {
			_ = sender.SendSessionUpdate(params.SessionID, acp.ConfigOptionUpdate{
				SessionUpdate: acp.UpdateTypeConfigOptionUpdate,
				ConfigOptions: h.configOptions(st),
			})
		}
		return &acp.SessionSetConfigOptionResult{ConfigOptions: h.configOptions(st)}, nil
	case "permission_mode":
		// The server's own setter decides, as it does for its browser.
		value := params.Value
		if _, err := h.ApplySessionSettings(ctx, params.SessionID, session.SettingsChange{PermissionMode: &value, Source: "remote"}); err != nil {
			return nil, err
		}
		return &acp.SessionSetConfigOptionResult{ConfigOptions: h.configOptions(st)}, nil
	case "toolset":
		value := params.Value
		if _, err := h.ApplySessionSettings(ctx, params.SessionID, session.SettingsChange{Toolset: &value, Source: "remote"}); err != nil {
			return nil, err
		}
		return &acp.SessionSetConfigOptionResult{ConfigOptions: h.configOptions(st)}, nil
	default:
		return nil, fmt.Errorf("unknown config option: %q", params.ConfigID)
	}
}

// HandleSessionCancel asks the server to stop, then aborts only the matching
// local request after acknowledgement. A failure leaves that request readable
// and reports an error to the surface so Stop remains retryable.
func (h *Handler) HandleSessionCancel(params acp.SessionCancelParams) {
	st := h.session(params.SessionID)
	h.mu.Lock()
	turn := st.turn
	sender := h.sender
	if turn != nil {
		sender = turn.sender
	}
	h.mu.Unlock()
	// The server-side cancel is posted off the caller's goroutine (a key
	// handler must not wait on the network), but tracked, so a surface that
	// is about to exit can wait for it with WaitCancels.
	h.cancelWG.Add(1)
	go func() {
		defer h.cancelWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.cancelSession(ctx, params.SessionID); err != nil {
			h.log.Warn("remote cancel", "session", params.SessionID, "error", err)
			sendCancelUpdate(sender, params.SessionID, CancelUpdate{Error: err.Error()})
			return
		}
		h.mu.Lock()
		matching := turn != nil && st.turn == turn
		if matching {
			turn.cancelled = true
		}
		h.mu.Unlock()
		if matching {
			turn.cancel()
		}
		sendCancelUpdate(sender, params.SessionID, CancelUpdate{})
		h.RefreshSessionState(params.SessionID)
	}()
}

// WaitCancels blocks until every server-side cancel posted by
// HandleSessionCancel has completed, or until d elapses. The console calls
// it on its way out so a detached server turn is not left running just
// because the process exited before the request left the machine.
func (h *Handler) WaitCancels(d time.Duration) {
	done := make(chan struct{})
	go func() {
		h.cancelWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(d):
		h.log.Warn("remote cancel still in flight at exit", "timeout", d.String())
	}
}

// ---- session.Manager extras used by the console surface ----

// HandleSessionReady flushes the deferred reopen replay and publishes the
// remote slash command catalog.
func (h *Handler) HandleSessionReady(sessionID string) {
	st := h.session(sessionID)
	h.RefreshSessionState(sessionID)
	h.mu.Lock()
	replay := st.pendingReplay
	uiLog := st.pendingUILog
	st.pendingReplay = nil
	st.pendingUILog = nil
	h.mu.Unlock()
	if len(replay) > 0 {
		h.replayMessages(sessionID, replay, uiLog)
	}
	// A goal the session carries is on screen from the start, as the local
	// manager sends it on ready.
	h.sendHeldGoal(sessionID)
	if sender := h.currentSender(); sender != nil {
		if commands := h.commandCatalog(context.Background(), sessionID); len(commands) > 0 {
			_ = sender.SendSessionUpdate(sessionID, acp.AvailableCommandsUpdate{
				SessionUpdate:     acp.UpdateTypeAvailableCommandsUpdate,
				AvailableCommands: commands,
			})
		}
	}
	// The footer is populated before the first prompt, like the local
	// console's session-ready refresh; the server's cache answers when warm,
	// and the load never waits for it.
	h.pullProviderUsageAsync(sessionID, false)
}

// SetNextSessionOrigin sets the origin the next HandleSessionNew asks the
// server to record on the session it creates (one-shot print mode marks its
// runs "print"). A session the server already stores is never relabelled: the
// mark is spent without being sent.
func (h *Handler) SetNextSessionOrigin(origin string) {
	h.mu.Lock()
	h.nextOrigin = strings.TrimSpace(origin)
	h.mu.Unlock()
}

// SetPreferredSessionID pins the id the next HandleSessionNew adopts.
func (h *Handler) SetPreferredSessionID(id string) {
	h.mu.Lock()
	h.preferred = strings.TrimSpace(id)
	h.mu.Unlock()
}

// ForgetLiveSession drops local per-session state.
func (h *Handler) ForgetLiveSession(id string) {
	h.mu.Lock()
	delete(h.sessions, id)
	h.mu.Unlock()
}

// SessionByID always returns nil: remote sessions have no local state bundle.
func (h *Handler) SessionByID(string) *session.State { return nil }

// FileStore always returns nil: persistence lives on the remote server.
func (h *Handler) FileStore() *session.FileStore { return nil }

// ---- option builders and replay ----

func (h *Handler) modeState(st *sessionState) *acp.ModeState {
	h.mu.Lock()
	mode := st.mode
	profiles := append([]acp.SessionMode(nil), h.profiles...)
	h.mu.Unlock()
	if mode == "" {
		mode = "agent"
	}
	if len(profiles) == 0 {
		profiles = []acp.SessionMode{
			{ID: "agent", Name: "Agent", Description: "Execute tasks with full tool access"},
			{ID: "plan", Name: "Plan", Description: "Plan and design without code execution"},
			{ID: "ask", Name: "Ask", Description: "Answer questions with read-only research tools"},
		}
	}
	return &acp.ModeState{CurrentModeID: mode, AvailableModes: profiles}
}

// configOptions mirrors session.BuildACPConfigOptions with the remote model
// catalog. The permission option is there once a snapshot of the server's was
// adopted (a loaded session, a change), for a session the server has not
// pinned yet as the mode the server is configured with; before any snapshot
// the answer is the server's alone.
func (h *Handler) configOptions(st *sessionState) []acp.ConfigOption {
	out := h.modelConfigOptions(st)
	h.mu.Lock()
	permission := st.permissionMode
	if permission == "" {
		permission = h.serverPermission
	}
	toolset, toolsetChoices := h.toolsetLocked(st)
	h.mu.Unlock()
	if len(toolsetChoices) > 0 {
		opts := make([]acp.ConfigOptionValue, 0, len(toolsetChoices))
		for _, c := range toolsetChoices {
			opts = append(opts, acp.ConfigOptionValue{Value: c, Name: c})
		}
		out = append(out, acp.ConfigOption{ID: "toolset", Name: "Toolset", Category: "_toolset",
			Type: "select", CurrentValue: toolset, Options: opts})
	}
	if permission != "" {
		out = append(out, session.PermissionModeOption(permission))
	}
	return out
}

// toolsetLocked is the toolset a session runs with and what it can pick: its
// last snapshot's, else, for a session the server has not created yet, the
// presets the server named and default, showing the pick held for it or the
// toolset of its model. No choices while the server names no preset. h.mu is
// held.
func (h *Handler) toolsetLocked(st *sessionState) (string, []string) {
	if len(st.toolsetChoices) > 0 {
		return st.toolset, append([]string(nil), st.toolsetChoices...)
	}
	if len(h.serverToolsets) == 0 {
		return "", nil
	}
	choices := append(append([]string(nil), h.serverToolsets...), config.ToolsetDefault)
	value := st.toolset
	if value == "" {
		model := st.modelID
		if model == "" {
			model = h.defModel
		}
		for _, m := range h.models {
			if m.ID == model {
				value = m.Toolset
			}
		}
	}
	if value == "" {
		value = config.ToolsetDefault
	}
	return value, choices
}

// modelConfigOptions is the mode, the model and the reasoning option of a
// session over the remote model catalog.
func (h *Handler) modelConfigOptions(st *sessionState) []acp.ConfigOption {
	h.mu.Lock()
	mode := st.mode
	current := st.modelID
	reasoning := st.reasoning
	choices, choicesModel := st.reasoningChoices, st.choicesModel
	tier, tiers := st.serviceTier, st.serviceTierChoices
	models := h.models
	if current == "" {
		current = h.defModel
	}
	h.mu.Unlock()
	if mode == "" {
		mode = "agent"
	}
	var modeValues []acp.ConfigOptionValue
	for _, profile := range h.modeState(st).AvailableModes {
		modeValues = append(modeValues, acp.ConfigOptionValue{Value: profile.ID, Name: profile.Name, Description: profile.Description})
	}
	out := []acp.ConfigOption{{
		ID:           "mode",
		Name:         "Session mode",
		Description:  "Agent runs tools; Plan focuses on design without execution; Ask answers with read-only research tools.",
		Category:     "mode",
		Type:         "select",
		CurrentValue: mode,
		Options:      modeValues,
	}}
	if len(models) == 0 {
		return out
	}
	values := make([]acp.ConfigOptionValue, 0, len(models))
	for _, m := range models {
		values = append(values, acp.ConfigOptionValue{Value: m.ID, Name: m.ID, Description: m.OwnedBy})
	}
	out = append(out, acp.ConfigOption{
		ID:           "model",
		Name:         "Model",
		Description:  "LLM used for this session (remote catalog).",
		Category:     "model",
		Type:         "select",
		CurrentValue: current,
		Options:      values,
	})
	for _, model := range models {
		if model.ID != current {
			continue
		}
		if choicesModel != current {
			tiers = model.ServiceTierChoices
		}
		if len(tiers) > 0 {
			if !hasReasoningLevel(tiers, tier) {
				tier = ""
			}
			out = append(out, session.ServiceTierOption(tier, tiers))
		}
	}
	for _, model := range models {
		levels := model.ReasoningLevels
		if choicesModel == model.ID && len(choices) > 0 {
			levels = choices
		}
		if model.ID != current || len(levels) == 0 {
			continue
		}
		currentReasoning := ""
		if hasReasoningLevel(levels, reasoning) {
			currentReasoning = reasoning
		} else if hasReasoningLevel(levels, model.ReasoningDefault) {
			currentReasoning = model.ReasoningDefault
		}
		reasoningValues := make([]acp.ConfigOptionValue, 0, len(levels))
		for _, level := range levels {
			reasoningValues = append(reasoningValues, acp.ConfigOptionValue{Value: level, Name: config.ReasoningLabel(level)})
		}
		out = append(out, acp.ConfigOption{
			ID:           "reasoning",
			Name:         "Reasoning",
			Description:  "Reasoning effort for this model.",
			Category:     "model",
			Type:         "select",
			CurrentValue: currentReasoning,
			Options:      reasoningValues,
		})
		break
	}
	return out
}

func hasReasoningLevel(levels []string, value string) bool {
	for _, level := range levels {
		if level == value {
			return true
		}
	}
	return false
}

// replayMessages mirrors Manager.replayConversation over REST message rows.
func (h *Handler) replayMessages(sessionID string, rows []messageRow, logs []session.UILogEntry) {
	sender := h.currentSender()
	if sender == nil {
		return
	}
	toolNames := map[string]string{}
	var summaries []session.UILogEntry
	for _, row := range logs {
		if row.Generation != nil {
			summaries = append(summaries, row)
		}
	}
	turn := 0
	flush := func() {
		for len(summaries) > 0 && summaries[0].UserTurnIndex <= turn {
			row := summaries[0]
			summaries = summaries[1:]
			_ = sender.SendSessionUpdate(sessionID, row.GenerationProgress())
		}
	}
	for _, row := range rows {
		switch row.Role {
		case "user":
			flush()
			turn++
			if row.InterruptedTurn {
				continue
			}
			if row.BackgroundWake != nil {
				_ = sender.SendSessionUpdate(sessionID, session.BackgroundWakeUpdate(row.BackgroundWake))
				continue
			}
			// A goal turn's first message is the supervisor's: replayed as
			// the row it was live, never as its instruction text.
			if row.GoalTurn != nil {
				_ = sender.SendSessionUpdate(sessionID, session.GoalTurnUpdate(row.GoalTurn))
				continue
			}
			text := row.Content
			if row.CompactionSummary {
				// Replayed from the preamble on when the row was written inside
				// a turn: its request is already shown at its own place.
				text = session.SummaryReplayText(text)
			}
			if text = strings.TrimSpace(text); text != "" {
				_ = sender.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: acp.UpdateTypeUserMessageChunk,
					Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: text},
				})
			}
		case "assistant":
			for _, t := range row.AgentTools {
				for _, u := range session.AgentToolRowUpdates(t) {
					_ = sender.SendSessionUpdate(sessionID, u)
				}
			}
			if text := strings.TrimSpace(row.Content); text != "" {
				_ = sender.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: acp.UpdateTypeAgentMessageChunk,
					Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: text},
				})
			}
			for _, tc := range row.ToolCalls {
				toolNames[tc.ID] = tc.Function.Name
				_ = sender.SendSessionUpdate(sessionID, acp.ToolCallUpdate{
					SessionUpdate: acp.UpdateTypeToolCall,
					ToolCallID:    tc.ID,
					Title:         tc.Function.Name,
					Kind:          replayKind(tc.Function.Name),
					Status:        "pending",
				})
			}
		case "tool":
			if row.ToolCallID == "" {
				continue
			}
			display, meta := session.PreviewToolResultForSessionUpdate(toolNames[row.ToolCallID], row.Content)
			var content []acp.ToolCallResultItem
			if display != "" {
				content = []acp.ToolCallResultItem{
					{Type: "content", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: display}},
				}
			}
			status := "completed"
			if row.ToolCancelled {
				status = "cancelled"
			}
			_ = sender.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
				SessionUpdate: acp.UpdateTypeToolCallUpdate,
				ToolCallID:    row.ToolCallID,
				Status:        status,
				Content:       content,
				Meta:          meta,
			})
			if row.AgentUpdate != "" {
				_ = sender.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: acp.UpdateTypeAgentMessageChunk,
					Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: row.AgentUpdate},
				})
			}
		}
	}
	flush()
}

// replayKind maps a tool name to the ACP tool kind used by transcript boxes.
func replayKind(name string) string {
	switch name {
	case "read_file", "list_files", "grep":
		return "read"
	case "write_file", "edit_file", "apply_patch":
		return "write"
	case "run_command":
		return "run_command"
	default:
		return "other"
	}
}
