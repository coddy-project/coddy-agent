package channel

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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

	mu         sync.Mutex
	entries    []OutboxEntry
	mediaTrash []string
}

// OutboxEntry is one answer the platform has not taken yet.
type OutboxEntry struct {
	NoticeScope  *NoticeScope  `json:"notice_scope,omitempty"`
	Notice       *NoticeHeader `json:"notice,omitempty"`
	Conversation string        `json:"conversation"`
	Peer         *Peer         `json:"peer,omitempty"`
	Key          string        `json:"key"`
	Text         string        `json:"text"`
	Format       string        `json:"format,omitempty"`
	ReplyTo      string        `json:"reply_to,omitempty"`
	First        bool          `json:"first,omitempty"`
	Last         bool          `json:"last,omitempty"`
	NeedsSplit   bool          `json:"needs_split,omitempty"`
	// SplitGroup ties the pieces of one resplit answer to its original slot.
	SplitGroup  string            `json:"split_group,omitempty"`
	SessionID   string            `json:"session_id,omitempty"`
	Attachment  *OutboxAttachment `json:"attachment,omitempty"`
	StepRequest *StepRequest      `json:"step_request,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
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

type OutboxAttachment struct {
	Name    string `json:"name"`
	MIME    string `json:"mime,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Size    int64  `json:"size"`
	Caption string `json:"caption,omitempty"`
	Path    string `json:"path"`
}

