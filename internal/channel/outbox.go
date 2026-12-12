package channel

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// What one outbox holds: MAX's numbers, the first driver's.
const (
	DefaultOutboxMax = 50
	DefaultOutboxTTL = 24 * time.Hour
	// maxOutboxAttempts is how often the host tries to send what it parked
	// before it lets it go. A platform that keeps refusing one answer must
	// not keep the channel from the answers after it.
	maxOutboxAttempts = 5
)

// Outbox keeps what could not be sent until it can be. It is on the host's
// disk, one per channel, so that a restart does not lose an answer the
// platform had not taken.
type Outbox struct {
	path string
	max  int
	ttl  time.Duration
	now  func() time.Time

	mu      sync.Mutex
	entries []OutboxEntry
}

// OutboxEntry is one answer the platform has not taken yet.
type OutboxEntry struct {
	Conversation string    `json:"conversation"`
	Key          string    `json:"key"`
	Text         string    `json:"text"`
	Format       string    `json:"format,omitempty"`
	ReplyTo      string    `json:"reply_to,omitempty"`
	First        bool      `json:"first,omitempty"`
	Last         bool      `json:"last,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	// Attempts is how many times the host tried to send it since it was
	// parked.
	Attempts int `json:"attempts"`
}

// OutboxPath is where the outbox of one channel of one package lives.
func OutboxPath(home, extensionID, channelID string) string {
	return filepath.Join(home, "extension-data", extensionID, "channel-"+channelID+"-outbox.json")
}

// OpenOutbox loads the outbox at path. A file that cannot be read is moved
// aside and the outbox starts empty: a damaged file must not stop a channel.
func OpenOutbox(path string) (*Outbox, error) {
	box := &Outbox{path: path, max: DefaultOutboxMax, ttl: DefaultOutboxTTL, now: time.Now}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return box, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []OutboxEntry
	if len(data) == 0 {
		return box, nil
	}
	if json.Unmarshal(data, &entries) != nil {
		_ = os.Remove(path + ".corrupt")
		if err := os.Rename(path, path+".corrupt"); err != nil {
			return nil, err
		}
		return box, nil
	}
	box.entries = entries
	return box, nil
}

// Park puts an answer in the outbox. Past max entries the oldest goes: the
// newest answer is the one a person is waiting for.
func (o *Outbox) Park(entry OutboxEntry) error {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = o.now()
	}
	entry.Attempts = 0
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expireLocked()
	for index, held := range o.entries {
		if held.Conversation == entry.Conversation && held.Key == entry.Key {
			o.entries[index] = entry
			return o.saveLocked()
		}
	}
	for len(o.entries) >= o.max {
		o.entries = o.entries[1:]
	}
	o.entries = append(o.entries, entry)
	return o.saveLocked()
}

// Pending is what the outbox holds for a conversation, oldest first. What
// outlived its time is dropped on the way.
func (o *Outbox) Pending(conversation string) []OutboxEntry {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expireLocked()
	var pending []OutboxEntry
	for _, entry := range o.entries {
		if entry.Conversation == conversation {
			pending = append(pending, entry)
		}
	}
	return pending
}

// PendingAll is every parked answer, oldest first. The channel drains this
// view when its platform is reachable again.
func (o *Outbox) PendingAll() []OutboxEntry {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expireLocked()
	return append([]OutboxEntry(nil), o.entries...)
}

// Sent removes an entry the platform took.
func (o *Outbox) Sent(entry OutboxEntry) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dropLocked(entry)
}

// Failed records that the platform did not take an entry again, and drops it
// once it has been tried too often. It reports whether it was dropped.
func (o *Outbox) Failed(entry OutboxEntry) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for index, held := range o.entries {
		if held.Conversation != entry.Conversation || held.Key != entry.Key {
			continue
		}
		held.Attempts++
		o.entries[index] = held
		if held.Attempts >= maxOutboxAttempts {
			return true, o.dropLocked(held)
		}
		return false, o.saveLocked()
	}
	return false, nil
}

// Len is how many answers every conversation of the channel holds.
func (o *Outbox) Len() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.entries)
}

func (o *Outbox) dropLocked(entry OutboxEntry) error {
	for index, held := range o.entries {
		if held.Conversation == entry.Conversation && held.Key == entry.Key {
			o.entries = append(o.entries[:index], o.entries[index+1:]...)
			return o.saveLocked()
		}
	}
	return nil
}

// expireLocked drops what outlived its time.
func (o *Outbox) expireLocked() {
	now := o.now()
	kept := o.entries[:0]
	for _, entry := range o.entries {
		if now.Sub(entry.CreatedAt) <= o.ttl {
			kept = append(kept, entry)
		}
	}
	o.entries = kept
}

// saveLocked writes the outbox whole, through a temporary file: a process that
// dies mid-write leaves the file of the last complete write in place.
func (o *Outbox) saveLocked() error {
	if len(o.entries) == 0 {
		err := os.Remove(o.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := json.Marshal(o.entries)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(o.path), 0o700); err != nil {
		return err
	}
	temp := o.path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(temp, o.path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}
