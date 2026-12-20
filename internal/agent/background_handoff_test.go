package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestWakerReleasesDashboardHandoff(t *testing.T) {
	for _, outcome := range []string{"busy then accepted", "refused", "capped"} {
		t.Run(outcome, func(t *testing.T) {
			pool := bgtask.New(bgtask.Config{})
			t.Cleanup(pool.StopAll)
			attempts := make(chan bool, 4)
			w := fastRetryWaker(func(_ context.Context, wake Wake) error {
				_, waking := pool.HistoryActivityBySession()
				attempts <- waking[wake.SessionID]
				if outcome == "refused" {
					return errors.New("refused")
				}
				if len(attempts) == 1 {
					return session.ErrSessionTurnBusy
				}
				return nil
			})
			if outcome == "capped" {
				w.wakes["chat"] = maxWakesPerSession
			}
			w.Attach(pool)
			snap, err := pool.Start(bgtask.Spec{SessionID: "chat", Command: "echo done", NotifyOnFinish: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Wait(t.Context(), "chat", snap.ID, 0); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				_, pending := pool.HistoryActivityBySession()
				if !pending["chat"] {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("chat is stuck waiting for a continuation")
				}
				time.Sleep(10 * time.Millisecond)
			}
			want := map[string]int{"busy then accepted": 2, "refused": 1, "capped": 0}[outcome]
			if len(attempts) != want {
				t.Fatalf("attempts=%d, want %d", len(attempts), want)
			}
			for range want {
				if !<-attempts {
					t.Error("dashboard went idle before admission")
				}
			}
		})
	}
}
