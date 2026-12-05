package session

import (
	"context"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
)

// SteerSubagentTurn queues operator text only on the exact locally owned run.
// A closed queue is a conflict, not permission to start a new turn.
func (m *Manager) SteerSubagentTurn(childID, taskID, text string) (QueuedMessage, error) {
	if strings.TrimSpace(text) == "" || len(text) > subagents.MaxPromptBytes {
		return QueuedMessage{}, fmt.Errorf("text must contain 1 to %d bytes", subagents.MaxPromptBytes)
	}
	st := m.getSession(childID)
	if st == nil || !st.childRun {
		return QueuedMessage{}, ErrNoActiveTurn
	}
	meta := st.Subagent()
	if meta == nil || meta.TaskID != taskID || meta.Scheduler != nil || meta.Kind != "" {
		return QueuedMessage{}, fmt.Errorf("not a steerable subagent run")
	}
	if m.isDeleting(childID) || m.isDeleting(meta.ParentSessionID) {
		return QueuedMessage{}, ErrSessionDeleting
	}
	task, err := bgtask.Default().Get(meta.ParentSessionID, taskID)
	if err != nil || task.Status != bgtask.StatusRunning || task.Agent == nil || task.Agent.System || task.Agent.SessionID != childID || task.Agent.Name != meta.Name {
		return QueuedMessage{}, ErrNoActiveTurn
	}
	if st.IsUserCancelledTurn() {
		return QueuedMessage{}, ErrNoActiveTurn
	}
	if m.turnRunsAnAgent(st) {
		return QueuedMessage{}, fmt.Errorf("ACP-backed subagents do not support steering")
	}
	return st.EnqueueMessage(text)
}

// SubagentMessageTarget resolves a child without loading it as a promptable
// session. A locally active child can be steered; a foreign or stopping run
// cannot be treated as a finished transcript.
func (m *Manager) SubagentMessageTarget(childID string) (meta *SubagentMeta, active bool, err error) {
	st, err := m.PreviewHTTPSession(childID)
	if err != nil {
		return nil, false, err
	}
	if st == nil {
		return nil, false, fmt.Errorf("%w: %s", ErrSessionGone, childID)
	}
	meta = st.Subagent()
	if meta == nil || meta.ParentSessionID == "" || meta.Scheduler != nil || meta.Kind != "" {
		return nil, false, fmt.Errorf("session %s is not a delegated subagent", childID)
	}
	if m.isDeleting(childID) || m.isDeleting(meta.ParentSessionID) {
		return nil, false, ErrSessionDeleting
	}
	if st.childRun {
		return meta, true, nil
	}
	if m.store == nil {
		return nil, false, fmt.Errorf("subagent messaging needs persistence")
	}
	if _, err := m.resumableChildSnapshot(childID, meta.ParentSessionID, meta.Name); err != nil {
		return nil, false, err
	}
	if TurnLockHeld(st.GetPersistedSessionDir()) {
		return nil, false, ErrSessionTurnBusy
	}
	return meta, false, nil
}

type subagentResumeLockKey struct{}
type subagentResumeLock struct {
	manager *Manager
	childID string
}

// LockSubagentResume takes the child's bundle lock before a resume can reopen
// its worktree. The runner inherits this lock and the launcher releases it only
// after retirement and worktree settlement.
func (m *Manager) LockSubagentResume(ctx context.Context, parentID, childID, name, previousTask string) (context.Context, func(), error) {
	if m.store == nil {
		return nil, nil, fmt.Errorf("subagent resume needs persistence")
	}
	if m.childRunning(childID) {
		return nil, nil, ErrChildLive
	}
	snap, err := m.resumableChildSnapshot(childID, parentID, name)
	if err != nil {
		return nil, nil, err
	}
	unlock, err := m.acquireDeleteTurnLock(childID, snap.Dir)
	if err != nil {
		return nil, nil, err
	}
	if m.childRunning(childID) || m.isDeleting(childID) || m.isDeleting(parentID) {
		unlock()
		return nil, nil, fmt.Errorf("subagent is running or being deleted")
	}
	if previousTask != "" {
		// The task from the HTTP target must still identify this transcript,
		// even if a different manager completed a run before we got the lock.
		current, err := m.resumableChildSnapshot(childID, parentID, name)
		if err != nil || current.Meta.SubagentTaskID != previousTask {
			unlock()
			if err != nil {
				return nil, nil, err
			}
			return nil, nil, fmt.Errorf("the subagent transcript changed before resume")
		}
	}
	return context.WithValue(ctx, subagentResumeLockKey{}, subagentResumeLock{m, childID}), unlock, nil
}

// WithSubagentTurnAdmission registers a gate before a restricted child
// prompt enters the runner. A refusal must stop the turn before it writes.
func WithSubagentTurnAdmission(ctx context.Context, admit func(context.Context) error) context.Context {
	return context.WithValue(ctx, subagentTurnAdmissionKey{}, admit)
}

type subagentTurnAdmissionKey struct{}
