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
	// dispatchMu counts active dispatch goroutines. A nested publication is
	// part of the work that produced it: because the parent is still active,
	// the counter cannot reach zero before the child increments it.
	dispatchMu   sync.Mutex
	dispatchCond *sync.Cond
	dispatches   int
}

func NewEventBus() *EventBus {
	bus := &EventBus{subscribers: map[chan Event]struct{}{}}
	bus.dispatchCond = sync.NewCond(&bus.dispatchMu)
	return bus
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
	event := Event{Type: eventType, Data: encoded}
	var metadata struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(encoded, &metadata) == nil {
		event.SessionID = metadata.SessionID
	}
	b.PublishEvent(event)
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
	b.dispatches++
	b.dispatchMu.Unlock()
	go func() {
		defer func() {
			b.dispatchMu.Lock()
			b.dispatches--
			if b.dispatches == 0 {
				b.dispatchCond.Broadcast()
			}
			b.dispatchMu.Unlock()
		}()
		dispatch(event)
	}()
}

// WaitDispatch blocks until the events already published when it starts have
// been handed to their dispatcher. A turn waits for its own events before it
// reports done, so no delivery outlives the work that produced it: a one-shot
// run would otherwise exit mid-call, and a home torn down right after the turn
// would race the store the dispatch reads. The counter is not held while the
// dispatcher runs, so an event handler may publish a nested event; that child
// increments the count before its parent can finish and is waited for too.
func (b *EventBus) WaitDispatch() {
	if b == nil {
		return
	}
	b.dispatchMu.Lock()
	for b.dispatches > 0 {
		b.dispatchCond.Wait()
	}
	b.dispatchMu.Unlock()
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

// FileEditEventData keeps file-edit events inside the documented metadata
// contract. Before/after content can hold secrets and large files, and the
// event bus is broadcast to subscribers rather than filtered per recipient.
func FileEditEventData(sessionID, extension, path string, beforeBytes, afterBytes int64) map[string]any {
	data := map[string]any{
		"session_id": sessionID, "path": path,
		"before_bytes": beforeBytes, "after_bytes": afterBytes,
	}
	if extension != "" {
		data["extension"] = extension
	}
	return data
}
