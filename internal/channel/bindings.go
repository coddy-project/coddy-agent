package channel

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

type BindingStore struct {
	path string

	mu       sync.Mutex
	sessions map[string]string
}

func BindingStorePath(home, extensionID, channelID string) string {
	return filepath.Join(home, "extension-data", extensionID, "channel-"+channelID+"-sessions.json")
}

func OpenBindingStore(path string) (*BindingStore, error) {
	store := &BindingStore{path: path, sessions: map[string]string{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return store, nil
	}
	var sessions map[string]string
	if err := json.Unmarshal(data, &sessions); err != nil {
		return nil, err
	}
	if sessions != nil {
		store.sessions = sessions
	}
	return store, nil
}

func (s *BindingStore) Current(conversation string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[conversation], nil
}

func (s *BindingStore) Bind(conversation, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[conversation] = sessionID
	data, err := json.Marshal(map[string]string(s.sessions))
	if err != nil {
		return err
	}
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	temp := s.path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, s.path)
}

func FreshSessionID(extensionID, channelID string, peer Peer, nonce string) string {
	return "sess_ext_" + turnID(extensionID+"\x00"+channelID, peer.Conversation(), "resume:"+nonce)[5:]
}
