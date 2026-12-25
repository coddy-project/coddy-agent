package session

import "sync"

// AttentionSnapshot is a server-wide indicator, not an event log. Never put
// conversation content or identifiers in the native notification channel.
type AttentionSnapshot struct {
	Active   bool   `json:"active"`
	Revision uint64 `json:"revision"`
	Event    string `json:"event"`
}

// TurnAttention belongs to one Manager. Keep counts so a parallel turn cannot
// clear a prompt in a different chat. The zero value is idle.
type TurnAttention struct {
	mu                            sync.Mutex
	turns, permissions, questions int
	terminal                      string
	state                         AttentionSnapshot
}

func (a *TurnAttention) Snapshot() AttentionSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state
	if s.Event == "" {
		s.Event = "idle"
	}
	return s
}

func (a *TurnAttention) change(counter *int, delta int, failed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	*counter += delta
	// A new period of activity must not replay an earlier completion when
	// a standalone detached prompt clears. A prompt already waiting at the
	// end of a root turn, however, only hides that turn's outcome.
	if !a.state.Active {
		a.terminal = ""
	}
	if counter == &a.turns && a.turns == 0 {
		a.terminal = "done"
		if failed {
			a.terminal = "error"
		}
	}
	event := a.terminal
	switch {
	case a.permissions > 0:
		event = "permission"
	case a.questions > 0:
		event = "question"
	case a.turns > 0:
		event = "running"
	case event == "":
		event = "idle"
	}
	if event != a.state.Event {
		a.state.Revision++
		a.state.Event = event
		a.state.Active = a.turns+a.permissions+a.questions > 0
	}
}

// BeginTurn counts a root run until the caller reports its outcome.
func (a *TurnAttention) BeginTurn() {
	a.change(&a.turns, 1, false)
}

func (a *TurnAttention) EndTurn(failed bool) {
	a.change(&a.turns, -1, failed)
}

// WaitPermission and WaitQuestion cover only prompts that can be answered.
func (a *TurnAttention) WaitPermission() func() {
	a.change(&a.permissions, 1, false)
	return func() { a.change(&a.permissions, -1, false) }
}

func (a *TurnAttention) WaitQuestion() func() {
	a.change(&a.questions, 1, false)
	return func() { a.change(&a.questions, -1, false) }
}
