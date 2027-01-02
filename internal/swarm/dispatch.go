package swarm

import (
	"context"
	"net/http"
	"strconv"
	"sync/atomic"
)

// A process runs at most one relay. The tools use its live mounts (including
// tunnels) without persisting or handing a relay credential to the model.
var dispatcher atomic.Pointer[http.Handler]

func PublishDispatcher(handler http.Handler) func() {
	dispatcher.Store(&handler)
	return func() { dispatcher.CompareAndSwap(&handler, nil) }
}

func Dispatcher() http.Handler {
	if h := dispatcher.Load(); h != nil {
		return *h
	}
	return nil
}

// DispatchDepth counts delegated agent turns, not transport hops. A remote
// coordinator may fan out once more. A receiving worker must not do so again.
const MaxDispatchDepth = 2
const DispatchDepthHeader = "X-Coddy-Swarm-Depth"

type dispatchDepthKey struct{}

func DispatchContext(r *http.Request) context.Context {
	ctx := r.Context()
	raw := r.Header.Get(DispatchDepthHeader)
	if raw == "" {
		return ctx
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > MaxDispatchDepth {
		n = MaxDispatchDepth
	}
	return WithDispatchDepth(ctx, n)
}

// WithDispatchDepth carries just the delegation budget into detached work.
func WithDispatchDepth(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, dispatchDepthKey{}, n)
}

func DispatchDepth(ctx context.Context) int {
	depth, _ := ctx.Value(dispatchDepthKey{}).(int)
	return depth
}