// ParkAttachment snapshots a host file beside the outbox before parking its
// entry. The snapshot, rather than a process-local blob handle, survives a
// restart and cannot follow later changes to the agent's workspace file.
func (o *Outbox) ParkAttachment(entry OutboxEntry, sourcePath string) error {
	if entry.Attachment == nil {
		return errors.New("outbox attachment metadata is required")
	}
	info, err := os.Lstat(sourcePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() != entry.Attachment.Size {
		return errors.New("outbox attachment source is missing, not regular, or changed size")
	}
	dir := o.path + ".media"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("%x", sha256Sum(entry.Conversation+"\x00"+entry.Key))
	path := filepath.Join(dir, name)
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	temp, err := os.CreateTemp(dir, ".upload-")
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(temp, io.LimitReader(source, entry.Attachment.Size+1))
	closeErr := temp.Close()
	if copyErr != nil || closeErr != nil || written != entry.Attachment.Size {
		_ = os.Remove(temp.Name())
		return errors.Join(copyErr, closeErr, errors.New("outbox attachment changed while copying"))
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		_ = os.Remove(temp.Name())
		return err
	}
	entry.Attachment.Path = path
	if err := o.Park(entry); err != nil {
		return err
	}
	return nil
}

// AttachmentPath returns the snapshot path only when it is inside this
// outbox's media directory.
func (o *Outbox) AttachmentPath(entry OutboxEntry) (string, bool) {
	if entry.Attachment == nil {
		return "", false
	}
	root := filepath.Clean(o.path + ".media")
	path := filepath.Clean(entry.Attachment.Path)
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.Base(path) != rel {
		return "", false
	}
	return path, true
}

func sha256Sum(text string) [32]byte {
	return sha256.Sum256([]byte(text))
}

// Park puts an answer in the outbox. Past max entries the oldest goes: the
// newest answer is the one a person is waiting for.
func (o *Outbox) Park(entry OutboxEntry) error {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = o.now()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expireLocked()
	for index, held := range o.entries {
		if held.Conversation == entry.Conversation && held.Key == entry.Key {
			if held.StepRequest != nil && entry.StepRequest != nil && held.StepRequest.Step.Seq >= entry.StepRequest.Step.Seq {
				return o.saveLocked()
			}
			entry.Attempts = held.Attempts
			entry.SplitGroup = held.SplitGroup
			o.entries[index] = entry
			return o.saveLocked()
		}
	}
	for o.slotsLocked() >= o.max {
		o.evictOldestLocked()
	}
	entry.Attempts = 0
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

func (o *Outbox) Has(conversation, key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expireLocked()
	for _, entry := range o.entries {
		if entry.Conversation == conversation && entry.Key == key {
			return true
		}
	}
	return false
}

// hasNotice matches any pending text piece or attachment of a notice.
func (o *Outbox) hasNotice(conversation, id string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expireLocked()
	for _, entry := range o.entries {
		if entry.Conversation == conversation && (entry.Notice != nil || entry.NoticeScope != nil) &&
			(entry.Key == id || strings.HasPrefix(entry.Key, id+":")) {
			return true
		}
	}
	return false
}

func (o *Outbox) Resplit(entry OutboxEntry, pieces []string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	for index, held := range o.entries {
		if held.Conversation != entry.Conversation || held.Key != entry.Key || !held.NeedsSplit {
			continue
		}
		replacement := make([]OutboxEntry, 0, len(pieces))
		for pieceIndex, text := range pieces {
			part := held
			part.Text = text
			part.NeedsSplit = false
			part.SplitGroup = held.Key
			part.First = pieceIndex == 0
			part.Last = pieceIndex == len(pieces)-1
			if pieceIndex > 0 {
				part.Key = fmt.Sprintf("%s:%d", held.Key, pieceIndex+1)
			}
			replacement = append(replacement, part)
		}
		o.entries = append(o.entries[:index], append(replacement, o.entries[index+1:]...)...)
		return o.saveLocked()
	}
	return nil
}

func (o *Outbox) SetStepMessageKey(entry OutboxEntry, messageKey string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	for index, held := range o.entries {
		if held.Conversation == entry.Conversation && held.Key == entry.Key && held.StepRequest != nil {
			held.StepRequest.MessageKey = messageKey
			o.entries[index] = held
			return o.saveLocked()
		}
	}
	return nil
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
	return o.slotsLocked()
}

// Resplit keeps a group's remaining pieces contiguous, even as they are sent.
func (o *Outbox) slotsLocked() int {
	slots := 0
	var previous OutboxEntry
	for _, entry := range o.entries {
		if !sameSplitGroup(previous, entry) {
			slots++
		}
		previous = entry
	}
	return slots
}

func sameSplitGroup(a, b OutboxEntry) bool {
	return a.SplitGroup != "" && a.SplitGroup == b.SplitGroup && a.Conversation == b.Conversation
}

func (o *Outbox) evictOldestLocked() {
	oldest := o.entries[0]
	o.removeMediaLocked(oldest)
	o.entries = o.entries[1:]
	for len(o.entries) > 0 && sameSplitGroup(oldest, o.entries[0]) {
		o.entries = o.entries[1:]
	}
}

func (o *Outbox) dropLocked(entry OutboxEntry) error {
	for index, held := range o.entries {
		if held.Conversation == entry.Conversation && held.Key == entry.Key {
			o.entries = append(o.entries[:index], o.entries[index+1:]...)
			o.removeMediaLocked(held)
			return o.saveLocked()
		}
	}
	return nil
}

func (o *Outbox) removeMediaLocked(entry OutboxEntry) {
	if path, ok := o.AttachmentPath(entry); ok {
		o.mediaTrash = append(o.mediaTrash, path)
	}
}

func (o *Outbox) commitMediaTrashLocked() {
	for _, path := range o.mediaTrash {
		_ = os.Remove(path)
	}
	o.mediaTrash = nil
}

// expireLocked drops what outlived its time.
func (o *Outbox) expireLocked() {
	now := o.now()
	kept := o.entries[:0]
	for _, entry := range o.entries {
		if now.Sub(entry.CreatedAt) <= o.ttl {
			kept = append(kept, entry)
		} else {
			o.removeMediaLocked(entry)
		}
	}
	o.entries = kept
}

// saveLocked writes the outbox whole, through a temporary file: a process that
// dies mid-write leaves the file of the last complete write in place.
func (o *Outbox) saveLocked() error {
	if len(o.entries) == 0 {
		err := os.Remove(o.path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		o.commitMediaTrashLocked()
		return nil
	}
	data, err := json.Marshal(o.entries)
	if err != nil {
		return err
	}
	if err := atomicWrite(o.path, data); err != nil {
		return err
	}
	o.commitMediaTrashLocked()
	return nil
}

func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}
