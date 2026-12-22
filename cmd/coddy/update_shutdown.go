package main

import (
	"errors"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
)

var errUpdateRestart = errors.New("restarting Coddy after an update")

// updateShutdown stops intake and repeatedly applies the same cancellation as
// Stop until the subsystems have drained, including turns admitted just before
// their listener stopped. Detached work is stopped before handing off.
func updateShutdown(rt *serve.Runtime, stop func()) (request, finish func()) {
	requested := make(chan struct{})
	closing := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-requested:
		case <-closing:
			return
		}
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			cancelUpdateTurns(rt)
			select {
			case <-closing:
				return
			case <-ticker.C:
			}
		}
	}()
	return func() {
			bgtask.Default().SetDraining(true)
			close(requested)
			stop()
		}, func() {
			close(closing)
			<-done
			select {
			case <-requested:
				awaitUpdateTurns(rt)
				bgtask.Default().StopAll()
			default:
			}
		}
}

func awaitUpdateTurns(rt *serve.Runtime) {
	if rt.Mgr == nil {
		return
	}
	bound := time.NewTimer(5 * time.Second)
	defer bound.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for len(rt.Mgr.ActiveTurnSessionIDs()) > 0 {
		cancelUpdateTurns(rt)
		select {
		case <-bound.C:
			rt.Log.Warn("active sessions did not stop before the update drain deadline")
			return
		case <-ticker.C:
		}
	}
}

func cancelUpdateTurns(rt *serve.Runtime) {
	if rt.Mgr == nil {
		return
	}
	for _, id := range rt.Mgr.ActiveTurnSessionIDs() {
		rt.Mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: id})
	}
}
