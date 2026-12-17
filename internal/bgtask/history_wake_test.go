package bgtask

import (
	"io"
	"testing"
)

func TestHistoryActivityTracksUnclaimedContinuationSeparately(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		watcher, notify, system, stopped, want bool
	}{
		{"waiting to resume", true, true, false, false, true},
		{"no waker", false, true, false, false, false},
		{"silent", true, false, false, false, false},
		{"system", true, true, true, false, false},
		{"stopped", true, true, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := New(Config{})
			t.Cleanup(p.StopAll)
			if tc.watcher {
				p.SubscribeKeyed(WakeWatcherKey, func(Snapshot) {})
			}
			h := &stubHandle{release: make(chan struct{})}
			snap, err := p.Launch(Spec{SessionID: "root", Kind: KindAgent, NotifyOnFinish: tc.notify, Agent: &AgentInfo{SessionID: "child", System: tc.system}}, func(_ string, out io.Writer) (Handle, error) { h.out = out; return h, nil })
			if err != nil {
				t.Fatal(err)
			}
			if tc.stopped {
				if _, err = p.Stop("root", snap.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				h.finish(0)
				waitUntilFinished(t, p, "root", snap.ID, StatusSucceeded)
			}
			running, waking := p.HistoryActivityBySession()
			if len(running) != 0 || waking["root"] != tc.want {
				t.Fatalf("running=%v waking=%v", running, waking)
			}
			if err := p.AcknowledgeResult("root", snap.ID); err != nil {
				t.Fatal(err)
			}
			if _, waking = p.HistoryActivityBySession(); len(waking) != 0 {
				t.Fatalf("acknowledged result: %v", waking)
			}
		})
	}
}
