package session

import (
	"context"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
)

// SteerSubagentTurn queues operator content only on the exact locally owned run.
// A closed queue is a conflict, not permission to start a new turn.
func (m *Manager) SteerSubagentTurn(childID, taskID, text string, parts ...acp.ImagePartRef) (QueuedMessage, error) {
	if taskID == "" {
		return QueuedMessage{}, ErrNoActiveTurn
	}
	return m.steerSubagentTurn("", childID, taskID, text, parts)
}

func (m *Manager) steerSubagentTurn(parentID, childID, taskID, text string, parts []acp.ImagePartRef) (QueuedMessage, error) {
	if (strings.TrimSpace(text) == "" && len(parts) == 0) || len(text) > subagents.MaxPromptBytes {
		return QueuedMessage{}, fmt.Errorf("provide text (up to %d bytes), attachments, or both", subagents.MaxPromptBytes)
	}
	st, err := m.liveSubagentSteeringTarget(parentID, childID, taskID)
	if err != nil {
		return QueuedMessage{}, err
	}
	cfg := m.activeCfg()
	if err := CheckSubagentParts(cfg, st.EffectiveModelID(cfg), parts); err != nil {
		return QueuedMessage{}, err
	}
	if len(parts) > 0 && st.GetPersistedSessionDir() == "" {
		return QueuedMessage{}, fmt.Errorf("child attachments require session persistence")
	}
	return st.enqueueMessageWithMode(text, QueueModeSteer, parts, parentID != "")
}

// OwnSubagentSteerTask resolves only a locally running immediate child.
func (m *Manager) OwnSubagentSteerTask(parentID, childID string) (string, error) {
	if parentID == "" {
		return "", fmt.Errorf("parent session is required")
	}
	st, err := m.liveSubagentSteeringTarget(parentID, childID, "")
	if err != nil {
		return "", err
	}
	return st.Subagent().TaskID, nil
}

// SteerOwnSubagentTurn queues content on the exact owned run. It never resumes.
func (m *Manager) SteerOwnSubagentTurn(parentID, childID, taskID, text string, parts []acp.ImagePartRef) (QueuedMessage, error) {
	if parentID == "" || taskID == "" {
		return QueuedMessage{}, fmt.Errorf("parent and task are required")
	}
	return m.steerSubagentTurn(parentID, childID, taskID, text, parts)
}

func (m *Manager) liveSubagentSteeringTarget(parentID, childID, taskID string) (*State, error) {
	st := m.getSession(childID)
	if st == nil || !st.childRun {
		return nil, ErrNoActiveTurn
	}
	meta := st.Subagent()
	if meta == nil || (taskID != "" && meta.TaskID != taskID) || (parentID != "" && meta.ParentSessionID != parentID) || meta.Scheduler != nil || meta.Kind != "" {
		return nil, fmt.Errorf("not a steerable subagent run")
	}
	if m.isDeleting(childID) || m.isDeleting(meta.ParentSessionID) {
		return nil, ErrSessionDeleting
	}
	task, err := bgtask.Default().Get(meta.ParentSessionID, meta.TaskID)
	if err != nil || task.Status != bgtask.StatusRunning || task.Agent == nil || task.Agent.System || task.Agent.SessionID != childID || task.Agent.Name != meta.Name {
		return nil, ErrNoActiveTurn
	}
	if st.IsUserCancelledTurn() {
		return nil, ErrNoActiveTurn
	}
	// Model-authored steering keeps its existing policy. Operator messages
	// can also wait for an ACP provider's next prompt in this same run.
	if parentID != "" && m.turnRunsAnAgent(st) {
		return nil, fmt.Errorf("ACP-backed subagents do not support steering")
	}
	if !st.MessageQueueOpen() {
		return nil, ErrNoActiveTurn
	}
	return st, nil
}

// SubagentDirectMessageAvailable is the transcript's composer hint, not an
// admission token. It reads state without opening a parent or starting a run.
func (m *Manager) SubagentDirectMessageAvailable(st *State) bool {
	_, _, err := m.subagentMessageTarget(st)
	return err == nil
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
	return m.subagentMessageTarget(st)
}

func (m *Manager) subagentMessageTarget(st *State) (meta *SubagentMeta, active bool, err error) {
	childID := st.GetID()
	meta = st.Subagent()
	if meta == nil || meta.ParentSessionID == "" || meta.Scheduler != nil || meta.Kind != "" {
		return nil, false, fmt.Errorf("session %s is not a delegated subagent", childID)
	}
	if m.isDeleting(childID) || m.isDeleting(meta.ParentSessionID) {
		return nil, false, ErrSessionDeleting
	}
	if st.GetArchived() {
		return nil, false, fmt.Errorf("the child transcript is archived")
	}
	if st.childRun {
		if _, err := m.liveSubagentSteeringTarget("", childID, meta.TaskID); err != nil {
			return nil, false, err
		}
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
	// A nested child's immediate parent is itself a transcript. Do not
	// walk up to the root or load the parent into memory to decide this.
	if parent := m.getSession(meta.ParentSessionID); parent != nil && parent.IsReadOnlyTranscript() {
		return nil, false, fmt.Errorf("the original parent cannot currently resume this child")
	}
	parentMeta, err := m.store.ReadMeta(meta.ParentSessionID)
	if err != nil || parentMeta.IsSubagentRun() || parentMeta.SchedulerRun {
		return nil, false, fmt.Errorf("the original parent cannot currently resume this child")
	}
	cfg := m.activeCfg()
	rm, err := cfg.ResolveLLM(st.EffectiveModelID(cfg))
	if err != nil || rm.ProviderType == "acp" || rm.ProviderType == config.CursorProviderType {
		return nil, false, fmt.Errorf("the child model does not support operator messaging")
	}
	for _, row := range bgtask.Default().SessionTasks(meta.ParentSessionID, m.store.SessionPath(meta.ParentSessionID)) {
		if row.ID == meta.TaskID && row.Status.Finished() && row.Kind == bgtask.KindAgent && row.Agent != nil && !row.Agent.System && row.Agent.SessionID == childID && row.Agent.Name == meta.Name {
			return meta, false, nil
		}
	}
	return nil, false, fmt.Errorf("the task recorded in the subagent transcript is unavailable")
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

// CheckSubagentParts checks the child model, not the sender's model.
func CheckSubagentParts(cfg *config.Config, model string, parts []acp.ImagePartRef) error {
	for _, p := range parts {
		if llm.IsPicture(llm.ImagePart{DataURL: p.DataURL}) {
			if entry := cfg.FindModelEntry(model); entry == nil || !entry.Multimodal {
				return fmt.Errorf("%w: child model %s does not accept images", ErrImagesNotSupported, model)
			}
		}
	}
	return nil
}

type subagentTurnPartsKey struct{}

// WithSubagentTurnParts carries validated bytes into the restricted child prompt.
func WithSubagentTurnParts(ctx context.Context, parts []acp.ImagePartRef) context.Context {
	return context.WithValue(ctx, subagentTurnPartsKey{}, parts)
}

// WithModelAuthoredSubagentPrompt prevents a delegated task from reading
// arbitrary files through @mentions instead of the permission-checked tools.
func WithModelAuthoredSubagentPrompt(ctx context.Context) context.Context {
	return context.WithValue(ctx, modelAuthoredSubagentPromptKey{}, true)
}

type modelAuthoredSubagentPromptKey struct{}
