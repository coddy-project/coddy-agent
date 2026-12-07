package llm

import (
	"container/list"
	"context"
	"sync"
)

type requestTurnKey struct{}

// RequestTurnKind identifies a main-session prompt eligible for cross-turn diagnostics.
type RequestTurnKind string

const (
	RequestTurnAuxiliary      RequestTurnKind = ""
	RequestTurnUser           RequestTurnKind = "user"
	RequestTurnBackgroundWake RequestTurnKind = "background_wake"
)

type requestTurn struct {
	kind              RequestTurnKind
	observer          requestTurnObserver
	cancelled, failed bool
}

type requestTurnObserver interface {
	EndTurn(cancelled, failed bool)
}

// WithRequestTurn brackets a logical prompt. Sequential runs answering steer
// messages share it; an after-turn prompt starts a new bracket. The manager
// calls finish before releasing admission.
func WithRequestTurn(ctx context.Context, kind RequestTurnKind) (context.Context, func()) {
	turn := &requestTurn{kind: kind}
	return context.WithValue(ctx, requestTurnKey{}, turn), func() {
		if turn.observer != nil {
			turn.observer.EndTurn(turn.cancelled, turn.failed)
			turn.observer = nil
		}
	}
}

func requestTurnFrom(ctx context.Context) *requestTurn {
	turn, _ := ctx.Value(requestTurnKey{}).(*requestTurn)
	return turn
}

// NoteRequestRunResult records the result of the latest loop in this prompt.
// A steer interruption can be followed by another loop in the same prompt.
func NoteRequestRunResult(ctx context.Context, cancelled, failed bool) bool {
	if turn := requestTurnFrom(ctx); turn != nil {
		turn.cancelled, turn.failed = cancelled, failed
		return true
	}
	return false
}

// requestBaselines keeps one result per session instance. A lease removes the
// previous result from circulation until the turn ends. Only idle entries are
// evicted, and neither entries nor leases hold a reference to a session.
type requestBaselines[T any] struct {
	limit int
	mu    sync.Mutex
	idle  list.List
	byID  map[uint64]*baselineSlot[T]
}

type baselineResult[T any] struct {
	snapshot T
	reason   string
}

type baselineSlot[T any] struct {
	id     uint64
	idle   *list.Element
	result baselineResult[T]
}

func (s *requestBaselines[T]) begin(id uint64) (*baselineSlot[T], baselineResult[T]) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.byID[id]; slot != nil {
		if slot.idle == nil {
			return nil, baselineResult[T]{reason: "parallel_turn"}
		}
		s.idle.Remove(slot.idle)
		previous := slot.result
		slot.idle, slot.result = nil, baselineResult[T]{}
		return slot, previous
	}
	if len(s.byID) == s.limit {
		oldest := s.idle.Front()
		if oldest == nil {
			return nil, baselineResult[T]{reason: "baseline_capacity"}
		}
		delete(s.byID, oldest.Value.(*baselineSlot[T]).id)
		s.idle.Remove(oldest)
	}
	if s.byID == nil {
		s.byID = make(map[uint64]*baselineSlot[T])
	}
	slot := &baselineSlot[T]{id: id}
	s.byID[id] = slot
	return slot, baselineResult[T]{reason: "no_retained_baseline"}
}

func (s *requestBaselines[T]) finish(slot *baselineSlot[T], result baselineResult[T]) {
	if slot == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slot.result = result
	slot.idle = s.idle.PushBack(slot)
}

func (s *requestBaselines[T]) discard(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.byID[id]; slot != nil && slot.idle != nil {
		s.idle.Remove(slot.idle)
		delete(s.byID, id)
	}
}

func (s *requestBaselines[T]) invalidate(id uint64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.byID[id]; slot != nil && slot.idle != nil {
		slot.result = baselineResult[T]{reason: reason}
	}
}
