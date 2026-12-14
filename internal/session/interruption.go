package session

import (
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

const interruptedTurnInstruction = "The person interrupted the preceding request and does not want it continued. Answer the next thing the person says; do not resume the interrupted request on your own."

func (s *State) markTurnMessageStart() {
	start := len(s.GetMessages())
	s.mu.Lock()
	s.turnMessageStart = start
	s.mu.Unlock()
}

func (s *State) interruptedTurnStart() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.turnMessageStart
}

// recordInterruptedTurn closes a user-cancelled turn in the transcript. The
// marker is projected to the model like other host-authored user-role records,
// while surfaces render it as a system notice. One marker covers all admissions
// that belong to the same interrupted prompt.
func (m *Manager) recordInterruptedTurn(state *State) {
	if state == nil || !state.IsUserCancelledTurn() || m.isDeleting(state.ID) {
		return
	}
	messages := state.GetMessages()
	start := state.interruptedTurnStart()
	for index := len(messages) - 1; index >= start && index >= 0; index-- {
		if messages[index].InterruptedTurn {
			return
		}
		if isRealUser(messages[index]) {
			break
		}
	}
	state.AddMessage(llm.Message{
		Role:            llm.RoleUser,
		Content:         interruptedTurnInstruction,
		InterruptedTurn: true,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
}
