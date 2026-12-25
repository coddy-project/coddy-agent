//go:build http

package httpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/external/browser"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// tryResumePendingPermission continues a persisted permission gate after HTTP restart or a dead stream.
func (s *Server) tryResumePendingPermission(ctx context.Context, sessionID, toolCallID string, res *acp.PermissionResult) bool {
	sessionID = strings.TrimSpace(sessionID)
	toolCallID = strings.TrimSpace(toolCallID)
	if sessionID == "" || toolCallID == "" || res == nil {
		return false
	}
	st := s.persistedSessionState(ctx, sessionID)
	if st == nil {
		return false
	}
	// A child session's prompts are relayed to its parent, so it never has a
	// pending gate of its own; and a resume would run an agent on a read-only
	// transcript. The session of a scheduler job has no gate either.
	if st.IsReadOnlyTranscript() {
		return false
	}
	sd := strings.TrimSpace(st.GetPersistedSessionDir())
	if sd == "" {
		return false
	}
	pending, err := session.ReadPendingPermission(sd)
	if err != nil || pending == nil {
		return false
	}
	if strings.TrimSpace(pending.ToolCall.ToolCallID) != toolCallID {
		return false
	}
	s.permissionResumeWG.Add(1)
	go func() {
		defer s.permissionResumeWG.Done()
		s.runPermissionResume(context.WithoutCancel(ctx), sessionID, toolCallID, res)
	}()
	return true
}

// persistedSessionState returns the live state for a valid session id, loading
// the bundle into the manager when only the disk has it. It returns nil when
// neither exists or the load fails; callers treat that as "nothing to act on".
func (s *Server) persistedSessionState(ctx context.Context, sessionID string) *session.State {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	if st := s.mgr.SessionByID(sessionID); st != nil {
		return st
	}
	fs := s.mgr.FileStore()
	if fs == nil || !fs.HasPersistedSnapshot(sessionID) {
		return nil
	}
	if _, err := s.mgr.HandleSessionLoad(ctx, acp.SessionLoadParams{
		SessionID: sessionID,
	}); err != nil {
		return nil
	}
	return s.mgr.SessionByID(sessionID)
}

// waitPermissionResumeDrained blocks until in-flight persisted permission resume goroutines finish.
func (s *Server) waitPermissionResumeDrained() {
	if s == nil {
		return
	}
	s.permissionResumeWG.Wait()
}

func (s *Server) runPermissionResume(ctx context.Context, sessionID, toolCallID string, res *acp.PermissionResult) {
	st := s.mgr.SessionByID(sessionID)
	if st == nil {
		return
	}
	// This turn does not go through HandleSessionPromptWithSender, so it is
	// admitted through the manager's shared path: the turn lock, the
	// registration a watching client sees, the cancel a deletion uses, and the
	// refusal while the session is being deleted.
	turnCtx, finish, err := s.mgr.BeginTurn(ctx, sessionID, nil)
	if err != nil {
		switch {
		case errors.Is(err, session.ErrSessionTurnBusy):
			s.log.Warn("permission resume: session busy", "session", sessionID)
		case errors.Is(err, session.ErrSessionDeleting):
			s.log.Warn("permission resume: session is being deleted", "session", sessionID)
		default:
			s.log.Warn("permission resume: admission", "session", sessionID, "error", err)
		}
		return
	}
	defer finish()
	// A persisted approval is not a live panel turn. A tab record on disk
	// might be left over from a different turn, and is not part of the approval.
	ctx = browser.WithoutPanelTab(turnCtx)

	// A resumed turn is one somebody is watching by definition - they just answered its
	// permission prompt - so it publishes like any other composer turn. It has no HTTP
	// response of its own for a client to read, so a question is refused; a permission
	// prompt is asked the way a woken turn asks one - emitted on the relay, persisted,
	// answered through the permission endpoint - because the one who answered is there:
	// an http_request whose default headers moved since its prompt asks again here.
	rel := s.beginComposerRelay(sessionID)
	defer s.endComposerRelay(sessionID, rel)
	bridge := s.configureSender(NewWakeRelaySender(s.activeCfg(), rel, st.GetMode()))
	bridge.SetSessionDir(strings.TrimSpace(st.GetPersistedSessionDir()))
	defer func() { _ = bridge.FinishStream() }()
	ag := agent.NewAgent(s.activeCfg(), st, bridge, s.log)
	ag.SetWorkspaceSwitcher(func(ctx context.Context, dir string) error {
		return s.mgr.SetSessionWorkspaceDuringTurn(ctx, st, dir)
	})
	ag.SetConfigReloader(func(ctx context.Context) (*config.Config, []string, error) {
		next, warnings, err := s.mgr.ReloadConfigForSession(ctx, st)
		if err == nil {
			// ReplaceConfig also drops the slash cache and announces the reload.
			s.ReplaceConfig(next)
		}
		return next, warnings, err
	})
	ag.SetProviderFactory(s.agentProviderFactory)
	// A resumed turn keeps running the ReAct loop, so it may spawn subagents
	// like the turn it continues - including detached ones, whose later
	// prompts outlive this turn too and go wherever every other turn's do.
	ag.SetSubagentRuntime(s.mgr)
	ag.SetDetachedPermissionBroker(s.detachedPromptBroker())
	// The resumed turn calls the model like any other: its release refreshes
	// the provider usage.
	session.MarkTurnRan(ctx)
	// The supervisor's loop is not around this turn, so the risk gate of the
	// session's goal is taken here and run once the turn ends: an approved
	// docker step blocks the goal like one a supervised turn made.
	gate := s.mgr.GateResumedTurn(st)
	outcome := session.ActivityOutcomeSuccess
	s.mgr.Attention.BeginTurn()
	stop, err := ag.ResumeAfterPermission(ctx, toolCallID, res)
	s.mgr.Attention.EndTurn(err != nil || ctx.Err() != nil || stop == string(acp.StopReasonCancelled))
	if gate != nil {
		gate(ctx, err)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			outcome = session.ActivityOutcomeCanceled
		} else {
			outcome = session.ActivityOutcomeFailure
		}
		s.log.Warn("permission resume failed", "session", sessionID, "toolCallId", toolCallID, "error", err)
	}
	if ctx.Err() != nil && outcome == session.ActivityOutcomeSuccess {
		outcome = session.ActivityOutcomeCanceled
	}
	st.RecordActivityOutcome(outcome)
	if fs := s.mgr.FileStore(); fs != nil {
		if err := fs.Save(st); err != nil {
			s.log.Warn("permission resume persist", "session", sessionID, "error", err)
		}
	}
}
