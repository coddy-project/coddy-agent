package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

type operatorSubagentResumeKey struct{}

// operatorSubagentResume arbitrates between admitting the child and cancelling
// startup. Only the winner can settle the receipt. The pool's run cancellation
// is independent: it remains in force on both sides of the handoff.
type operatorSubagentResume struct {
	previousTask string
	request      context.Context
	parts        []acp.ImagePartRef
	started      bgtask.Snapshot
	ready        chan struct{}
	done         chan struct{}
	mu           sync.Mutex
	settled      bool
	err          error
}

func (r *operatorSubagentResume) settleLocked(err error) {
	r.err, r.settled = err, true
	close(r.done)
}

func (r *operatorSubagentResume) refuse(err error) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.settled {
		r.settleLocked(err)
	}
	return r.err != nil
}

func (r *operatorSubagentResume) admit(turn context.Context) error {
	// The child can reach this gate before the pool has finished publishing
	// its task. Do not admit a turn without a snapshot ready for the RPC.
	select {
	case <-r.ready:
	case <-r.done:
	case <-turn.Done():
		r.refuse(turn.Err())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.settled {
		err := r.request.Err()
		if err == nil {
			err = turn.Err()
		}
		r.settleLocked(err)
	}
	return r.err
}

func (r *operatorSubagentResume) admitted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.settled && r.err == nil
}

func (r *operatorSubagentResume) wait() error {
	select {
	case <-r.done:
	case <-r.request.Done():
		// Check the decision even when Done wins the select: an admitted
		// turn must never be reported as a refusal.
		r.refuse(r.request.Err())
	}
	return r.err
}

// ResumeSubagentForOperator launches a detached continuation through the
// original parent's spawn runner, not through the parent's prompt path.
// The caller must hold admission on the parent while this method runs.
func (a *Agent) ResumeSubagentForOperator(ctx context.Context, childID, previousTask, name, text string, parts ...acp.ImagePartRef) (bgtask.Snapshot, error) {
	if childID == "" || previousTask == "" || name == "" || (strings.TrimSpace(text) == "" && len(parts) == 0) {
		return bgtask.Snapshot{}, fmt.Errorf("a child, previous task, definition and text or attachments are required")
	}
	if !a.canSpawn() || a.toolsetHidesTool("spawn_agent") {
		return bgtask.Snapshot{}, fmt.Errorf("the parent cannot delegate to subagents")
	}
	r := &operatorSubagentResume{
		previousTask: previousTask,
		request:      ctx,
		parts:        parts,
		ready:        make(chan struct{}),
		done:         make(chan struct{}),
	}
	ctx = context.WithValue(ctx, operatorSubagentResumeKey{}, r)
	go func() {
		if _, err := a.spawnSubagent(ctx, tooling.SpawnRequest{Agent: name, Resume: childID, Prompt: text, Background: true}); err != nil {
			r.refuse(err)
		}
	}()
	if err := r.wait(); err != nil {
		return bgtask.Snapshot{}, err
	}
	return r.started, nil
}

type subagentSteeringRuntime interface {
	OwnSubagentSteerTask(parentID, childID string) (string, error)
	SteerOwnSubagentTurn(parentID, childID, taskID, text string, parts []acp.ImagePartRef) (session.QueuedMessage, error)
}

func (a *Agent) canSteerOwnSubagent(mode string) bool {
	_, ok := a.subagentRuntime.(subagentSteeringRuntime)
	return ok && a.canSpawnInMode(mode) && a.subagentAllows(tools.ToolSpawnAgent) && !a.toolsetHidesTool(tools.ToolSpawnAgent)
}

func (a *Agent) steerOwnSubagent(ctx context.Context, mode, childID, text string, files []string) error {
	if !a.canSteerOwnSubagent(mode) {
		return fmt.Errorf("subagent steering is unavailable")
	}
	if err := session.ValidateFolderSessionID(childID); err != nil {
		return err
	}
	rt := a.subagentRuntime.(subagentSteeringRuntime)
	parentID := a.state.GetID()
	task, err := rt.OwnSubagentSteerTask(parentID, childID)
	if err != nil {
		return err
	}
	parts, err := a.readSubagentTransferFiles(ctx, mode, files)
	if err != nil {
		return err
	}
	_, err = rt.SteerOwnSubagentTurn(parentID, childID, task, text, parts)
	return err
}

func (a *Agent) readSubagentTransferFiles(ctx context.Context, mode string, files []string) ([]acp.ImagePartRef, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if _, refused := a.toolCallRefused(mode, "read"); refused || !a.subagentAllows("read") {
		return nil, fmt.Errorf("file transfer requires access to the read tool")
	}
	st := sessionStatePtr(a.state)
	if st == nil || st.GetTurnRestriction() != nil {
		return nil, fmt.Errorf("file transfer is not available in a restricted turn")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := session.ValidateSessionTransferPaths(files); err != nil {
		return nil, err
	}
	storeRoot := a.cfg.ResolvedSessionsRoot()
	if rt, ok := a.subagentRuntime.(interface{ FileStore() *session.FileStore }); ok && rt.FileStore() != nil {
		storeRoot = rt.FileStore().Root
	}
	for _, file := range files {
		path := file
		if name, ok := strings.CutPrefix(file, "asset:"); ok {
			path = filepath.Join(session.AssetsPath(st.GetPersistedSessionDir()), name)
		} else if storeRoot != "" {
			store, e := filepath.EvalSymlinks(storeRoot)
			if e != nil && !os.IsNotExist(e) {
				return nil, e
			}
			if e == nil {
				cwd, e := filepath.EvalSymlinks(st.GetCWD())
				if e != nil {
					return nil, e
				}
				rel, e := filepath.Rel(store, filepath.Join(cwd, filepath.FromSlash(file)))
				if e == nil && filepath.IsLocal(rel) {
					return nil, fmt.Errorf("cannot attach files from the session store as workspace paths")
				}
			}
		}
		if err := a.authorizeTransferRead(ctx, path); err != nil {
			return nil, err
		}
	}
	return session.ReadSessionTransferFiles(st, files)
}
