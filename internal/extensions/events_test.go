package extensions

import (
	"sync"
	"testing"
	"time"
)

// A dispatcher may publish an event of its own while handling one. Waiting for
// the dispatch of a turn must not turn that nested publication into a cycle:
// the event bus is a notification mechanism, not a lock boundary.
func TestWaitDispatchAllowsNestedPublish(t *testing.T) {
	bus := NewEventBus()
	entered := make(chan struct{})
	proceed := make(chan struct{})
	var closeEntered sync.Once
	innerDone := make(chan struct{})
	var closeInner sync.Once
	bus.SetDispatcher(func(event Event) {
		if event.Type == "inner" {
			closeInner.Do(func() { close(innerDone) })
			return
		}
		if event.Type != "outer" {
			return
		}
		closeEntered.Do(func() { close(entered) })
		<-proceed
		bus.PublishEvent(Event{Type: "inner"})
	})
	bus.PublishEvent(Event{Type: "outer"})
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("the outer event was not dispatched")
	}
	waited := make(chan struct{})
	go func() {
		bus.WaitDispatch()
		close(waited)
	}()
	// Give WaitDispatch time to enter its critical section before the handler
	// publishes the nested event. The final select is the actual regression
	// check: the wait must finish once the handler does.
	time.Sleep(20 * time.Millisecond)
	close(proceed)
	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("WaitDispatch deadlocked on a nested event publication")
	}
	select {
	case <-innerDone:
	default:
		t.Fatal("WaitDispatch returned before the nested event was dispatched")
	}
}

func TestPublishCarriesSessionMetadataIntoEvent(t *testing.T) {
	bus := NewEventBus()
	events, unsubscribe := bus.Subscribe()
	defer unsubscribe()
	bus.Publish("turn.started", map[string]any{"session_id": "sess_meta", "step": 1})
	event := <-events
	if event.SessionID != "sess_meta" {
		t.Fatalf("session metadata was not lifted into the event: %+v", event)
	}
}
