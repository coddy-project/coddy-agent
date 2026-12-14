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
	owned    map[string]map[string]bool
}

func BindingStorePath(home, extensionID, channelID string) string {
	return filepath.Join(home, "extension-data", extensionID, "channel-"+channelID+"-sessions.json")
}

func OpenBindingStore(path string) (*BindingStore, error) {
	store := &BindingStore{path: path, sessions: map[string]string{}, owned: map[string]map[string]bool{}}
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
	if err := json.Unmarshal(data, &sessions); err == nil {
		store.sessions = sessions
		return store, nil
	}
	var stored struct {
		Sessions map[string]string          `json:"sessions"`
		Owned    map[string]map[string]bool `json:"owned"`
	}
	if err := json.Unmarshal(data, &stored); err != nil || stored.Sessions == nil {
		_ = os.Remove(path + ".corrupt")
		if err := os.Rename(path, path+".corrupt"); err != nil {
			return nil, err
		}
		return store, nil
	}
	store.sessions = stored.Sessions
	store.owned = stored.Owned
	if store.owned == nil {
		store.owned = map[string]map[string]bool{}
	}
	return store, nil
}

func (s *BindingStore) Current(conversation string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[conversation], nil
}

func (s *BindingStore) Owns(conversation, sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.owned[conversation][sessionID]
}

func (s *BindingStore) Bind(conversation, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := make(map[string]string, len(s.sessions)+1)
	for key, value := range s.sessions {
		sessions[key] = value
	}
	sessions[conversation] = sessionID
	owned := make(map[string]map[string]bool, len(s.owned)+1)
	for key, values := range s.owned {
		owned[key] = make(map[string]bool, len(values)+1)
		for id, allowed := range values {
			owned[key][id] = allowed
		}
	}
	if owned[conversation] == nil {
		owned[conversation] = map[string]bool{}
	}
	owned[conversation][sessionID] = true
	data, err := json.Marshal(map[string]any{"sessions": sessions, "owned": owned})
	if err != nil {
		return err
	}
	if s.path != "" {
		if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
			return err
		}
		temp := s.path + ".tmp"
		if err := os.WriteFile(temp, data, 0o600); err != nil {
			return err
		}
		if err := os.Rename(temp, s.path); err != nil {
			_ = os.Remove(temp)
			return err
		}
	}
	s.sessions = sessions
	s.owned = owned
	return nil
}

func FreshSessionID(extensionID, channelID string, peer Peer, nonce string) string {
	return "sess_ext_" + turnID(extensionID+"\x00"+channelID, peer.Conversation(), "resume:"+nonce)[5:]
}
