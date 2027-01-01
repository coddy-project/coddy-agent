package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// HandoffChat gives server-labeled, model-authored text to a local chat. An
// acceptance is a start or a normal queue append, not a completed answer.
// The caller must supply a sender that denies permission and question requests.
// authorize, if supplied, rechecks the grant immediately before each admission attempt.
func (m *Manager) HandoffChat(ctx, lifetime context.Context, cwd, id, text string, sender acp.UpdateSender, authorize func() error) (_, _ string, handoffErr error) {
	if err := handoffContextErr(ctx, lifetime); err != nil {
		return "", "", err
	}
	if sender == nil {
		return "", "", errors.New("handoff needs a fail-closed update sender")
	}
	if !filepath.IsAbs(cwd) || strings.TrimSpace(text) == "" || strings.HasPrefix(strings.TrimSpace(text), "/") {
		return "", "", errors.New("handoff needs an absolute workspace and non-command text")
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return "", "", errors.New("handoff workspace is not an available directory")
	}
	fresh := id == ""
	if fresh {
		res, err := m.newSession(context.WithValue(handoffContext{ctx}, handoffLoadKey{}, cwd), acp.SessionNewParams{CWD: cwd}, "", "", "")
		if err != nil {
			return "", "", err
		}
		id = res.SessionID
		provisional := m.getSession(id)
		defer func() {
			if handoffErr != nil && provisional != nil {
				m.discardUnusedHandoff(provisional)
			}
		}()
	} else if err := ValidateFolderSessionID(id); err != nil {
		return "", "", err
	}
	var last error
	// The lock refuses immediately. Allow the local queue a short window to
	// open or the outgoing turn to release the lock, without ever retrying an
	// append or start that was acknowledged.
	for attempt := 0; attempt < 6; attempt++ {
		if err := handoffContextErr(ctx, lifetime); err != nil {
			return "", "", err
		}
		status, err := m.deliverHandoff(ctx, lifetime, cwd, id, text, sender, authorize, fresh)
		if err == nil {
			return id, status, nil
		}
		if !errors.Is(err, ErrSessionTurnBusy) {
			return "", "", err
		}
		last = err
		if attempt == 5 {
			break
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
		case <-lifetime.Done():
		}
		timer.Stop()
	}
	return "", "", last
}

// Only the cancellation and deadline of a host context travel to the chat.
// A job's context values (including authorization) are not chat privileges.
type handoffContext struct{ context.Context }

func (handoffContext) Value(any) any { return nil }

func handoffContextErr(ctx, lifetime context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return lifetime.Err()
}

func handoffScope(cwd, targetCWD string, extra []string, group *workspace.Group) bool {
	if !filepath.IsAbs(targetCWD) || !SameWorkspacePath(cwd, targetCWD) || len(extra) != 0 {
		return false
	}
	if group != nil {
		for _, folder := range group.Folders {
			if !filepath.IsAbs(folder.Path) || !SameWorkspacePath(cwd, folder.Path) {
				return false
			}
		}
	}
	return true
}

func handoffMetaEligible(cwd, id string, meta SessionMeta) bool {
	return meta.ID == id && meta.Origin == "" && !meta.Archived && !meta.IsSubagentRun() &&
		!meta.ExcludedFromComposerSessionList(id) && meta.SchedulerJobID == "" && meta.WorkspaceTab == nil &&
		handoffScope(cwd, meta.CWD, meta.AdditionalDirectories, meta.WorkspaceGroup)
}

func (m *Manager) handoffDiskMeta(cwd, id string, listing bool) (string, error) {
	if m.store == nil || m.store.Root == "" {
		return "", ErrSessionGone
	}
	dir := filepath.Join(m.store.Root, id)
	// Neither the root entry nor its metadata may redirect to another bundle.
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: %s", ErrSessionGone, id)
	}
	info, err = os.Lstat(filepath.Join(dir, sessionMetaFile))
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s", ErrSessionGone, id)
	}
	var meta SessionMeta
	if listing {
		meta, err = m.store.readListMetaAt(dir, id)
	} else {
		var raw []byte
		raw, err = readFileWithRetry(filepath.Join(dir, sessionMetaFile))
		if err == nil {
			err = json.Unmarshal(raw, &meta)
		}
	}
	if err != nil {
		return "", err
	}
	if !handoffMetaEligible(cwd, id, meta) {
		return "", fmt.Errorf("ineligible handoff target: %s", id)
	}
	return dir, nil
}

