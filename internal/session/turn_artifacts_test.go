package session

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestArtifactsSinceExcludesPreviousTurns(t *testing.T) {
	state := &State{Messages: []llm.Message{{Artifacts: []llm.Artifact{{ID: "old"}}}}}
	start := state.MessageCount()
	state.AddMessage(llm.Message{Artifacts: []llm.Artifact{{ID: "new"}}})
	files := state.ArtifactsSince(start)
	if len(files) != 1 || files[0].ID != "new" {
		t.Fatalf("got %v", files)
	}
	files[0].ID = "changed"
	if state.ArtifactsSince(start)[0].ID != "new" {
		t.Fatal("artifact snapshot aliases session state")
	}
	if len(state.ArtifactsSince(3)) != 0 {
		t.Fatal("replayed artifacts after rewind")
	}
}
