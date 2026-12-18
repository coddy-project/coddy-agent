package bgtask

import "testing"

func TestStoppedTaskHasNoPendingWake(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	snap, err := pool.Start(Spec{SessionID: "s1", Command: "fixture", NotifyOnFinish: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Stop("s1", snap.ID); err != nil {
		t.Fatal(err)
	}
	if pool.WakePending("s1", snap.ID) {
		t.Fatal("a stopped task still has a wake pending")
	}
}