// HandoffChatEligible reports whether an exact existing chat can receive a
// handoff in cwd. It does not load a session or run its lifecycle hooks.
func (m *Manager) HandoffChatEligible(cwd string, row SessionListEntry) bool {
	id := row.SessionID
	if m.store == nil || !filepath.IsAbs(cwd) || ValidateFolderSessionID(id) != nil || row.bundleDir != filepath.Join(m.store.Root, id) {
		return false
	}
	if _, err := m.handoffDiskMeta(cwd, id, true); err != nil || m.isDeleting(id) {
		return false
	}
	st := m.getSession(id)
	return st == nil || handoffLiveEligible(cwd, st)
}

type handoffLoadKey struct{}

func (m *Manager) loadHandoffTarget(ctx context.Context, cwd, id string) (*State, error) {
	dir, err := m.handoffDiskMeta(cwd, id, false)
	if err != nil {
		return nil, err
	}
	unlock, err := m.acquirePromptTurnLock(id, &State{ID: id, SessionDir: dir})
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, err := m.handoffDiskMeta(cwd, id, false); err != nil {
		return nil, err
	}
	if m.isDeleting(id) {
		return nil, ErrSessionDeleting
	}
	return m.LoadHTTPSession(context.WithValue(handoffContext{ctx}, handoffLoadKey{}, cwd), id)
}

func handoffLiveEligible(cwd string, st *State) bool {
	return !st.ephemeral && !st.childRun && st.GetSchedulerJobID() == "" && !st.IsReadOnlyTranscript() && !st.GetArchived() && st.GetOrigin() == "" &&
		!strings.HasPrefix(st.GetID(), "sched_") && st.WorkspaceTab() == nil &&
		handoffScope(cwd, st.GetCWD(), st.GetAdditionalDirectories(), st.groupSnapshot())
}

