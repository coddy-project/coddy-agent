package agent

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func TestBackgroundWakePreservesDispatchDepth(t *testing.T) {
	pool := bgtask.New(bgtask.Config{})
	var batch []bgtask.Snapshot
	for _, depth := range []int{1, 2, 0} {
		snap, err := pool.Launch(bgtask.Spec{DispatchDepth: depth, SessionID: "s", Kind: bgtask.KindAutomation, NotifyOnFinish: true}, func(string, io.Writer) (bgtask.Handle, error) {
			return bgtask.RunFunc(func(context.Context) error { return nil }), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		batch = append(batch, snap)
	}
	if depth := (Wake{Tasks: batch}).RunOpts().WakeDispatchDepth; depth != 2 {
		t.Fatalf("wake option depth = %d, want 2", depth)
	}
	var got []int
	w := NewBackgroundWaker(nil, func(ctx context.Context, _ Wake) error { got = append(got, swarm.DispatchDepth(ctx)); return nil })
	w.startTurn("s", batch)
	w.startTurn("s", batch[2:])
	if len(got) != 2 || got[0] != 2 || got[1] != 0 {
		t.Fatalf("wake depths = %v, want [2 0]", got)
	}
}

func TestBackgroundWakeDepthAfterBusyRetry(t *testing.T) {
	var got []int
	var w *BackgroundWaker
	w = NewBackgroundWaker(nil, func(ctx context.Context, _ Wake) error {
		got = append(got, swarm.DispatchDepth(ctx))
		if len(got) == 1 {
			w.mu.Lock()
			w.pending["s"] = []bgtask.Snapshot{{DispatchDepth: 2}}
			w.mu.Unlock()
			return session.ErrSessionTurnBusy
		}
		return nil
	})
	w.busyRetryFirst = time.Millisecond
	w.busyRetryMax = time.Millisecond
	w.startTurn("s", []bgtask.Snapshot{{DispatchDepth: 1}})
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("retry depths = %v, want [1 2]", got)
	}
}

func TestBackgroundSubagentCapturesDispatchDepth(t *testing.T) {
	rig := newSubagentRig(t, nil)
	rig.approvedDefinition("worker", "")
	rig.setChildProvider(func(*session.State) llm.Provider { return scripted(answerStep("REPORT: done")) })
	req := spawnReq("worker")
	req.Background = true
	if _, err := rig.parentAgent().spawnSubagent(swarm.WithDispatchDepth(context.Background(), 2), req); err != nil {
		t.Fatal(err)
	}
	snap := rig.lastAgentTask()
	if snap.DispatchDepth != 2 {
		t.Fatalf("subagent depth = %d, want 2", snap.DispatchDepth)
	}
	rig.waitTask(snap.ID)
}
