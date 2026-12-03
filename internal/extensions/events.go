package extensions

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

type Event struct {
	Type      string          `json:"type"`
	SessionID string          `json:"session_id,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
}

type EventBus struct {
	mu          sync.Mutex
	subscribers map[chan Event]struct{}
	dispatch    func(Event)
	// dispatchMu serialises dispatchWG.Add with WaitDispatch, and dispatchWG
	// counts the dispatch goroutines of published events.
	dispatchMu sync.Mutex
	dispatchWG sync.WaitGroup
}

func NewEventBus() *EventBus {
	return &EventBus{subscribers: map[chan Event]struct{}{}}
}

var eventBuses sync.Map

func EventBusForHome(home string) *EventBus {
	if bus, ok := eventBuses.Load(home); ok {
		return bus.(*EventBus)
	}
	bus := NewEventBus()
	actual, _ := eventBuses.LoadOrStore(home, bus)
	return actual.(*EventBus)
}

func (b *EventBus) Publish(eventType string, data any) {
	if b == nil {
		return
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return
	}
	b.PublishEvent(Event{Type: eventType, Data: encoded})
}

func (b *EventBus) PublishEvent(event Event) {
	if b == nil {
		return
	}
	b.mu.Lock()
	dispatch := b.dispatch
	for subscriber := range b.subscribers {
		select {
		case subscriber <- event:
		default:
		}
	}
	b.mu.Unlock()
	if dispatch == nil {
		return
	}
	b.dispatchMu.Lock()
	b.dispatchWG.Add(1)
	b.dispatchMu.Unlock()
	go func() {
		defer b.dispatchWG.Done()
		dispatch(event)
	}()
}

// WaitDispatch blocks until the events published so far have been handed to
// their dispatcher. A turn waits for its own events before it reports done, so
// no delivery outlives the work that produced it: a one-shot run would
// otherwise exit mid-call, and a home torn down right after the turn would
// race the store the dispatch reads.
func (b *EventBus) WaitDispatch() {
	if b == nil {
		return
	}
	b.dispatchMu.Lock()
	defer b.dispatchMu.Unlock()
	b.dispatchWG.Wait()
}

func (b *EventBus) SetDispatcher(dispatch func(Event)) {
	b.mu.Lock()
	b.dispatch = dispatch
	b.mu.Unlock()
}

func (b *EventBus) Subscribe() (<-chan Event, func()) {
	channel := make(chan Event, 64)
	b.mu.Lock()
	b.subscribers[channel] = struct{}{}
	b.mu.Unlock()
	var once sync.Once
	return channel, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subscribers, channel)
			b.mu.Unlock()
		})
	}
}

func (r *Runtime) DispatchEvent(ctx context.Context, home string, event Event) {
	entries, err := NewStore(home).List()
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 || entry.Backend.Type == "" {
			continue
		}
		subscribed := false
		for _, eventType := range entry.Contributes.Events {
			if eventType == event.Type {
				subscribed = true
				break
			}
		}
		if !subscribed {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = r.InvokeSession(callCtx, entry, "event.notify", SessionContext{ID: event.SessionID}, event, &LocalHost{Home: home, CWD: ".", Events: nil})
		cancel()
	}
}