// Lock in the manager's usual order (manager, deleting) around acceptance so
// a delete or eviction already in flight cannot be mistaken for delivery.
func (m *Manager) withHandoffTarget(ctx, lifetime context.Context, cwd, id string, st *State, fresh bool, authorize, accept func() error) error {
	if st.GetPersistedSessionDir() != "" || !fresh {
		if _, err := m.handoffDiskMeta(cwd, id, false); err != nil {
			return err
		}
	}
	if authorize != nil {
		if err := authorize(); err != nil {
			return err
		}
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	m.deletingMu.Lock()
	defer m.deletingMu.Unlock()
	if m.sessions[id] != st {
		return ErrSessionGone
	}
	if m.deleting[id] > 0 {
		return ErrSessionDeleting
	}
	if !handoffLiveEligible(cwd, st) {
		return fmt.Errorf("ineligible handoff target: %s", id)
	}
	if err := handoffContextErr(ctx, lifetime); err != nil {
		return err
	}
	return accept()
}

func (m *Manager) deliverHandoff(ctx, lifetime context.Context, cwd, id, text string, sender acp.UpdateSender, authorize func() error, fresh bool) (string, error) {
	st := m.getSession(id)
	// Admission itself changes activity and refreshes the workspace group.
	// Reject an unrelated live chat before taking its turn lock, then check
	// again at the actual append/start boundary.
	if st != nil && !fresh {
		if !handoffLiveEligible(cwd, st) {
			return "", ErrSessionGone
		}
		if _, err := m.handoffDiskMeta(cwd, id, false); err != nil {
			return "", err
		}
	}
	if st == nil && !fresh {
		var err error
		st, err = m.loadHandoffTarget(ctx, cwd, id)
		if err != nil {
			return "", err
		}
	}
	if st == nil {
		return "", ErrSessionGone
	}
	err := ErrNoActiveTurn
	if st.MessageQueueOpen() {
		_, err = st.enqueueMessageChecked(text, QueueModeSteer, nil, true, nil, func(appendMessage func() error) error {
			return m.withHandoffTarget(ctx, lifetime, cwd, id, st, fresh, authorize, appendMessage)
		})
	}
	if err == nil {
		m.steerAgentTurn(st, QueueModeSteer)
		return "queued", nil
	}
	if !errors.Is(err, ErrNoActiveTurn) {
		return "", err
	}

	result := make(chan error, 1)
	var admissionMu sync.Mutex
	accepted := false
	go func() {
		var runErr error
		defer func() {
			if recovered := recover(); recovered != nil {
				runErr = fmt.Errorf("handoff turn panicked: %v", recovered)
			}
			if accepted {
				if runErr != nil && m.log != nil {
					m.log.Warn("handoff chat turn failed", "session_id", id, "error", runErr)
				}
				return
			}
			if runErr == nil {
				runErr = errors.New("handoff turn did not reach admission")
			}
			result <- runErr
		}()
		opts := &PromptRunOpts{handoffAdmit: func(turnCtx context.Context, target *State) error {
			return m.withHandoffTarget(ctx, turnCtx, cwd, id, target, fresh, authorize, func() error {
				admissionMu.Lock()
				defer admissionMu.Unlock()
				if err := handoffContextErr(ctx, turnCtx); err != nil {
					return err
				}
				if target != st {
					return ErrSessionGone
				}
				target.openMessageQueue()
				accepted = true
				result <- nil
				return nil
			})
		}}
		_, runErr = m.HandleSessionPromptWithSender(withPromptEcho(handoffContext{lifetime}, id), acp.SessionPromptParams{
			SessionID: id, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
		}, sender, opts)
	}()
	// A failed fresh admission must release its turn lock before we decide
	// whether the provisional chat is still ours to discard.
	if fresh {
		if err := <-result; err != nil {
			return "", err
		}
		return "started", nil
	}

	// Acceptance publishes under admissionMu; cancellation either sees that
	// receipt or prevents the worker from publishing one later.
	select {
	case err := <-result:
		if err != nil {
			return "", err
		}
	case <-ctx.Done():
		admissionMu.Lock()
		defer admissionMu.Unlock()
		if !accepted {
			return "", ctx.Err()
		}
	case <-lifetime.Done():
		admissionMu.Lock()
		defer admissionMu.Unlock()
		if !accepted {
			return "", lifetime.Err()
		}
	}
	return "started", nil
}

// discardUnusedHandoff never interrupts work to clean up a provisional chat.
func (m *Manager) discardUnusedHandoff(st *State) {
	id := st.GetID()
	unlock, err := m.acquirePromptTurnLock(id, st)
	if err != nil {
		return
	}
	defer unlock()
	dir := st.GetPersistedSessionDir()
	if dir != "" {
		if m.store == nil || dir != filepath.Join(m.store.Root, id) {
			return
		}
		snap, err := m.store.readSnapshotAt(dir, id)
		if err != nil || snap.Meta.ID != id || snap.Meta.ActivitySeq != 0 || len(snap.Messages) != 0 {
			return
		}
		nodes, err := m.SessionTree(id)
		if err != nil || len(nodes) != 1 || nodes[0].ID != id || m.refuseForeignTasks(id, nil) != nil {
			return
		}
	}
	m.mu.Lock()
	m.deletingMu.Lock()
	unused := m.sessions[id] == st && m.deleting[id] == 0 && st.GetActivitySeq() == 0 && len(st.GetMessages()) == 0 && !st.MessageQueueOpen() && len(st.QueuedMessages()) == 0
	if unused {
		if m.deleting == nil {
			m.deleting = make(map[string]int)
		}
		m.deleting[id]++
	}
	m.deletingMu.Unlock()
	m.mu.Unlock()
	if !unused {
		return
	}
	defer m.markDeleting([]string{id}, false)
	m.ForgetLiveSession(id)
	if dir != "" {
		if err := os.RemoveAll(dir); err != nil {
			if m.log != nil {
				m.log.Warn("could not discard unused handoff chat", "session_id", id, "error", err)
			}
			return
		}
		m.store.ForgetChildDir(id)
	}
	m.publishExtensionSessionEvent("session.deleted", id)
}
