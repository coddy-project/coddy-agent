package channel

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sync"
)

type BindingStore struct {
	path string

	mu       sync.Mutex
	sessions map[string]string
	owned    map[string]map[string]bool
	selected map[string]string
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
	if err := json.Unmarshal(data, &sessions); err == nil && sessions != nil {
		store.sessions = sessions
		return store, nil
	}
	var stored struct {
		Sessions map[string]string          `json:"sessions"`
		Selected map[string]string          `json:"selected"`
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
	store.selected = stored.Selected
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

// BoundSession reads the privileged selection and the chat's own binding
// under one lock. A legacy binding may refer to the default session without
// a separate ownership record.
func (s *BindingStore) BoundSession(conversation, defaultID string, allowSelection bool) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if selected := s.selected[conversation]; allowSelection && selected != "" {
		return selected
	}
	id := s.sessions[conversation]
	if id == defaultID || s.owned[conversation][id] {
		return id
	}
	return ""
}

func (s *BindingStore) Owns(conversation, sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.owned[conversation][sessionID]
}

// Owners returns the original conversations for menu labels in one pass.
// Selecting another conversation's session never changes its owner.
func (s *BindingStore) Owners() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	owners := make(map[string]string)
	for peer, ids := range s.owned {
		for id, owned := range ids {
			if owned {
				owners[id] = peer
			}
		}
	}
	return owners
}

func (s *BindingStore) Selected(conversation string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selected[conversation]
}

func (s *BindingStore) Bind(conversation, sessionID string) error {
	return s.bind(conversation, sessionID, true)
}

// Select records a switch that still requires administrator privileges on use.
func (s *BindingStore) Select(conversation, sessionID string) error {
	return s.bind(conversation, sessionID, false)
}

func (s *BindingStore) bind(conversation, sessionID string, own bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := maps.Clone(s.sessions)
	selected := make(map[string]string, len(s.selected)+1)
	maps.Copy(selected, s.selected)
	owned := maps.Clone(s.owned)
	if own {
		sessions[conversation] = sessionID
		delete(selected, conversation)
		ids := make(map[string]bool, len(owned[conversation])+1)
		maps.Copy(ids, owned[conversation])
		ids[sessionID] = true
		owned[conversation] = ids
	} else {
		selected[conversation] = sessionID
	}
	data, err := json.Marshal(map[string]any{"sessions": sessions, "owned": owned, "selected": selected})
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
	s.selected = selected
	return nil
}

func FreshSessionID(extensionID, channelID string, peer Peer, nonce string) string {
	return "sess_ext_" + turnID(extensionID+"\x00"+channelID, peer.Conversation(), "resume:"+nonce)[5:]
}
