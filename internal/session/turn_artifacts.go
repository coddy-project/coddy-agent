package session

import "github.com/EvilFreelancer/coddy-agent/internal/llm"

func (s *State) MessageCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.Messages)
}

// ArtifactsSince snapshots only the files added since the caller recorded
// MessageCount, without copying the conversation on each delivery.
func (s *State) ArtifactsSince(start int) []llm.Artifact {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var files []llm.Artifact
	for i := max(start, 0); i < len(s.Messages); i++ {
		files = append(files, s.Messages[i].Artifacts...)
	}
	return files
}
