package session

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestInterruptedTurnDoesNotMatchPreviousTurnMarker(t *testing.T) {
	state := &State{ID: "sess_interrupt"}
	state.AddMessage(llm.Message{Role: llm.RoleUser, Content: "old prompt"})
	state.AddMessage(llm.Message{Role: llm.RoleUser, Content: interruptedTurnInstruction, InterruptedTurn: true})
	state.markTurnMessageStart()
	state.SetUserCancelledTurn()
	manager := &Manager{}
	manager.recordInterruptedTurn(state)
	messages := state.GetMessages()
	if len(messages) != 3 || !messages[2].InterruptedTurn {
		t.Fatalf("interruption was not recorded for the current turn: %+v", messages)
	}
}
