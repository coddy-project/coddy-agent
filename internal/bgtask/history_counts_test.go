package bgtask

import (
	"io"
	"path/filepath"
	"reflect"
	"testing"
)

// startHeld launches a KindAgent task that stays in flight until the returned
// handle is finished, the way the agent runtime launches a subagent run.
func startHeld(t *testing.T, p *Pool, sessionID, childID string, system bool) (Snapshot, *stubHandle) {
	t.Helper()
	h := &stubHandle{release: make(chan struct{})}
	snap, err := p.Launch(Spec{
		SessionID: sessionID,
		Kind:      KindAgent,
		Agent:     &AgentInfo{Name: "worker", SessionID: childID, System: system},
	}, func(_ string, out io.Writer) (Handle, error) { h.out = out; return h, nil })
	if err != nil {
		t.Fatal(err)
	}
	return snap, h
}

func startCommand(t *testing.T, p *Pool, sessionID string) Snapshot {
	t.Helper()
	snap, err := p.Start(Spec{SessionID: sessionID, Kind: KindCommand, Command: "sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// A sessions listing shows a row per root conversation, so work a child
// session still has in flight - a nested subagent or a background command a
// run left behind - is what the root row's activity has to see.
func TestRunningHistoryCountsBySessionFoldsChildWorkIntoTheRoot(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	t.Cleanup(pool.StopAll)

	startCommand(t, pool, "root") // root's own background command
	agent, agentH := startHeld(t, pool, "root", "child", false)
	startCommand(t, pool, "child")              // work the child has in flight
	startHeld(t, pool, "child", "grand", false) // the child's own subagent
	startCommand(t, pool, "grand")

	want := map[string]int{"root": 5}
	if got := pool.RunningHistoryCountsBySession(); !reflect.DeepEqual(got, want) {
		t.Fatalf("counts=%v, want %v", got, want)
	}

	// The run that spawned the child is over, its record still in the pool:
	// the child's remaining work still counts toward the root conversation.
	agentH.finish(0)
	waitUntilFinished(t, pool, "root", agent.ID, StatusSucceeded)
	want = map[string]int{"root": 4}
	if got := pool.RunningHistoryCountsBySession(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after run end counts=%v, want %v", got, want)
	}

	// The record that named the child is gone: what the child and its own
	// descendants still run keeps counting toward the root, because each task
	// captured its owner while the relation was known.
	if err := pool.Forget("root", agent.ID); err != nil {
		t.Fatal(err)
	}
	want = map[string]int{"root": 4}
	if got := pool.RunningHistoryCountsBySession(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after forget counts=%v, want %v", got, want)
	}
}

// A task admitted after the record that named its session was cleared finds
// its root through the registered bundle paths instead: a child's bundle
// nests under its parent's, so the outermost registered ancestor is the
// conversation. No directory is read.
func TestRunningHistoryCountsBySessionDerivesTheRootFromTheBundle(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})

	root := filepath.Join(t.TempDir(), "sess_root")
	t.Cleanup(pool.StopAll)
	pool.SetSessionDir("root", root)
	pool.SetSessionDir("child", filepath.Join(root, "subagents", "sess_child"))
	pool.SetSessionDir("grand", filepath.Join(root, "subagents", "sess_child", "subagents", "sess_grand"))
	// A session above root in the tree is not its parent: the link only holds
	// through the subagents nesting.
	pool.SetSessionDir("host", filepath.Dir(root))
	// A session with no bundle registered has no parent the pool can see.
	startCommand(t, pool, "grand")
	startCommand(t, pool, "drifter")

	want := map[string]int{"root": 1, "drifter": 1}
	if got := pool.RunningHistoryCountsBySession(); !reflect.DeepEqual(got, want) {
		t.Fatalf("counts=%v, want %v", got, want)
	}
}

// System errands and finished work are not activity; a system task still
// names the child session it runs, so work under that child attributes to
// the conversation that owns it.
func TestRunningHistoryCountsBySessionSkipsSystemAndFinished(t *testing.T) {
	runner := &stubRunner{}
	pool := NewWithRunner(Config{}, runner)
	t.Cleanup(pool.StopAll)

	if got := pool.RunningHistoryCountsBySession(); len(got) != 0 {
		t.Fatalf("empty pool counts=%v", got)
	}

	startHeld(t, pool, "root", "syschild", true)
	startCommand(t, pool, "syschild")

	done := startCommand(t, pool, "root")
	runner.last().finish(0)
	waitUntilFinished(t, pool, "root", done.ID, StatusSucceeded)

	want := map[string]int{"root": 1}
	if got := pool.RunningHistoryCountsBySession(); !reflect.DeepEqual(got, want) {
		t.Fatalf("counts=%v, want %v", got, want)
	}
}

// A parent chain the pool's data cannot produce still has to terminate.
func TestRunningHistoryCountsBySessionTerminatesOnACycle(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	t.Cleanup(pool.StopAll)

	startHeld(t, pool, "a", "b", false)
	startHeld(t, pool, "b", "a", false)

	counts := pool.RunningHistoryCountsBySession()
	total := 0
	for _, n := range counts {
		total += n
	}
	if total != 2 {
		t.Fatalf("counts=%v, want two tasks counted", counts)
	}
}
