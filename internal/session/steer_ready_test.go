package session

import "testing"

func TestSteerReady(t *testing.T) {
	s := &State{}
	s.OpenMessageQueue()
	defer s.CloseMessageQueue()
	ready := s.SteerReady()
	if _, err := s.EnqueueMessageWithMode("later", QueueModeAfterTurn, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
		t.Fatal("deferred message woke a running step")
	default:
	}
	if _, err := s.EnqueueMessage("now"); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []<-chan struct{}{ready, s.SteerReady()} {
		select {
		case <-ch:
		default:
			t.Fatal("lost steer before or after subscribing")
		}
	}
	if got := s.TakeQueuedMessages(); len(got) != 1 || got[0].Text != "now" {
		t.Fatal("the waiter consumed a follow-up")
	}
	select {
	case <-s.SteerReady():
		t.Fatal("stale wake after drain")
	default:
	}
}
