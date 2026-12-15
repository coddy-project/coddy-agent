package session

import (
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

const interruptedTurnInstruction = "The person interrupted the preceding request and does not want it continued. Answer the next thing the person says; do not resume the interrupted request on your own."

func (s *State) markTurnMessageStart() {
	s.mu.Lock()
	s.turnMessageStart = len(s.Messages)
	s.mu.Unlock()
}

func (s *State) hasTurnInterruption() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.Messages) - 1; i >= s.turnMessageStart; i-- {
		if s.Messages[i].InterruptedTurn {
			return true
		}
		if isRealUser(s.Messages[i]) {
			break
		}
	}
	return false
}

// recordInterruptedTurn closes a user-cancelled turn in the transcript. The
// marker is projected to the model like other host-authored user-role records,
// while surfaces render it as a system notice. One marker covers all admissions
// that belong to the same interrupted prompt.
func (m *Manager) recordInterruptedTurn(state *State) {
	if state == nil || !state.IsUserCancelledTurn() || m.isDeleting(state.ID) {
		return
	}
	if state.hasTurnInterruption() {
		return
	}
	state.AddMessage(llm.Message{
		Role:            llm.RoleUser,
		Content:         interruptedTurnInstruction,
		InterruptedTurn: true,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
}
