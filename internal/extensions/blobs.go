package extensions

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	blobHandlePrefix = "blob_"

	// maxBlobBytes caps one blob, maxBlobTotal every live blob of one
	// extension and maxBlobCount how many it holds at once. A blob is a file
	// on the operator's disk that a guest asked for by handle.
	maxBlobBytes = 512 << 20
	maxBlobTotal = 2 << 30
	maxBlobCount = 64

	// maxBlobChunk is the most one blob.read returns and one blob.write takes.
	maxBlobChunk = 2 << 20

	// blobTTL is how long an untouched blob lives. A guest that dies between
	// create and release would otherwise leave its file behind for good.
	blobTTL = 24 * time.Hour
)

var (
	errBlobTooLarge = &HostCallError{Code: "too_large", Message: "the blob would exceed its limit"}
	errBlobReadOnly = &HostCallError{Code: "invalid_request", Message: "the blob is read-only or was released"}
)

// Blobs carry file bodies between the host and a guest without passing them
// through the guest's memory, which is capped at 64 MiB: a guest uploads a
// 250 MiB video by handle, and the host hands it a document the agent made
// the same way.
//
// A blob belongs to one extension. The guest knows it by a handle that names
// nothing on disk, and any instance of that extension may use it: the one
// that downloaded an attachment and the one that later answers for the same
// channel are two instances of one package.
type Blob struct {
	Owner  string
	Handle string
	Name   string
	MIME   string
	// Attached is set when the file is the host's, such as a document the
	// agent made: releasing the handle leaves the file where it is.
	Attached bool

	source   os.FileInfo // original identity of an attached file
	store    *BlobStore
	path     string
	size     int64
	touched  time.Time
	released bool
}

// BlobStore holds the live blobs of one Coddy home in this process.
type BlobStore struct {
	home string

	mu      sync.Mutex
	blobs   map[string]*Blob
	tickets map[string]blobTicket
	swept   time.Time
}

var blobStores sync.Map

// BlobStoreForHome returns the blobs of the Coddy home. The console, serve
// and the scheduler are separate processes, and a handle is good in the one
// that created it.
func BlobStoreForHome(home string) *BlobStore {
	if stored, ok := blobStores.Load(home); ok {
		return stored.(*BlobStore)
	}
	store := &BlobStore{home: home, blobs: map[string]*Blob{}, tickets: map[string]blobTicket{}}
	actual, _ := blobStores.LoadOrStore(home, store)
	return actual.(*BlobStore)
}

// Create opens an empty blob for owner that its guest fills by handle.
func (s *BlobStore) Create(owner, name, mime string) (*Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	if err := s.roomForNewLocked(owner, 0); err != nil {
		return nil, err
	}
	dir := s.dir(owner)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 8; attempt++ {
		random, err := randomHex(16)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, blobHandlePrefix+random)
		// Closed at once: a blob holds no file open between its calls, so
		// nothing of it stands in the way of the disk it lies on.
		file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		_ = file.Close()
		blob := &Blob{
			Owner: owner, Handle: blobHandlePrefix + random, Name: blobName(name), MIME: blobMIME(mime),
			store: s, path: path, touched: time.Now(),
		}
		s.blobs[blob.Handle] = blob
		return blob, nil
	}
	return nil, errors.New("cannot allocate a blob handle")
}

// Attach makes a file of the host available to owner by handle. The file is
// not copied, and it stays where it is when the handle is released.
func (s *BlobStore) Attach(owner, path, name, mime string) (*Blob, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("a blob must be a regular file")
	}
	if info.Size() > maxBlobBytes {
		return nil, errBlobTooLarge
	}
	random, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	if err := s.roomForNewLocked(owner, info.Size()); err != nil {
		return nil, err
	}
	blob := &Blob{
		Owner: owner, Handle: blobHandlePrefix + random, Name: blobName(name), MIME: blobMIME(mime),
		Attached: true, source: info, store: s, path: path, size: info.Size(), touched: time.Now(),
	}
	s.blobs[blob.Handle] = blob
	return blob, nil
}

