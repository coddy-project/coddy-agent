package bgtask

import (
	"context"
	"time"
)

type funcHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// RunFunc starts cancellable in-process work for Pool.Launch. The function
// must return when its context is cancelled by Stop or the task timeout.
func RunFunc(run func(context.Context) error) Handle {
	// Only the pool decides when to stop or time out this task. A turn's context
	// can carry mutable turn state and ends independently of detached work.
	ctx, cancel := context.WithCancel(context.Background())
	h := &funcHandle{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		defer cancel()
		h.err = run(ctx)
	}()
	return h
}

func (h *funcHandle) Wait() (int, error) {
	<-h.done
	if h.err != nil {
		return 1, h.err
	}
	return 0, nil
}

func (h *funcHandle) Stop(time.Duration) error    { h.cancel(); return nil }
func (h *funcHandle) PID() int                    { return 0 }
func (h *funcHandle) ProcessStartedAt() time.Time { return time.Time{} }
