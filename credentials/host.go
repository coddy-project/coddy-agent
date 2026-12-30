// Package credentials lets an embedding application own Coddy's API keys and
// configured remote tokens. A standalone server has no Host.
package credentials

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
)

// Key identifies a single generation. A Store must bind all four fields,
// including on reads and deletes, not just the opaque reference.
type Key struct {
	Owner, Purpose, Target, Ref string
}

// Store implementations must be safe for concurrent calls. Put creates a new
// record, never overwriting another generation. Delete is idempotent.
type Store interface {
	Put(Key, string) error
	Get(Key) (string, error)
	Delete(Key) error
}

// ErrUnavailable deliberately hides backend error text from logs and clients.
var ErrUnavailable = errors.New("host credential unavailable; unlock the store or enter the credential again")

type Host struct {
	owner string
	store Store
}

// New binds one installation to its store. A nil store means unavailable,
// not permission to fall back to plaintext.
func New(owner string, store Store) *Host {
	return &Host{owner: strings.TrimSpace(owner), store: store}
}

type hostKey struct{}

// WithHost opts an embedded server into protected credentials before startup.
func WithHost(ctx context.Context, host *Host) context.Context {
	if host == nil {
		host = &Host{}
	}
	return context.WithValue(ctx, hostKey{}, host)
}

func FromContext(ctx context.Context) *Host {
	h, _ := ctx.Value(hostKey{}).(*Host)
	return h
}

func (h *Host) available() bool { return h != nil && h.owner != "" && h.store != nil }

// ValidValue checks a replacement without contacting the store.
func ValidValue(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.ContainsAny(value, "\r\n\x00")
}

func (h *Host) Put(purpose, target, value string) (string, error) {
	if !h.available() || !ValidValue(value) {
		return "", ErrUnavailable
	}
	var id [16]byte
	rand.Read(id[:])
	ref := hex.EncodeToString(id[:])
	if err := h.store.Put(Key{h.owner, purpose, target, ref}, value); err != nil {
		return "", ErrUnavailable
	}
	return ref, nil
}

// Configured reports a saved binding, not whether the native store is unlocked.
// A session store can also tell us that a reference expired on restart.
func (h *Host) Configured(purpose, target, ref string) bool {
	if h == nil || ref == "" {
		return false
	}
	if session, ok := h.store.(*memoryStore); ok {
		_, present := session.entries.Load(Key{h.owner, purpose, target, ref})
		return present
	}
	return true
}

func (h *Host) Resolve(purpose, target, ref string) (string, error) {
	if !h.available() {
		return "", ErrUnavailable
	}
	value, err := h.store.Get(Key{h.owner, purpose, target, ref})
	if err != nil || !ValidValue(value) {
		return "", ErrUnavailable
	}
	return value, nil
}

func (h *Host) Delete(purpose, target, ref string) error {
	if !h.available() || h.store.Delete(Key{h.owner, purpose, target, ref}) != nil {
		return ErrUnavailable
	}
	return nil
}

// NewSession retains values only for the lifetime of this Host. A fresh Host
// cannot use references left by an earlier process, even with the same owner.
func NewSession(owner string) *Host { return New(owner, &memoryStore{}) }

type memoryStore struct{ entries sync.Map }

func (s *memoryStore) Put(k Key, v string) error {
	if _, exists := s.entries.LoadOrStore(k, v); exists {
		return ErrUnavailable
	}
	return nil
}
func (s *memoryStore) Get(k Key) (string, error) {
	v, ok := s.entries.Load(k)
	if !ok {
		return "", ErrUnavailable
	}
	return v.(string), nil
}
func (s *memoryStore) Delete(k Key) error { s.entries.Delete(k); return nil }