// Lookup returns the blob owner holds under handle. Another extension's
// handle is as good as none.
func (s *BlobStore) Lookup(owner, handle string) (*Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	blob := s.blobs[handle]
	if blob == nil || blob.Owner != owner || blob.released {
		return nil, &HostCallError{Code: "not_found", Message: "unknown blob handle"}
	}
	now := time.Now()
	blob.touched = now
	// The file's time is the handle's age for every process of the home: the
	// sweep deletes by it, and a blob another process still uses must not
	// look abandoned.
	if !blob.Attached {
		_ = os.Chtimes(blob.path, now, now)
	}
	return blob, nil
}

type blobTicket struct {
	owner     string
	path      string
	size      int64
	expiresAt time.Time
}

// PublishedBlob is a short-lived public read capability. Path is relative to
// the Coddy HTTP origin; the extension supplies the public origin itself.
type PublishedBlob struct {
	Path      string    `json:"path"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Publish creates a short-lived public read capability for a blob.
func (s *BlobStore) Publish(owner, handle string, ttl time.Duration) (PublishedBlob, error) {
	if ttl <= 0 || ttl > time.Hour {
		return PublishedBlob{}, errors.New("publication must last between 0 and 60 minutes")
	}
	token, err := randomHex(32)
	if err != nil {
		return PublishedBlob{}, err
	}
	expires := time.Now().Add(ttl)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.pruneTicketsLocked(now)
	blob := s.blobs[handle]
	if blob == nil || blob.Owner != owner || blob.released {
		return PublishedBlob{}, &HostCallError{Code: "not_found", Message: "unknown blob handle"}
	}
	tickets := 0
	for _, ticket := range s.tickets {
		if ticket.owner == owner {
			tickets++
		}
	}
	if tickets >= maxBlobCount {
		return PublishedBlob{}, &HostCallError{Code: "too_large", Message: "the extension holds too many blob publications"}
	}
	// The publication serves an immutable snapshot, never the live file: a
	// write into the blob after this point must not mutate what the public
	// already reads, and the release of the blob or the deletion of an
	// attached file must not take the publication down. Writes hold this
	// same lock per chunk, so the copy under it is one consistent moment of
	// the blob. The size is measured now, not at create or attach: a file
	// the host grew since counts as it is.
	dir := s.dir(owner)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return PublishedBlob{}, err
	}
	snapshot := filepath.Join(dir, blobHandlePrefix+"pub"+token)
	copied, err := blob.copySnapshot(snapshot)
	if err != nil {
		return PublishedBlob{}, err
	}
	if err := s.roomLocked(owner, copied); err != nil {
		_ = os.Remove(snapshot)
		return PublishedBlob{}, err
	}
	blob.touched = now
	if !blob.Attached {
		_ = os.Chtimes(blob.path, now, now)
	}
	s.tickets[token] = blobTicket{owner: owner, path: snapshot, size: copied, expiresAt: expires}
	return PublishedBlob{Path: "/coddy/extensions/" + owner + "/blobs/" + token, ExpiresAt: expires}, nil
}

func (b *Blob) copySnapshot(destination string) (int64, error) {
	from, err := b.Reader()
	if err != nil {
		return 0, err
	}
	defer func() { _ = from.Close() }()
	to, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	copied, copyErr := io.Copy(to, io.LimitReader(from, maxBlobBytes+1))
	if copied > maxBlobBytes {
		copyErr = errBlobTooLarge
	}
	closeErr := to.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(destination)
		return 0, errors.Join(copyErr, closeErr)
	}
	return copied, nil
}

// Ticket resolves a publication token and expires it when its time is over.
func (s *BlobStore) Ticket(token string) (owner, path string, expiresAt time.Time, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ticket, ok := s.tickets[token]
	if !ok {
		return "", "", time.Time{}, &HostCallError{Code: "not_found", Message: "unknown or expired blob publication"}
	}
	if time.Now().After(ticket.expiresAt) {
		delete(s.tickets, token)
		_ = os.Remove(ticket.path)
		return "", "", time.Time{}, &HostCallError{Code: "not_found", Message: "unknown or expired blob publication"}
	}
	return ticket.owner, ticket.path, ticket.expiresAt, nil
}

// pruneTicketsLocked drops the tickets whose time is over and deletes their
// snapshots. A snapshot is the store's own copy, so it never outlives the
// publication it was taken for.
func (s *BlobStore) pruneTicketsLocked(now time.Time) {
	for token, ticket := range s.tickets {
		if !now.Before(ticket.expiresAt) {
			delete(s.tickets, token)
			_ = os.Remove(ticket.path)
		}
	}
}

// Size is how many bytes the blob holds.
func (b *Blob) Size() int64 {
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	return b.size
}

// Reader opens the blob for reading from its start.
func (b *Blob) Reader() (*os.File, error) {
	info, err := os.Lstat(b.path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (b.Attached && !os.SameFile(info, b.source)) {
		return nil, errors.New("blob source changed")
	}
	if info.Size() > maxBlobBytes {
		return nil, errBlobTooLarge
	}
	file, err := os.Open(b.path)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = file.Close()
		return nil, errors.Join(err, errors.New("blob source changed while opening"))
	}
	return file, nil
}

// WriteAt writes into a blob the guest created, at offset. The blob grows to
// the end of what was written.
func (b *Blob) WriteAt(data []byte, offset int64) (int64, error) {
	written, err := b.write(data, offset, 0)
	return int64(written), err
}

// CopyFrom appends what r holds to a blob the guest created, up to limit
// bytes. Over the limit the copy stops with errBlobTooLarge.
func (b *Blob) CopyFrom(r io.Reader, limit int64) (int64, error) {
	file, err := b.openWrite()
	if err != nil {
		return 0, err
	}
	copied, copyErr := io.Copy(&blobWriter{blob: b, limit: limit, file: file}, r)
	return copied, errors.Join(copyErr, file.Close())
}

// write puts data at offset of a blob the guest created.
func (b *Blob) write(data []byte, offset, limit int64) (int, error) {
	file, err := b.openWrite()
	if err != nil {
		return 0, err
	}
	written, writeErr := b.writeChunk(file, data, offset, limit)
	return written, errors.Join(writeErr, file.Close())
}

// openWrite is the file of a blob that has not been released. The caps are
// checked per write, before anything is written, so a refused write costs
// nothing.
func (b *Blob) openWrite() (*os.File, error) {
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	if b.Attached || b.released || b.store.blobs[b.Handle] != b {
		return nil, errBlobReadOnly
	}
	return os.OpenFile(b.path, os.O_WRONLY, 0o600)
}

// writeChunk writes one piece at offset. limit is the most the blob may hold
// after this piece; zero leaves the blob's own cap as the only one.
func (b *Blob) writeChunk(file *os.File, data []byte, offset, limit int64) (int, error) {
	s := b.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if offset < 0 {
		return 0, &HostCallError{Code: "invalid_request", Message: "offset must not be negative"}
	}
	if b.Attached || b.released || s.blobs[b.Handle] != b {
		return 0, errBlobReadOnly
	}
	if offset > maxBlobBytes || int64(len(data)) > maxBlobBytes-offset || limit > 0 && (offset > limit || int64(len(data)) > limit-offset) {
		return 0, errBlobTooLarge
	}
	end := offset + int64(len(data))
	if end > b.size {
		if err := s.roomLocked(b.Owner, end-b.size); err != nil {
			return 0, err
		}
	}
	written, writeErr := file.WriteAt(data, offset)
	if written > 0 {
		if end := offset + int64(written); end > b.size {
			b.size = end
		}
	}
	b.touched = time.Now()
	return written, writeErr
}

// Release drops the handle. A blob the guest created is deleted; one the host
// attached is only forgotten.
func (b *Blob) Release() error {
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	return b.releaseLocked()
}

func (b *Blob) releaseLocked() error {
	s := b.store
	if s.blobs[b.Handle] != b {
		return nil
	}
	delete(s.blobs, b.Handle)
	b.released = true
	if b.Attached {
		return nil
	}
	// Publications serve their own snapshots, so nothing here outlives the
	// handle: the file goes away with it.
	err := os.Remove(b.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// blobWriter appends to the open file of a blob, counting against limit.
type blobWriter struct {
	blob   *Blob
	limit  int64
	file   *os.File
	offset int64
}

func (w *blobWriter) Write(data []byte) (int, error) {
	written, err := w.blob.writeChunk(w.file, data, w.offset, w.limit)
	w.offset += int64(written)
	return written, err
}

func (s *BlobStore) roomForNewLocked(owner string, size int64) error {
	count := 0
	for _, blob := range s.blobs {
		if blob.Owner == owner {
			count++
		}
	}
	if count >= maxBlobCount {
		return &HostCallError{Code: "too_large", Message: "the extension holds too many blobs at once"}
	}
	return s.roomLocked(owner, size)
}

// roomLocked reports whether owner may grow its blobs by more bytes. The
// snapshots of its live publications count too: they are copies on the same
// disk the extension asked for.
func (s *BlobStore) roomLocked(owner string, more int64) error {
	total := more
	for _, blob := range s.blobs {
		if blob.Owner == owner {
			total += blob.size
		}
	}
	for _, ticket := range s.tickets {
		if ticket.owner == owner {
			total += ticket.size
		}
	}
	if total > maxBlobTotal {
		return &HostCallError{Code: "too_large", Message: "the extension's blobs would exceed their total limit"}
	}
	return nil
}

func (s *BlobStore) dir(owner string) string {
	return filepath.Join(s.home, "extension-data", owner, "blobs")
}

// sweepLocked releases blobs no call touched for blobTTL and deletes files
// that old in the blobs directories. Such a file is one a process left when
// it died with blobs open; a blob another process of the home still uses has
// a fresh time, because a lookup moves it.
func (s *BlobStore) sweepLocked() {
	if !s.swept.IsZero() && time.Since(s.swept) < time.Minute {
		return
	}
	now := time.Now()
	s.swept = now
	s.pruneTicketsLocked(now)
	for _, blob := range s.blobs {
		if now.Sub(blob.touched) > blobTTL {
			_ = blob.releaseLocked()
		}
	}
	data := filepath.Join(s.home, "extension-data")
	owners, err := os.ReadDir(data)
	if err != nil {
		return
	}
	for _, owner := range owners {
		if !owner.IsDir() {
			continue
		}
		dir := filepath.Join(data, owner.Name(), "blobs")
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, file := range files {
			info, err := file.Info()
			if err != nil || !info.Mode().IsRegular() || !strings.HasPrefix(file.Name(), blobHandlePrefix) {
				continue
			}
			if now.Sub(info.ModTime()) > blobTTL {
				_ = os.Remove(filepath.Join(dir, file.Name()))
			}
		}
	}
}

func randomHex(count int) (string, error) {
	raw := make([]byte, count)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// blobName keeps what a name is for, the last element, and drops what would
// not belong in a file name: the host saves an incoming attachment under it.
func blobName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == ".." || name == string(filepath.Separator) {
		return "file"
	}
	var clean strings.Builder
	for _, char := range name {
		if char < 0x20 || char == 0x7f {
			continue
		}
		if strings.ContainsRune(`<>:"/\\|?*`, char) {
			char = '_'
		}
		size := utf8.RuneLen(char)
		if clean.Len()+size > 200 {
			break
		}
		clean.WriteRune(char)
	}
	result := strings.TrimRight(clean.String(), " .")
	if result == "" {
		return "file"
	}
	base := strings.ToUpper(strings.SplitN(result, ".", 2)[0])
	reserved := base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" ||
		len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9'
	if reserved {
		result = "_" + result
	}
	return result
}

// blobMIME keeps a plain type/subtype, drops the parameters and replaces
// anything else.
func blobMIME(mime string) string {
	mime, _, _ = strings.Cut(mime, ";")
	mime = strings.ToLower(strings.TrimSpace(mime))
	if mime == "" || len(mime) > 128 || strings.Count(mime, "/") != 1 {
		return "application/octet-stream"
	}
	for i := 0; i < len(mime); i++ {
		if char := mime[i]; char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || strings.ContainsRune("./+-_", rune(char)) {
			continue
		}
		return "application/octet-stream"
	}
	return mime
}
