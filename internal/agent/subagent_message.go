package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

type operatorSubagentResumeKey struct{}

// operatorSubagentResume arbitrates between admitting the child and cancelling
// startup. Only the winner can settle the receipt. The pool's run cancellation
// is independent: it remains in force on both sides of the handoff.
type operatorSubagentResume struct {
	previousTask string
	request      context.Context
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
func (a *Agent) ResumeSubagentForOperator(ctx context.Context, childID, previousTask, name, text string) (bgtask.Snapshot, error) {
	if childID == "" || previousTask == "" || name == "" || strings.TrimSpace(text) == "" {
		return bgtask.Snapshot{}, fmt.Errorf("a child, previous task, definition and nonempty text are required")
	}
	if !a.canSpawn() || a.toolsetHidesTool("spawn_agent") {
		return bgtask.Snapshot{}, fmt.Errorf("the parent cannot delegate to subagents")
	}
	r := &operatorSubagentResume{
		previousTask: previousTask,
		request:      ctx,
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
