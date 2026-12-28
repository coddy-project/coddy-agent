package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// MessagesFileName is the transcript file inside a session bundle; hooks
// receive its path as transcript_path.
const MessagesFileName = "messages.json"

const (
	sessionMetaFile      = "session.json"
	messagesFile         = MessagesFileName
	uiLogFile            = "ui_log.json"
	permissionGrantsFile = "permission_grants.json"
	sessionWriteLockFile = ".coddy-session.lock"
	todosDirName         = "todos"
	todosArchiveName     = "archive"
	activeTodoFile       = "active.md"
	toolCallsDirName     = "tool_calls"
	sessionFileLayout    = 1
	messagesLayout       = 1
	uiLogLayout          = 1
	permissionGrantsVer  = 1
)

// FileStore persists session state under Root/<sessionId>/. A session spawned
// by another one lives inside its parent's bundle instead, under
// ChildSessionsDirName; SessionPath is what resolves either shape.
//
// Always use *FileStore, never a copy: the embedded mutex must not be copied.
type FileStore struct {
	Root string

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex

	msgCacheMu sync.Mutex
	msgCache   map[string]*persistedMessages

	listMetaMu    sync.Mutex
	listMetaCache map[string]cachedListMeta
	searchCache   transcriptSearchCache

	// childMu guards the index of nested bundles: the id of every session
	// found inside another one, mapped to the directory it lives in.
	// childScanned is when the sessions root was last walked to fill it, and
	// childScanMu admits one walker at a time.
	childMu      sync.RWMutex
	childDirs    map[string]string
	childScanned time.Time
	childScanMu  sync.Mutex
}

// cachedListMeta is the last valid session.json decoded for one bundle. Both
// size and modification time must still match before it can answer a listing.
type cachedListMeta struct {
	size    int64
	modTime time.Time
	meta    SessionMeta
}

// A full cache is cleared rather than growing without bound or adding an LRU
// bookkeeping pass to every request. The usual history is far below this cap.
const maxCachedListMetaEntries = 1024

// persistedMessages remembers what was last written to one messages.json. A
// save compares the state's message revisions against it to tell "nothing
// moved" from "the tail grew", which is what keeps the cost of persisting a
// session proportional to the change rather than to the whole conversation.
type persistedMessages struct {
	// owner is the State this was written from: revisions start at zero in
	// every State, so without it a reopened session could reach a revision its
	// predecessor already wrote and be mistaken for unchanged.
	owner   uint64
	rev     uint64
	editRev uint64
	count   int
	bytes   []byte

	// size and modTime are what the file looked like once written. They are
	// checked before a save decides it need not write: another process over
	// the same bundle replaces the file without this store hearing about it,
	// and existence alone would not notice.
	size    int64
	modTime time.Time
}

// matchesFile reports whether path still holds what this entry recorded.
func (p *persistedMessages) matchesFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	return st.Size() == p.size && st.ModTime().Equal(p.modTime)
}

func (f *FileStore) cachedMessages(path string) *persistedMessages {
	f.msgCacheMu.Lock()
	defer f.msgCacheMu.Unlock()
	return f.msgCache[path]
}

func (f *FileStore) rememberMessages(path string, p *persistedMessages) {
	f.msgCacheMu.Lock()
	defer f.msgCacheMu.Unlock()
	if f.msgCache == nil {
		f.msgCache = make(map[string]*persistedMessages)
	}
	f.msgCache[path] = p
}

// messagesFileTail is how an encoded history with at least one message ends.
// Splicing replaces it with the new entries and puts it back.
const messagesFileTail = "\n  ]\n}\n"

// encodeMessagesFile renders messages.json. When the previous content is known
// and the history only grew at the end, the new entries are appended to those
// bytes instead of encoding every earlier message again. The result is
// byte-for-byte what encoding the whole history would have produced, which
// TestPersistedHistoryMatchesAFullEncoding holds it to.
//
// The second return value is how many messages had to be encoded: the whole
// history when it could not build on the previous content, and only the new
// tail when it could. Nothing in the store reads it, but it is what makes the
// difference between the two paths observable to a test - encoding a long
// history is slow rather than allocation-heavy, so the work cannot be measured
// any other way without timing.
func encodeMessagesFile(msgs []llm.Message, base *persistedMessages, rewriteID string) ([]byte, int, error) {
	if base != nil && base.count > 0 && len(msgs) > base.count {
		if out, ok := spliceMessages(base.bytes, msgs[base.count:]); ok {
			return out, len(msgs) - base.count, nil
		}
	}
	data, err := json.MarshalIndent(messagesFileData{Version: messagesLayout, RewriteID: rewriteID, Messages: msgs}, "", "  ")
	if err != nil {
		return nil, 0, err
	}
	return append(data, '\n'), len(msgs), nil
}

// spliceMessages appends added to an already encoded history. It reports false
// when prev is not shaped as expected, so the caller falls back to encoding the
// whole history rather than writing something malformed.
func spliceMessages(prev []byte, added []llm.Message) ([]byte, bool) {
	if !bytes.HasSuffix(prev, []byte(messagesFileTail)) {
		return nil, false
	}
	out := make([]byte, 0, len(prev)+len(added)*1024)
	out = append(out, prev[:len(prev)-len(messagesFileTail)]...)
	for i := range added {
		frag, err := json.MarshalIndent(bundleMessage{Message: added[i], Replay: added[i].ResponsesReplay}, "    ", "  ")
		if err != nil {
			return nil, false
		}
		out = append(out, ",\n    "...)
		out = append(out, frag...)
	}
	return append(out, messagesFileTail...), true
}

// pathMutex returns a per-path mutex, creating it on first use. Holding it
// across a read-modify-write cycle serializes concurrent writers to the same
// file, preventing lost updates and avoiding the atomic rename racing another
// open handle on the destination (which Windows rejects with "Access is
// denied" / "sharing violation").
func (f *FileStore) pathMutex(path string) *sync.Mutex {
	f.locksMu.Lock()
	defer f.locksMu.Unlock()
	if f.locks == nil {
		f.locks = make(map[string]*sync.Mutex)
	}
	m, ok := f.locks[path]
	if !ok {
		m = &sync.Mutex{}
		f.locks[path] = m
	}
	return m
}

// lockSessionBundle serializes all session metadata/history writers in this
// process and across processes. The lock file is separate from the files it
// protects because Save writes more than one file as one logical update.
func (f *FileStore) lockSessionBundle(dir string) (func(), error) {
	path := filepath.Join(dir, sessionWriteLockFile)
	mu := f.pathMutex(path)
	mu.Lock()
	unlockFile, err := platform.LockFile(path)
	if err != nil {
		mu.Unlock()
		return nil, err
	}
	return func() {
		unlockFile()
		mu.Unlock()
	}, nil
}

// SessionPath returns the directory for a session id: Root/<id> for a session
// somebody started themselves, and the nested bundle under its parent for one
// a spawn_agent call started.
//
// The id must already have passed ValidateFolderSessionID - every entry point
// that takes one from a client runs it (the HTTP routes, EnsureHTTPSession,
// session/load, session/new with a preferred id) - because the path is built
// by joining, and joining only cleans a traversal, it does not refuse one. A bundle in the sessions root wins over a nested
// one of the same name, which only a collision of two random ids could produce.
// An id nothing has stored yet resolves to the sessions root, which is where a
// fresh session belongs.
func (f *FileStore) SessionPath(sessionID string) string {
	return f.sessionPath(sessionID, false)
}

// sessionPath resolves an id; forceScan skips the rate limit on the walk that
// looks for a nested bundle, which the write path uses so a bundle another
// process wrote is never answered with a second, top-level path for one id.
func (f *FileStore) sessionPath(sessionID string, forceScan bool) string {
	if f == nil {
		return ""
	}
	if dir, ok := f.lookupChildDir(sessionID); ok {
		return dir
	}
	top := filepath.Join(f.Root, sessionID)
	if hasSnapshotCandidate(top) {
		return top
	}
	if dir, ok := f.resolveChildDir(sessionID, forceScan); ok {
		return dir
	}
	return top
}

// isBundleDir reports whether dir holds a session.json, which is what makes a
// directory a session bundle rather than an ordinary folder.
func isBundleDir(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, sessionMetaFile))
	return err == nil && !fi.IsDir()
}

// Keep damaged or incomplete bundles in the lookup rather than treating
// their ids as free for a new session.
func hasSnapshotCandidate(dir string) bool {
	return snapshotFileMayExist(filepath.Join(dir, sessionMetaFile)) || snapshotFileMayExist(filepath.Join(dir, messagesFile))
}

func snapshotFileMayExist(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

// HasPersistedSnapshot reports whether session.json exists for the id under Root.
func (f *FileStore) HasPersistedSnapshot(sessionID string) bool {
	if f == nil || f.Root == "" {
		return false
	}
	meta := filepath.Join(f.SessionPath(sessionID), sessionMetaFile)
	fi, err := os.Stat(meta)
	return err == nil && !fi.IsDir()
}

// ResolveSessionID returns the stored session whose folder id is idOrPrefix,
// or the single stored session whose id starts with it. Folders without a
// session.json are not sessions.
func (f *FileStore) ResolveSessionID(idOrPrefix string) (string, error) {
	q := strings.TrimSpace(idOrPrefix)
	if q == "" {
		return "", fmt.Errorf("session id is empty")
	}
	if f == nil || f.Root == "" {
		return "", fmt.Errorf("session store not available")
	}
	if err := ValidateFolderSessionID(q); err != nil {
		return "", err
	}
	if f.HasPersistedSnapshot(q) {
		return q, nil
	}
	de, err := os.ReadDir(f.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("session not found: %s", q)
		}
		return "", err
	}
	var matches []string
	for _, ent := range de {
		if !ent.IsDir() || !strings.HasPrefix(ent.Name(), q) || !f.HasPersistedSnapshot(ent.Name()) {
			continue
		}
		matches = append(matches, ent.Name())
	}
	// A session spawned by another one is stored inside its parent's bundle,
	// so the top-level scan never sees it. It is still a session an operator
	// can name, so the nested bundles join the match set.
	for id, dir := range f.scanChildDirs() {
		if !strings.HasPrefix(id, q) || !isBundleDir(dir) {
			continue
		}
		f.rememberChildDir(id, dir)
		matches = append(matches, id)
	}
	sort.Strings(matches)
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("session not found: %s", q)
	case 1:
		return matches[0], nil
	}
	shown := matches
	if len(shown) > 5 {
		shown = shown[:5]
	}
	return "", fmt.Errorf("session id prefix %q is ambiguous (%d matches: %s)", q, len(matches), strings.Join(shown, ", "))
}

// ActiveTodoPath is the markdown file for the current todo list.
func ActiveTodoPath(sessionDir string) string {
	return filepath.Join(sessionDir, todosDirName, activeTodoFile)
}

// AssetsPath is the per-session assets directory.
func AssetsPath(sessionDir string) string {
	return filepath.Join(sessionDir, "assets")
}

// AssetThumbnailsPath is the directory containing bounded PNG previews for
// image assets. Thumbnail files are UI-only and are not exposed to the agent.
func AssetThumbnailsPath(sessionDir string) string {
	return filepath.Join(AssetsPath(sessionDir), "thumbnails")
}

// AssetThumbnailPath returns the preview path corresponding to one saved asset.
func AssetThumbnailPath(sessionDir, assetName string) string {
	return ThumbnailPathInAssets(AssetsPath(sessionDir), assetName)
}

// ThumbnailPathInAssets is AssetThumbnailPath for a session's assets
// directory itself.
func ThumbnailPathInAssets(assetsDir, assetName string) string {
	return filepath.Join(assetsDir, "thumbnails", assetName+".png")
}

// EnsureLayout creates session.json (if missing), messages.json, assets/, todos/, todos/archive/.
func (f *FileStore) EnsureLayout(sessionID string) (dir string, err error) {
	return f.ensureLayout(sessionID, false)
}

func (f *FileStore) ensureLayout(sessionID string, fresh bool) (dir string, err error) {
	// A fresh walk, not the rate-limited one: this call is about to write a
	// bundle, and answering from a stale index would put a second bundle in
	// the sessions root for an id another process has already stored inside a
	// parent. It runs once per session, not once per request.
	dir = f.sessionPath(sessionID, true)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return dir, err
	}
	unlock, err := f.lockSessionBundle(dir)
	if err != nil {
		return dir, err
	}
	defer unlock()
	// A previous lookup may have missed a child another process just wrote.
	// Never initialize fresh state over the bundle the forced scan found.
	if fresh && hasSnapshotCandidate(dir) {
		return dir, fmt.Errorf("session %s already exists: %w", sessionID, os.ErrExist)
	}
	return dir, f.ensureLayoutAt(sessionID, dir)
}

// ensureLayoutAt builds a bundle at an explicit directory, which is what lets
// a session spawned by another one be created inside its parent's bundle.
func (f *FileStore) ensureLayoutAt(sessionID, dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, todosDirName, todosArchiveName), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(AssetsPath(dir), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(AssetThumbnailsPath(dir), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, toolCallsDirName), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "plans"), 0o755); err != nil {
		return err
	}
	metaPath := filepath.Join(dir, sessionMetaFile)
	if _, statErr := os.Stat(metaPath); os.IsNotExist(statErr) {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		m := SessionMeta{
			Version:   sessionFileLayout,
			ID:        sessionID,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if wErr := writeJSONAtomic(metaPath, m); wErr != nil {
			return wErr
		}
	}
	msgPath := filepath.Join(dir, messagesFile)
	if _, statErr := os.Stat(msgPath); os.IsNotExist(statErr) {
		wrap := messagesFileData{Version: messagesLayout, Messages: []llm.Message{}}
		if wErr := writeJSONAtomic(msgPath, wrap); wErr != nil {
			return wErr
		}
	}
	return nil
}

// SessionMeta is persisted in session.json.
type SessionMeta struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	CWD     string `json:"cwd"`
	Mode    string `json:"mode"`
	// AdditionalDirectories are the extra workspace roots the session carries
	// on top of CWD, in the order the client sent them.
	AdditionalDirectories []string         `json:"additionalDirectories,omitempty"`
	WorkspaceGroup        *workspace.Group `json:"workspaceGroup,omitempty"`
	// ACPSystemPrompt is the system-level block the client supplied when it
	// opened the session (ACP systemPrompt, append mode). It is kept with the
	// session, so a client that reopens it without resending the block keeps
	// the instructions it set; a request that sends a different block replaces
	// this one.
	ACPSystemPrompt     string           `json:"acpSystemPrompt,omitempty"`
	SelectedModelID     string           `json:"selectedModelId,omitempty"`
	SelectedReasoning   string           `json:"selectedReasoning,omitempty"`
	SelectedServiceTier string           `json:"selectedServiceTier,omitempty"`
	TurnServiceTier     *TurnServiceTier `json:"turnServiceTier,omitempty"`
	WorkspaceTab        *WorkspaceTab    `json:"workspaceTab,omitempty"`
	SelectedToolset     string           `json:"selectedToolset,omitempty"`
	AgentMemory         string           `json:"agentMemory,omitempty"`
	// HookContext is what SessionStart hooks handed to the session.
	HookContext string     `json:"hookContext,omitempty"`
	Goal        *GoalState `json:"goal,omitempty"`
	Title       string     `json:"title,omitempty"`
	TitlePinned string     `json:"titlePinned,omitempty"`
	// TitlePinnedGenerated marks a scheduler session title that follows its job ID.
	TitlePinnedGenerated bool `json:"titlePinnedGenerated,omitempty"`
	// Tags are the flat labels the listing filters and groups by, normalized
	// by NormalizeTags before they reach this struct.
	Tags []string `json:"tags,omitempty"`
	// Archived takes a session out of the working list without taking it off
	// disk; ArchivedAt records when that happened.
	Archived   bool   `json:"archived,omitempty"`
	ArchivedAt string `json:"archivedAt,omitempty"`
	// Origin names the surface that started the session: empty for one a
	// person opened on this host, "gateway:<messenger>" for a conversation a
	// messenger gateway is holding, "print" (PrintOrigin) for a run of
	// one-shot print mode, which the listings leave out unless asked.
	Origin string `json:"origin,omitempty"`
	// HTTPWakeProfile is rendered only by the HTTP wake host.
	HTTPWakeProfile HTTPWakeProfile `json:"httpWakeProfile,omitzero"`
	// Pinned keeps a session at the top of every listing; PinnedAt records when.
	Pinned     bool   `json:"pinned,omitempty"`
	PinnedAt   string `json:"pinnedAt,omitempty"`
	PinnedRank int    `json:"pinnedRank,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	// CreatedAt is stamped when the bundle directory is first written and never
	// moves again. A bundle stored before this field existed carries none: the
	// moment it was started is not recoverable, so it stays empty rather than
	// being invented from a later write.
	CreatedAt string `json:"createdAt,omitempty"`
	// MessageCount and the file identity beside it let a History listing use the
	// transcript size without opening it. Nil values mean a bundle written by an
	// older build (or an interrupted write), so callers must treat the count as
	// unknown until they inspect messages.json.
	MessageCount    *int   `json:"messageCount,omitempty"`
	MessagesSize    *int64 `json:"messagesSize,omitempty"`
	MessagesModTime *int64 `json:"messagesModTime,omitempty"`
	// SchedulerRun marks the session of a scheduler job: the parent every run
	// of that job is a child of, hidden from the working list and never
	// prompted. SchedulerJobID names the job; on a run bundle (a child, see
	// below) it names the job the run belongs to, with SchedulerTrigger
	// ("cron" or "manual") and SchedulerFireSlot (the committed UTC minute of
	// a cron fire, RFC3339) saying how the run started.
	SchedulerRun   bool   `json:"schedulerRun,omitempty"`
	SchedulerJobID string `json:"schedulerJobId,omitempty"`
	// SchedulerJobWorkspace is the canonical workspace of a project job (its
	// file is <workspace>/.coddy/scheduler/<id>.md); empty for a user job.
	SchedulerJobWorkspace string `json:"schedulerJobWorkspace,omitempty"`
	SchedulerTrigger      string `json:"schedulerTrigger,omitempty"`
	SchedulerFireSlot     string `json:"schedulerFireSlot,omitempty"`
	// Subagent-run bundle: a child session spawned by another session's
	// spawn_agent call; omitted for normal chats. The pool task that represents
	// the run lives under ParentSessionID.
	SubagentRun     bool   `json:"subagentRun,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	SubagentName    string `json:"subagentName,omitempty"`
	SubagentTaskID  string `json:"subagentTaskId,omitempty"`
	SubagentDepth   int    `json:"subagentDepth,omitempty"`
	// Keep [] on disk; only a nil override is omitted in session.json.
	SubagentSkillsOverride []string `json:"subagentSkillsOverride,omitzero"`
	// ActivitySeq increments when an agent turn completes (multi-surface unread indicator).
	ActivitySeq uint64 `json:"activitySeq,omitempty"`
	// ReadActivitySeq tracks the last activity generation the user marked as read.
	ReadActivitySeq uint64 `json:"readActivitySeq,omitempty"`
	// LastErrorSeq records the activity generation of the latest real failure.
	LastErrorSeq uint64 `json:"lastErrorSeq,omitempty"`
	// PermissionMode records the mode a subagent child ran with, narrowed from
	// its parent's: part of the child's record, never read back. A key an
	// older version wrote for an ordinary session under this name is ignored
	// too: the session's own choice lives in SessionPermissionMode.
	PermissionMode string `json:"permissionMode,omitempty"`
	// SessionPermissionMode is the permission mode an ordinary session was
	// switched to (the selectors, /permissions, the permission dialog's
	// session switch), restored when the session is opened again, after a
	// restart too (#512). Empty takes the default of new sessions. Overrides
	// armed for the next turns only are never written.
	SessionPermissionMode string `json:"sessionPermissionMode,omitempty"`
}

// ExcludedFromComposerSessionList reports whether this session should not appear on default composer UI lists (GET /coddy/sessions).
func (m SessionMeta) ExcludedFromComposerSessionList(sessionFolderName string) bool {
	if m.SchedulerRun {
		return true
	}
	s := strings.TrimSpace(sessionFolderName)
	return strings.HasPrefix(s, "sched_")
}

// IsSubagentRun reports whether this bundle is a session spawned by another
// session. Nothing about the id says so - every session id is minted the same
// way - so the bundle's own metadata is the answer, written before the child
// ever runs.
func (m SessionMeta) IsSubagentRun() bool {
	return m.SubagentRun
}

type messagesFileData struct {
	Version   int           `json:"version"`
	RewriteID string        `json:"rewriteId,omitempty"`
	Messages  []llm.Message `json:"messages"`
}

// Replay metadata belongs to the local session bundle, not to the transcript
// JSON shared by extensions, exports, or other consumers of llm.Message.
type bundleMessage struct {
	llm.Message
	Replay *llm.ResponsesReplay `json:"responses_replay,omitempty"`
}

// json.Unmarshal normally accepts duplicate keys and keeps the last value.
// A second messages field must not silently replace the first transcript.
type bundleRows []bundleMessage

func (rows *bundleRows) UnmarshalJSON(data []byte) error {
	if *rows != nil {
		return errors.New("duplicate messages field")
	}
	// An explicit null is a valid empty transcript, unlike an absent key.
	if bytes.Equal(data, []byte("null")) {
		*rows = bundleRows{}
		return nil
	}
	return json.Unmarshal(data, (*[]bundleMessage)(rows))
}

type bundleMessages struct {
	Version   int        `json:"version"`
	RewriteID string     `json:"rewriteId,omitempty"`
	Messages  bundleRows `json:"messages"`
}

func (m messagesFileData) MarshalJSON() ([]byte, error) {
	var rows []bundleMessage
	if m.Messages != nil {
		rows = make([]bundleMessage, len(m.Messages))
		for i, row := range m.Messages {
			rows[i] = bundleMessage{Message: row, Replay: row.ResponsesReplay}
		}
	}
	return json.Marshal(bundleMessages{Version: m.Version, RewriteID: m.RewriteID, Messages: rows})
}

func (m *messagesFileData) UnmarshalJSON(data []byte) error {
	var wire bundleMessages
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Messages == nil {
		return errors.New("missing messages field")
	}
	m.Version, m.RewriteID = wire.Version, wire.RewriteID
	m.Messages = make([]llm.Message, len(wire.Messages))
	for i, row := range wire.Messages {
		m.Messages[i] = row.Message
		m.Messages[i].ResponsesReplay = row.Replay
	}
	return nil
}

type uiLogFileData struct {
	Version int          `json:"version"`
	Entries []UILogEntry `json:"entries"`
}

type permissionGrantsFileData struct {
	Version  int      `json:"version"`
	Commands []string `json:"commands,omitempty"`
	Writes   []string `json:"writes,omitempty"`
	HTTP     []string `json:"http,omitempty"`
}

// LoadedSnapshot is session data read from disk (before MCP and skills are attached).
type LoadedSnapshot struct {
	Dir                 string
	Meta                SessionMeta
	Messages            []llm.Message
	HistoryRewriteID    string
	UILog               []UILogEntry
	Plan                []acp.PlanEntry
	PermissionCommands  []string
	PermissionWriteKeys []string
	PermissionHTTPKeys  []string
}

// messageCountMatches reports whether metadata describes the current
// messages.json. Size and mtime are recorded only after the transcript reaches
// disk, so any mismatch is deliberately unknown rather than an estimate.
func (m SessionMeta) messageCountMatches(path string) (int, bool) {
	if m.MessageCount == nil || m.MessagesSize == nil || m.MessagesModTime == nil {
		return 0, false
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != *m.MessagesSize || info.ModTime().UnixNano() != *m.MessagesModTime {
		return 0, false
	}
	return *m.MessageCount, true
}

// setMessageCountMetadata records a count only when the transcript that owns
// it can be identified on disk. The zero value is intentionally unknown.
func (m *SessionMeta) setMessageCountMetadata(path string, count int) {
	info, err := os.Stat(path)
	if err != nil {
		m.MessageCount = nil
		m.MessagesSize = nil
		m.MessagesModTime = nil
		return
	}
	size, modTime := info.Size(), info.ModTime().UnixNano()
	m.MessageCount = &count
	m.MessagesSize = &size
	m.MessagesModTime = &modTime
}

// ReadSnapshot loads session.json, messages.json, and todos/active.md if present.
func (f *FileStore) ReadSnapshot(sessionID string) (*LoadedSnapshot, error) {
	return f.readSnapshotAt(f.SessionPath(sessionID), sessionID)
}

var errSnapshotFileMissing = errors.New("session snapshot file missing")

// SnapshotReadError identifies a storage failure without exposing file paths
// or JSON contents in its diagnostic.
type SnapshotReadError struct {
	file, operation string
	cause           error
}

func (e *SnapshotReadError) Error() string { return e.file + ": " + e.operation + " failed" }
func (e *SnapshotReadError) Unwrap() error { return e.cause }

func readSnapshotJSON(path string, dst any) error {
	b, err := readFileWithRetry(path)
	if err != nil {
		// A dangling link is an unreadable file, not an absent one.
		if errors.Is(err, os.ErrNotExist) && !snapshotFileMayExist(path) {
			return errSnapshotFileMissing
		}
		return &SnapshotReadError{file: filepath.Base(path), operation: "read", cause: err}
	}
	if history, ok := dst.(*messagesFileData); ok {
		// This decoder calls json.Unmarshal itself. Avoid an extra validation
		// pass over the entire transcript before entering it.
		err = history.UnmarshalJSON(b)
	} else if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		err = errors.New("expected a JSON object")
	} else {
		err = json.Unmarshal(b, dst)
	}
	if err != nil {
		return &SnapshotReadError{file: filepath.Base(path), operation: "decode", cause: err}
	}
	return nil
}

// ReadMeta reads a bundle's session.json alone, for a caller that wants what
// the session is - a child's parent and origin, a job's marker - without
// paying for its transcript. The layout rule ReadSnapshot applies to a nested
// bundle applies here too.
func (f *FileStore) ReadMeta(sessionID string) (SessionMeta, error) {
	dir := f.SessionPath(sessionID)
	metaBytes, err := readFileWithRetry(filepath.Join(dir, sessionMetaFile))
	if err != nil {
		if os.IsNotExist(err) {
			return SessionMeta{}, fmt.Errorf("session not found on disk: %s", sessionID)
		}
		return SessionMeta{}, err
	}
	var meta SessionMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return SessionMeta{}, fmt.Errorf("session.json: %w", err)
	}
	if parent, ok := f.childBundleParent(dir); ok {
		meta.SubagentRun = true
		if strings.TrimSpace(meta.ParentSessionID) == "" {
			meta.ParentSessionID = parent
		}
	}
	return meta, nil
}

// readSnapshotAt reads a bundle from an explicit directory, which is how a
// listing walk reads nested bundles it already has the path of.
//
// Where the bundle sits is the second line of defence next to its metadata: a
// bundle inside another session's ChildSessionsDirName is a spawned run even
// when its session.json does not say so yet, because only a spawn writes one
// there. Without that, a bundle whose first save never landed - the process
// died between the layout and the save - would read back as an ordinary,
// writable session hidden inside its parent.
func (f *FileStore) readSnapshotAt(dir, sessionID string) (*LoadedSnapshot, error) {
	var meta SessionMeta
	if err := readSnapshotJSON(filepath.Join(dir, sessionMetaFile), &meta); err != nil {
		if errors.Is(err, errSnapshotFileMissing) {
			if snapshotFileMayExist(filepath.Join(dir, messagesFile)) {
				return nil, &SnapshotReadError{file: sessionMetaFile, operation: "read", cause: os.ErrNotExist}
			}
			return nil, fmt.Errorf("session not found on disk: %s: %w", sessionID, err)
		}
		return nil, err
	}
	var history messagesFileData
	if err := readSnapshotJSON(filepath.Join(dir, messagesFile), &history); err != nil && !errors.Is(err, errSnapshotFileMissing) {
		return nil, err
	}

	uiEntries := readUILog(dir)

	var plan []acp.PlanEntry
	activePath := ActiveTodoPath(dir)
	if b, readErr := os.ReadFile(activePath); readErr == nil && strings.TrimSpace(string(b)) != "" {
		plan = todo.ParsePlanMarkdown(string(b))
	}

	var permCmds, permWrites, permHTTP []string
	pgPath := filepath.Join(dir, permissionGrantsFile)
	if b, readErr := os.ReadFile(pgPath); readErr == nil {
		var pg permissionGrantsFileData
		if jsonErr := json.Unmarshal(b, &pg); jsonErr == nil {
			permCmds = append(permCmds, pg.Commands...)
			permWrites = append(permWrites, pg.Writes...)
			permHTTP = append(permHTTP, pg.HTTP...)
		}
	}

	if parent, ok := f.childBundleParent(dir); ok {
		meta.SubagentRun = true
		if strings.TrimSpace(meta.ParentSessionID) == "" {
			meta.ParentSessionID = parent
		}
	}

	return &LoadedSnapshot{
		Dir:                 dir,
		Meta:                meta,
		Messages:            history.Messages,
		HistoryRewriteID:    history.RewriteID,
		UILog:               uiEntries,
		Plan:                plan,
		PermissionCommands:  permCmds,
		PermissionWriteKeys: permWrites,
		PermissionHTTPKeys:  permHTTP,
	}, nil
}

// ReadDiskActivity returns activity counters from session.json only.
func (f *FileStore) ReadDiskActivity(sessionID string) (activitySeq, readActivitySeq, lastErrorSeq uint64, err error) {
	if f == nil || f.Root == "" {
		return 0, 0, 0, nil
	}
	metaPath := filepath.Join(f.SessionPath(sessionID), sessionMetaFile)
	b, err := os.ReadFile(metaPath)
	if err != nil {
		return 0, 0, 0, err
	}
	var meta SessionMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return 0, 0, 0, err
	}
	return meta.ActivitySeq, meta.ReadActivitySeq, meta.LastErrorSeq, nil
}

// mergeActivityMeta keeps the newest activity generation and read cursor when
// a stale State saves after another writer. lastErrorSeq belongs to the state
// with the newest activity generation; equal generations retain a non-zero
// error marker rather than allowing a stale success snapshot to clear it.
func mergeActivityMeta(meta *SessionMeta, activitySeq, readActivitySeq, lastErrorSeq uint64) {
	if meta.ActivitySeq > activitySeq {
		activitySeq = meta.ActivitySeq
		lastErrorSeq = meta.LastErrorSeq
	} else if meta.ActivitySeq == activitySeq && meta.LastErrorSeq > lastErrorSeq {
		lastErrorSeq = meta.LastErrorSeq
	}
	if meta.ReadActivitySeq > readActivitySeq {
		readActivitySeq = meta.ReadActivitySeq
	}
	if readActivitySeq > activitySeq {
		readActivitySeq = activitySeq
	}
	meta.ActivitySeq = activitySeq
	meta.ReadActivitySeq = readActivitySeq
	meta.LastErrorSeq = lastErrorSeq
}

// MarkSessionActivityRead advances the persisted read cursor to the current
// activity generation. An optional live state lets the HTTP path merge a turn
// that finished in memory after the disk snapshot was read, rather than
// returning or persisting that older snapshot.
func (f *FileStore) MarkSessionActivityRead(sessionID string, live ...*State) (activitySeq, readActivitySeq, lastErrorSeq uint64, err error) {
	if f == nil || f.Root == "" {
		return 0, 0, 0, nil
	}
	dir := f.SessionPath(sessionID)
	path := filepath.Join(dir, sessionMetaFile)
	unlock, err := f.lockSessionBundle(dir)
	if err != nil {
		return 0, 0, 0, err
	}
	defer unlock()

	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, 0, err
	}
	var meta SessionMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return 0, 0, 0, fmt.Errorf("session.json: %w", err)
	}
	if len(live) > 0 && live[0] != nil {
		mergeActivityMeta(
			&meta,
			live[0].GetActivitySeq(),
			live[0].GetReadActivitySeq(),
			live[0].GetLastErrorSeq(),
		)
	}
	meta.ReadActivitySeq = meta.ActivitySeq
	if err := writeJSONAtomic(path, meta); err != nil {
		return 0, 0, 0, err
	}
	return meta.ActivitySeq, meta.ReadActivitySeq, meta.LastErrorSeq, nil
}

// SessionListEntry describes one row for CLI or session/list (subset of ACP SessionInfo).
type SessionListEntry struct {
	WorkspaceTab       string
	SessionID          string
	CWD                string
	Title              string
	UpdatedAt          string
	WorkspaceGroupName string
	WorkspaceGroupID   string
	// AdditionalDirectories are the extra workspace roots the bundle records,
	// in their stored order. Empty when it records none.
	AdditionalDirectories []string
	// CreatedAt is empty for a bundle stored before the field existed.
	CreatedAt string
	// Model is the session's own backend override (session.json
	// selectedModelId); empty when the session ran on the configured default.
	Model string
	// Tags are the session's labels, already normalized on the way to disk.
	Tags []string
	// Archived marks a session the operator put aside; ArchivedAt says when.
	Archived   bool
	ArchivedAt string
	// Origin is the surface that started the session (see SessionMeta.Origin).
	Origin string
	// WebUI records the last HTTP rendering profile for rows with no explicit origin.
	WebUI bool `json:"-"`
	// Pinned keeps the row at the top of every listing; PinnedAt says when.
	Pinned   bool
	PinnedAt string
	// PinnedRank is the place the operator dragged this pin to; 0 = never placed.
	PinnedRank int
	// MessageCount counts the persisted transcript rows of every role when
	// metadata identifies the current messages.json. Call EnrichMessageCounts
	// before a caller needs an exact count for a legacy or stale bundle.
	MessageCount int
	// SubagentRun marks a session another session spawned, and the three
	// fields below name the run. They come off the same snapshot the row was
	// built from, so a client that shows children pays no second read.
	SubagentRun     bool
	ParentSessionID string
	SubagentName    string
	SubagentTaskID  string

	// bundleDir and messageCountKnown stay private so callers retain the small,
	// stable list row while the store can enrich a page without rediscovering a
	// nested child bundle.
	bundleDir         string
	messageCountKnown bool
	// noMessage marks a conversation nobody wrote in, listed because the
	// listing asked for every bundle (ListOptions.IncludeEmpty).
	noMessage bool
}

// HoldsNoMessage reports whether the row is a conversation nobody wrote in: an
// ordinary session, not pinned, whose transcript is empty. Only a listing with
// ListOptions.IncludeEmpty returns such a row.
func (e SessionListEntry) HoldsNoMessage() bool {
	return e.noMessage
}

// ListOptions selects which persisted sessions ListSnapshotsWith returns.
type ListOptions struct {
	// CWD keeps only sessions saved with this working directory when non-empty.
	CWD string
	// IncludeSchedulerRuns adds the sessions of scheduler jobs (schedulerRun in
	// session.json), and the bundles the old scheduler wrote under sched_ ids.
	IncludeSchedulerRuns bool
	// Archived selects which side of the archive is listed. The zero value is
	// ArchiveExclude, so every caller written before the archive existed keeps
	// getting the working list.
	Archived ArchiveFilter
	// Tags keeps the sessions carrying any of these labels when non-empty.
	Tags []string
	// Origin selects sessions by the surface that started them; the zero value
	// is every surface.
	Origin OriginFilter
	// IncludeEmpty lists the conversations that hold no message as well: a
	// console started and closed without a prompt, an editor's thread nobody
	// wrote in, a chat whose first send never ran. A listing for a person
	// leaves them out (issue #357), so the zero value does; a caller that
	// acts on every bundle (a bulk delete) sets it. A pinned conversation is
	// listed either way, and so are the bundles of scheduler jobs, subagent
	// runs and print runs, which the options above decide on: a print run that
	// failed before its prompt is still a run a script may look at.
	IncludeEmpty bool
	// IncludePrintRuns adds the sessions one-shot print mode created (origin
	// "print"), and the children they spawned. The zero value leaves them out,
	// like scheduler runs and subagent children: they are a script's runs, not
	// conversations a person picks from a list. Origin OriginPrint lists them
	// without it.
	IncludePrintRuns bool
}

// admitsPrintRuns reports whether a listing with these options shows print runs.
func (o ListOptions) admitsPrintRuns() bool {
	return o.IncludePrintRuns || o.Origin == OriginPrint
}

// ListSnapshots scans Root for persisted sessions (requires session.json).
// When includeSchedulerRuns is false, sessions marked schedulerRun in session.json (or folder id prefix sched_) are omitted (default composer list).
// Subagent child sessions are always omitted.
// A non-empty cwdFilter keeps the sessions of that folder, matched with
// SameWorkspacePath rather than by the stored string.
func (f *FileStore) ListSnapshots(cwdFilter string, includeSchedulerRuns bool) ([]SessionListEntry, error) {
	return f.ListSnapshotsWith(ListOptions{CWD: cwdFilter, IncludeSchedulerRuns: includeSchedulerRuns})
}

// ListSnapshotsWith scans Root for persisted sessions matching opts.
func (f *FileStore) ListSnapshotsWith(opts ListOptions) ([]SessionListEntry, error) {
	// The filter names a folder, not a string: a session stored under one
	// spelling of a workspace (a symlink, a trailing separator, the case of a
	// Windows drive letter) is listed for any other spelling of it.
	cwdFilter := CanonicalWorkspacePath(opts.CWD)
	var out []SessionListEntry
	if f.Root == "" {
		return out, nil
	}
	de, err := os.ReadDir(f.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, ent := range de {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		dir := filepath.Join(f.Root, ent.Name())
		out, _ = f.appendBundleRow(out, dir, ent.Name(), cwdFilter, opts, false)
	}
	sort.Slice(out, func(i, j int) bool {
		ti, ei := time.Parse(time.RFC3339, out[i].UpdatedAt)
		tj, ej := time.Parse(time.RFC3339, out[j].UpdatedAt)
		if ei != nil || ej != nil {
			if out[i].UpdatedAt != out[j].UpdatedAt {
				return out[i].UpdatedAt > out[j].UpdatedAt
			}
			return out[i].SessionID < out[j].SessionID
		}
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out, nil
}

// appendBundleRow reads one bundle's metadata and adds its row when opts admit
// it. It deliberately does not open messages.json: default History needs no
// transcript fields, and archive filters must exclude a row before a large or
// damaged transcript can affect the scan. descend is false for a print run or
// a scheduler job session the options leave out, whose children stay out with
// it.
func (f *FileStore) appendBundleRow(out []SessionListEntry, dir, id, cwdFilter string, opts ListOptions, child bool) (_ []SessionListEntry, descend bool) {
	meta, err := f.readListMetaAt(dir, id)
	if err != nil {
		return out, true
	}
	if child {
		meta.SubagentRun = true
		if strings.TrimSpace(meta.ParentSessionID) == "" {
			meta.ParentSessionID = filepath.Base(filepath.Dir(filepath.Dir(dir)))
		}
	}
	if IsPrintOrigin(meta.Origin) && !opts.admitsPrintRuns() {
		return out, false
	}
	if recovered, ok := RecoverManagedWorktreeCWD(meta.CWD); ok {
		meta.CWD = recovered
	}
	// The runs of a scheduler job are child sessions inside its bundle: they
	// are the scheduler's work and stay out with the job session, so a
	// listing that admits subagents does not reach them either.
	if !opts.IncludeSchedulerRuns && meta.ExcludedFromComposerSessionList(id) {
		return out, false
	}
	if meta.IsSubagentRun() {
		return out, true
	}
	if cwdFilter != "" && !matchesWorkspace(cwdFilter, meta.CWD) {
		return out, true
	}
	if !opts.Archived.Keeps(meta.Archived) {
		return out, true
	}
	if !opts.Origin.Keeps(meta.Origin) {
		return out, true
	}
	messageCount, known := meta.messageCountMatches(filepath.Join(dir, messagesFile))
	noMessage := false
	if !meta.Pinned && !meta.ExcludedFromComposerSessionList(id) && !meta.IsSubagentRun() && !IsPrintOrigin(meta.Origin) {
		noMessage = known && messageCount == 0 || !known && transcriptHoldsNoMessage(dir)
	}
	if noMessage && !opts.IncludeEmpty {
		return out, true
	}
	row := SessionListEntry{
		SessionID:             meta.ID,
		CWD:                   meta.CWD,
		Title:                 meta.Title,
		UpdatedAt:             meta.UpdatedAt,
		AdditionalDirectories: meta.AdditionalDirectories,
		CreatedAt:             meta.CreatedAt,
		Model:                 meta.SelectedModelID,
		Tags:                  NormalizeTags(meta.Tags),
		Archived:              meta.Archived,
		ArchivedAt:            meta.ArchivedAt,
		Origin:                meta.Origin,
		WebUI:                 meta.HTTPWakeProfile.WebUI,
		Pinned:                meta.Pinned,
		PinnedAt:              meta.PinnedAt,
		PinnedRank:            meta.PinnedRank,
		MessageCount:          messageCount,
		SubagentRun:           meta.SubagentRun,
		ParentSessionID:       meta.ParentSessionID,
		SubagentName:          meta.SubagentName,
		SubagentTaskID:        meta.SubagentTaskID,
		bundleDir:             dir,
		messageCountKnown:     known,
		noMessage:             noMessage,
	}
	if meta.WorkspaceTab != nil {
		row.WorkspaceTab = meta.WorkspaceTab.Key
	}
	if meta.WorkspaceGroup != nil && len(meta.WorkspaceGroup.Folders) > 0 {
		row.WorkspaceGroupName = workspaceGroupName(meta.CWD, meta.WorkspaceGroup.Name)
		row.WorkspaceGroupID = meta.WorkspaceGroup.ID
		if row.WorkspaceGroupID == "" && row.WorkspaceGroupName != "" {
			row.WorkspaceGroupID = workspace.Identity(meta.CWD, row.WorkspaceGroupName)
		}
	}
	if !SessionMatchesAnyTag(row, opts.Tags) {
		return out, true
	}
	return append(out, row), true
}

// readListMetaAt reads the durable metadata necessary to list a bundle. A
// child directory is authoritative evidence that the row is a subagent run,
// matching ReadSnapshot's protection for a child whose first save was
// interrupted.
func (f *FileStore) readListMetaAt(dir, sessionID string) (SessionMeta, error) {
	path := filepath.Join(dir, sessionMetaFile)
	info, err := os.Stat(path)
	if err != nil {
		f.forgetListMeta(path)
		return SessionMeta{}, err
	}
	f.listMetaMu.Lock()
	cached, ok := f.listMetaCache[path]
	if ok && cached.size == info.Size() && cached.modTime.Equal(info.ModTime()) {
		f.listMetaMu.Unlock()
		return cached.meta, nil
	}
	f.listMetaMu.Unlock()

	b, err := readFileWithRetry(path)
	if err != nil {
		f.forgetListMeta(path)
		return SessionMeta{}, err
	}
	var meta SessionMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		f.forgetListMeta(path)
		return SessionMeta{}, fmt.Errorf("session.json: %w", err)
	}
	if parent, ok := f.childBundleParent(dir); ok {
		meta.SubagentRun = true
		if strings.TrimSpace(meta.ParentSessionID) == "" {
			meta.ParentSessionID = parent
		}
	}
	f.listMetaMu.Lock()
	if len(f.listMetaCache) >= maxCachedListMetaEntries {
		f.listMetaCache = make(map[string]cachedListMeta)
	} else if f.listMetaCache == nil {
		f.listMetaCache = make(map[string]cachedListMeta)
	}
	f.listMetaCache[path] = cachedListMeta{size: info.Size(), modTime: info.ModTime(), meta: meta}
	f.listMetaMu.Unlock()
	return meta, nil
}

func (f *FileStore) forgetListMeta(path string) {
	f.listMetaMu.Lock()
	delete(f.listMetaCache, path)
	f.listMetaMu.Unlock()
}

// EnrichMessageCounts decodes transcripts only for rows whose persisted count
// metadata is absent or no longer identifies messages.json. It is intended for
// count-dependent requests after filtering and paging, not default History.
func (f *FileStore) EnrichMessageCounts(rows []SessionListEntry) {
	for i := range rows {
		if rows[i].messageCountKnown {
			continue
		}
		dir := rows[i].bundleDir
		if dir == "" {
			dir = f.SessionPath(rows[i].SessionID)
		}
		rows[i].MessageCount = f.messageCountAt(dir)
		rows[i].messageCountKnown = true
	}
}

// emptyTranscriptMaxBytes is the size up to which a transcript is read to tell
// whether it holds a message: an empty one is a few dozen bytes, and anything
// larger holds at least one.
const emptyTranscriptMaxBytes = 256

// transcriptHoldsNoMessage answers, for a bundle whose recorded count does not
// name its transcript (an older build wrote it), whether the transcript is
// empty, without decoding one that holds a conversation: only a file small
// enough to be empty is read. A missing transcript holds nothing.
func transcriptHoldsNoMessage(dir string) bool {
	path := filepath.Join(dir, messagesFile)
	info, err := os.Stat(path)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if info.Size() > emptyTranscriptMaxBytes {
		return false
	}
	b, err := readFileWithRetry(path)
	if err != nil {
		return false
	}
	var wrap messagesFileData
	if err := wrap.UnmarshalJSON(b); err != nil {
		return false
	}
	return len(wrap.Messages) == 0
}

// messageCountAt keeps the historical list behavior for a missing or corrupt
// transcript: its count is zero, not a listing failure.
func (f *FileStore) messageCountAt(dir string) int {
	b, err := readFileWithRetry(filepath.Join(dir, messagesFile))
	if err != nil {
		return 0
	}
	var wrap messagesFileData
	if err := wrap.UnmarshalJSON(b); err != nil {
		return 0
	}
	return len(wrap.Messages)
}

// sameSessionMetaContents ignores timestamps, activity counters and message
// statistics, which can advance in another process without this State changing
// its own metadata.
func sameSessionMetaContents(a, b SessionMeta) bool {
	a.UpdatedAt, b.UpdatedAt = "", ""
	a.CreatedAt, b.CreatedAt = "", ""
	a.ActivitySeq, b.ActivitySeq = 0, 0
	a.ReadActivitySeq, b.ReadActivitySeq = 0, 0
	a.LastErrorSeq, b.LastErrorSeq = 0, 0
	a.MessageCount, b.MessageCount = nil, nil
	a.MessagesSize, b.MessagesSize = nil, nil
	a.MessagesModTime, b.MessagesModTime = nil, nil
	return reflect.DeepEqual(a, b)
}

// Save persists session state into the directory named by state.ID.
func (f *FileStore) Save(state *State) error {
	if f == nil || f.Root == "" || state == nil {
		return nil
	}
	dir := state.SessionDir
	if dir == "" {
		return fmt.Errorf("session has no SessionDir")
	}
	metaPath := filepath.Join(dir, sessionMetaFile)
	msgPath := filepath.Join(dir, messagesFile)

	// Keep the messages mutex as the first in-process gate: besides protecting
	// the cache, existing callers use it to hold a save before its state
	// snapshot is taken. The bundle lock then extends that critical section to
	// metadata writers and other processes.
	msgMu := f.pathMutex(msgPath)
	msgMu.Lock()
	defer msgMu.Unlock()
	unlock, err := f.lockSessionBundle(dir)
	if err != nil {
		return err
	}
	defer unlock()

	// A state another one took over (a resumed child replacing the copy a
	// surface loaded) owns nothing on disk any more. Checked under the lock
	// every save of the bundle takes, so a save that got here after the new
	// owner's save cannot write the older history back over it.
	if state.superseded.Load() {
		return nil
	}

	msgs, msgRev, msgEditRev, stateID, rewriteID := state.MessagesForPersist()

	var prevMeta SessionMeta
	metaExisted := false
	if prevMetaBytes, err := os.ReadFile(metaPath); err == nil {
		metaExisted = true
		_ = json.Unmarshal(prevMetaBytes, &prevMeta)
	}
	state.reconcileConsoleFiling(prevMeta, metaExisted, statMeta(dir))
	title := state.ConversationTitleFromMessages(msgs)

	newActivitySeq := state.GetActivitySeq()
	newReadSeq := state.GetReadActivitySeq()
	newLastErrorSeq := state.GetLastErrorSeq()
	activityMeta := prevMeta
	mergeActivityMeta(&activityMeta, newActivitySeq, newReadSeq, newLastErrorSeq)
	newActivitySeq = activityMeta.ActivitySeq
	newReadSeq = activityMeta.ReadActivitySeq
	newLastErrorSeq = activityMeta.LastErrorSeq

	// A State whose history has not moved since it last saw messages.json must
	// not replace a newer history another process wrote. Its local metadata and
	// sidecar changes still persist; the next turn re-reads the transcript.
	stale := state.staleAgainstDisk(dir, msgs, msgRev, msgEditRev, rewriteID)

	// What was last written is remembered rather than read back and compared:
	// the old code encoded the history a second time only to diff it against
	// the file, and compared a compact encoding with an indented one, so the
	// answer was always "changed" and updatedAt moved on every save.
	//
	// An entry is only worth anything while it belongs to this State and the
	// file still holds what this store put there; another writer over the same
	// bundle replaces it without this store hearing about it.
	cached := f.cachedMessages(msgPath)
	usable := cached != nil && cached.owner == stateID && cached.matchesFile(msgPath)

	var pending []byte
	var searchPrefix string
	var projected int
	messagesUnchanged := stale || (usable && cached.rev == msgRev)
	if !messagesUnchanged {
		// Only a history that grew purely at the end can be spliced onto what
		// was written last; an edit or a replacement re-encodes everything.
		var base *persistedMessages
		if usable && cached.editRev == msgEditRev {
			base = cached
		}
		data, encoded, err := encodeMessagesFile(msgs, base, rewriteID)
		if err != nil {
			return err
		}
		if encoded < len(msgs) {
			if info, err := os.Stat(msgPath); err == nil {
				if text, ok := f.searchCache.lookup(msgPath, info); ok {
					searchPrefix, projected = text, len(msgs)-encoded
				}
			}
		}
		// A revision moves on any edit, including one that changed nothing in
		// the end. Comparing what was encoded against what is already there
		// costs a memcmp on a path that has just paid for the encoding, and it
		// is what makes updatedAt follow the content rather than the bookkeeping.
		switch {
		case usable && bytes.Equal(data, cached.bytes):
			messagesUnchanged = true
		case !usable:
			// A cold cache is not evidence that anything changed - it only
			// means this store has not written here yet, which is the normal
			// state of the first save after a session is loaded from disk. The
			// file is the record then, so it is read once and compared; without
			// this, archiving a conversation the server had not touched since
			// it started moved updatedAt and sent it to the top of the list.
			onDisk, readErr := os.ReadFile(msgPath)
			if readErr == nil && sameTranscript(onDisk, data, msgs, rewriteID) {
				messagesUnchanged = true
				// Remember it, so the read happens once rather than on every
				// save that follows.
				entry := &persistedMessages{owner: stateID, rev: msgRev, editRev: msgEditRev, count: len(msgs), bytes: data}
				if st, statErr := os.Stat(msgPath); statErr == nil {
					entry.size, entry.modTime = st.Size(), st.ModTime()
				}
				f.rememberMessages(msgPath, entry)
				// The bytes may still differ from the file when an older build
				// wrote it: normalise it once, but without calling that a
				// change to the conversation.
				if !bytes.Equal(onDisk, data) {
					pending = data
				}
			} else {
				pending = data
			}
		default:
			pending = data
		}
	}
	archived, archivedAt := state.ArchiveState()
	pinned, pinnedAt, pinnedRank := state.PinPlacement()
	meta := SessionMeta{
		Version:               sessionFileLayout,
		ID:                    state.ID,
		CWD:                   state.CWDForPersist(),
		Mode:                  state.GetMode(),
		AdditionalDirectories: state.AdditionalDirectoriesForPersist(),
		WorkspaceGroup:        state.groupSnapshot(),
		ACPSystemPrompt:       state.GetACPSystemPrompt(),
		SelectedModelID:       state.GetSelectedModelID(),
		SelectedReasoning:     state.GetSelectedReasoning(),
		SelectedServiceTier:   state.GetSelectedServiceTier(),
		TurnServiceTier:       state.persistedTurnServiceTier(),
		WorkspaceTab:          state.WorkspaceTab(),
		SelectedToolset:       state.GetSelectedToolset(),
		HookContext:           state.GetHookContext(),
		AgentMemory:           state.GetAgentMemory(),
		Title:                 title,
		TitlePinned:           strings.TrimSpace(state.GetTitlePinned()),
		TitlePinnedGenerated:  state.titlePinnedGeneratedForPersist(),
		Tags:                  state.GetTags(),
		Archived:              archived,
		ArchivedAt:            strings.TrimSpace(archivedAt),
		Origin:                strings.TrimSpace(state.GetOrigin()),
		HTTPWakeProfile:       state.HTTPWakeProfile(),
		Pinned:                pinned,
		PinnedAt:              strings.TrimSpace(pinnedAt),
		PinnedRank:            pinnedRank,
	}
	if goal := state.GetGoal(); goal.Set() {
		meta.Goal = &goal
	}
	if state.IsSchedulerJob() {
		meta.SchedulerRun = true
		meta.SchedulerJobID = strings.TrimSpace(state.GetSchedulerJobID())
		meta.SchedulerJobWorkspace = strings.TrimSpace(state.GetSchedulerJobWorkspace())
	}
	if sub := state.Subagent(); sub != nil {
		meta.SubagentRun = true
		meta.ParentSessionID = strings.TrimSpace(sub.ParentSessionID)
		meta.SubagentName = strings.TrimSpace(sub.Name)
		meta.SubagentTaskID = strings.TrimSpace(sub.TaskID)
		meta.SubagentDepth = sub.Depth
		meta.SubagentSkillsOverride = sub.SkillsOverride
		if sub.Scheduler != nil {
			meta.SchedulerJobID = strings.TrimSpace(sub.Scheduler.JobID)
			meta.SchedulerJobWorkspace = strings.TrimSpace(sub.Scheduler.Workspace)
			meta.SchedulerTrigger = strings.TrimSpace(sub.Scheduler.Trigger)
			if !sub.Scheduler.FireSlot.IsZero() {
				meta.SchedulerFireSlot = sub.Scheduler.FireSlot.UTC().Format(time.RFC3339)
			}
		}
	}
	meta.ActivitySeq = newActivitySeq
	meta.ReadActivitySeq = newReadSeq
	meta.LastErrorSeq = newLastErrorSeq
	if state.IsSubagentRun() {
		meta.PermissionMode = state.GetPermissionMode()
	} else if !state.IsSchedulerJob() {
		// The session's own choice, read back when it opens again (#512).
		meta.SessionPermissionMode = state.GetPermissionMode()
	}

	// A save for unrelated metadata (for example a mode change from a second
	// surface) must not replace the profile the last HTTP turn wrote.
	saved, haveSaved := state.lastPersistedMeta()
	localProfile := meta.HTTPWakeProfile
	if haveSaved && localProfile == saved.HTTPWakeProfile && metaExisted {
		meta.HTTPWakeProfile = prevMeta.HTTPWakeProfile
	}
	profileChangedOnDisk := localProfile != meta.HTTPWakeProfile

	// A sidecar-only save must leave newer session.json changes from another
	// process intact, even if neither process added a message. A local mode or
	// model switch still writes its change.
	skipMeta := false
	if messagesUnchanged && metaExisted && haveSaved {
		// Use the local profile for the comparison: preserving a foreign
		// profile is not itself a reason to rewrite session.json.
		localMeta := meta
		localMeta.HTTPWakeProfile = localProfile
		skipMeta = sameSessionMetaContents(localMeta, saved) &&
			newActivitySeq == prevMeta.ActivitySeq && newReadSeq == prevMeta.ReadActivitySeq && newLastErrorSeq == prevMeta.LastErrorSeq
	}

	// The stamp stands only when this save puts nothing new anywhere - not the
	// history, and not a field of the meta either.
	//
	// Filing is the exception, and it is the same exception markActivityRead
	// already makes: updatedAt means "when this conversation last changed" and
	// the listing is ordered by it, so tagging a session, pinning it, putting
	// it aside or restating its extra roots must leave it exactly where it was. Those are bookkeeping *about*
	// a conversation, not a change to it - an archive that jumped the session to
	// the top of the list would be the opposite of what archiving is for.
	//
	// The tag slice makes SessionMeta uncomparable with ==, so the two are
	// compared field by field: a reflective compare is nothing next to the
	// encoding this save already paid for, and it cannot be left stale by a
	// field somebody adds later.
	sameMeta := meta
	sameMeta.UpdatedAt, sameMeta.CreatedAt = prevMeta.UpdatedAt, prevMeta.CreatedAt
	sameMeta.Tags = prevMeta.Tags
	sameMeta.Archived, sameMeta.ArchivedAt = prevMeta.Archived, prevMeta.ArchivedAt
	sameMeta.Pinned, sameMeta.PinnedAt = prevMeta.Pinned, prevMeta.PinnedAt
	sameMeta.PinnedRank = prevMeta.PinnedRank
	// The extra workspace roots are the same kind of bookkeeping: an editor
	// restating which roots a session works in has not changed what was said.
	sameMeta.AdditionalDirectories = prevMeta.AdditionalDirectories
	sameMeta.WorkspaceGroup = prevMeta.WorkspaceGroup
	sameMeta.MessageCount = prevMeta.MessageCount
	sameMeta.MessagesSize = prevMeta.MessagesSize
	sameMeta.MessagesModTime = prevMeta.MessagesModTime
	preserveUpdatedAt := messagesUnchanged && metaExisted && reflect.DeepEqual(sameMeta, prevMeta)

	updatedAt := time.Now().UTC().Format(time.RFC3339Nano)
	if preserveUpdatedAt && strings.TrimSpace(prevMeta.UpdatedAt) != "" {
		updatedAt = prevMeta.UpdatedAt
	}
	// The creation stamp is written once and then carried forward. A bundle that
	// has a session.json but no createdAt was stored by an older build: leave it
	// empty rather than backdating it to this save.
	createdAt := strings.TrimSpace(prevMeta.CreatedAt)
	if createdAt == "" && !metaExisted {
		createdAt = updatedAt
	}
	meta.UpdatedAt, meta.CreatedAt = updatedAt, createdAt

	switch {
	case pending != nil:
		if err := writeBytesAtomic(msgPath, pending); err != nil {
			return err
		}
		entry := &persistedMessages{owner: stateID, rev: msgRev, editRev: msgEditRev, count: len(msgs), bytes: pending}
		if st, err := os.Stat(msgPath); err == nil {
			entry.size, entry.modTime = st.Size(), st.ModTime()
			if !meta.IsSubagentRun() && !meta.ExcludedFromComposerSessionList(meta.ID) && !IsPrintOrigin(meta.Origin) {
				f.searchCache.saved(msgPath, st, projectSearchMessages(msgs[projected:], searchPrefix))
			}
		}
		f.rememberMessages(msgPath, entry)
	case usable && (cached.rev != msgRev || cached.editRev != msgEditRev):
		// The history was touched but came out identical. Carry the revisions
		// forward so the next append can still build on these bytes instead of
		// encoding the conversation again.
		moved := *cached
		moved.rev, moved.editRev, moved.count = msgRev, msgEditRev, len(msgs)
		f.rememberMessages(msgPath, &moved)
	}
	// Write the transcript before metadata that identifies it. A crash or write
	// failure between the two leaves no trusted count rather than a count for
	// bytes that never reached messages.json.
	if stale {
		meta.MessageCount, meta.MessagesSize, meta.MessagesModTime = prevMeta.MessageCount, prevMeta.MessagesSize, prevMeta.MessagesModTime
	} else {
		meta.setMessageCountMetadata(msgPath, len(msgs))
	}
	if !skipMeta {
		if err := writeJSONAtomic(metaPath, meta); err != nil {
			return err
		}
		// A later save must still recognize that it has not changed the
		// local profile. The next turn reloads the foreign profile under lock.
		meta.HTTPWakeProfile = localProfile
		state.recordPersistedMeta(meta)
	}
	// A stale State may still have changed a sidecar in this process. Write only
	// those local changes, leaving every untouched sidecar to the newer writer.
	revs, savedRevs := state.sidecarVersions()
	writeUILog := !stale || revs.uiLog != savedRevs.uiLog
	writeGrants := !stale || revs.grants != savedRevs.grants
	writePlan := !stale || revs.plan != savedRevs.plan
	if writeUILog {
		uiWrap := uiLogFileData{Version: uiLogLayout, Entries: state.GetUILog()}
		if err := writeJSONAtomic(filepath.Join(dir, uiLogFile), uiWrap); err != nil {
			return err
		}
	}
	if writeGrants {
		pg := permissionGrantsFileData{
			Version:  permissionGrantsVer,
			Commands: state.GetPermissionCommandGrants(),
			Writes:   state.GetPermissionWriteGrants(),
			HTTP:     state.GetPermissionHTTPGrants(),
		}
		if err := writeJSONAtomic(filepath.Join(dir, permissionGrantsFile), pg); err != nil {
			return err
		}
	}
	if writePlan {
		if err := SyncActiveTodoFile(dir, state.GetPlan()); err != nil {
			return err
		}
	}
	state.markSidecarsSaved(revs, writePlan, writeUILog, writeGrants)
	if stale {
		// The transcript still belongs to the other process. Only the metadata
		// written above is marked as seen; the next turn still refreshes history.
		if !skipMeta && !profileChangedOnDisk {
			state.stampCurrentMeta(statMeta(dir))
		}
		return nil
	}
	if skipMeta || profileChangedOnDisk {
		// Keep the old meta stamp so a later turn notices another process's mode
		// or model change.
		state.stampCurrentMessages(statMessages(dir), msgRev, msgEditRev)
		return nil
	}
	state.setDiskStamp(statMessages(dir), statMeta(dir), msgRev, msgEditRev)
	return nil
}

// PatchSessionMetaActivitySync writes only activity counters into session.json,
// preserving updatedAt and all other meta fields. It does not write messages.json.
func (f *FileStore) PatchSessionMetaActivitySync(st *State) error {
	if f == nil || st == nil || st.superseded.Load() {
		return nil
	}
	dir := strings.TrimSpace(st.SessionDir)
	if dir == "" {
		return fmt.Errorf("session has no SessionDir")
	}
	path := filepath.Join(dir, sessionMetaFile)

	// Serialize the whole read-modify-write against Save and other metadata
	// patchers, including writers in another process.
	unlock, err := f.lockSessionBundle(dir)
	if err != nil {
		return err
	}
	defer unlock()
	// Again under the lock: a state superseded while it waited here must not
	// put its older activity counters over the new owner's.
	if st.superseded.Load() {
		return nil
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var meta SessionMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return fmt.Errorf("session.json: %w", err)
	}
	meta.ReadActivitySeq = meta.ActivitySeq
	return writeJSONAtomic(path, meta)
}

func deriveSessionTitle(s *State) string {
	return titleFromMessages(s.GetMessages())
}

// titleFromMessages derives the title from a history the caller already holds,
// so a save does not copy the whole conversation a second time just to read
// its first line.
func titleFromMessages(msgs []llm.Message) string {
	for _, msg := range msgs {
		if msg.Role == llm.RoleUser && msg.GoalTurn != nil && msg.GoalTurn.Kind == acp.GoalTurnKickoff {
			// The supervisor's kickoff text is nobody's words: the objective
			// it carries is what the session is about.
			if objective := strings.TrimSpace(msg.GoalTurn.Objective); objective != "" {
				return truncateRunes(objective, 120)
			}
		}
		if msg.Role == llm.RoleUser && strings.TrimSpace(msg.Content) != "" {
			text := stripCoddySessionAssetsXML(strings.TrimSpace(msg.Content))
			// A hydrated @mention turn also carries <coddy_attachment> file bodies;
			// a title is the user's own text, never the attachment XML.
			text = stripCoddyAttachmentXML(text)
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			return truncateRunes(text, 120)
		}
	}
	return ""
}

// stripCoddySessionAssetsXML removes <coddy_session_assets>...</coddy_session_assets> blocks from s.
func stripCoddySessionAssetsXML(s string) string {
	const open = "<coddy_session_assets>"
	const close = "</coddy_session_assets>"
	for {
		start := strings.Index(strings.ToLower(s), strings.ToLower(open))
		if start < 0 {
			break
		}
		end := strings.Index(strings.ToLower(s[start:]), strings.ToLower(close))
		if end < 0 {
			s = s[:start]
			break
		}
		s = s[:start] + s[start+end+len(close):]
	}
	return s
}

// stripCoddyAttachmentXML removes hydrated @mention attachment blocks from s.
// Transcripts keep them - only derived titles drop them. The file body sits in
// CDATA sections (internal/agent wrapXMLCDATA splits an embedded "]]>" across
// two of them), so the closing tag is looked for outside those sections only:
// a file that itself contains "</coddy_attachment>" must not leak past it.
func stripCoddyAttachmentXML(s string) string {
	const openTag, closeTag, cdataOpen, cdataClose = "<coddy_attachment", "</coddy_attachment>", "<![CDATA[", "]]>"
	var b strings.Builder
	for {
		start := strings.Index(s, openTag)
		if start < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:start])
		rest := s[start:]
		end := -1
		for pos := len(openTag); pos < len(rest); {
			if strings.HasPrefix(rest[pos:], cdataOpen) {
				n := strings.Index(rest[pos+len(cdataOpen):], cdataClose)
				if n < 0 {
					break
				}
				pos += len(cdataOpen) + n + len(cdataClose)
				continue
			}
			if strings.HasPrefix(rest[pos:], closeTag) {
				end = pos + len(closeTag)
				break
			}
			pos++
		}
		if end < 0 {
			// An unterminated block: keep the text as it is rather than eat it.
			b.WriteString(rest)
			return b.String()
		}
		s = rest[end:]
	}
}

// persistedConversationTitle selects the snapshot title saved to session.json.
func persistedConversationTitle(s *State) string {
	return s.ConversationTitleFromMessages(s.GetMessages())
}

func truncateRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return string(rs[:max]) + "..."
}

// sameTranscript reports whether the file already holds this conversation.
//
// Byte equality is the cheap answer and usually the right one, but a bundle
// written by an older build can encode the same messages differently. Re-encoding
// it is worth doing; calling it a change to the conversation is not, because the
// listing is ordered by when a conversation last changed - and archiving one
// would then send it to the top of the list, which is the opposite of archiving.
func sameTranscript(onDisk, encoded []byte, msgs []llm.Message, rewriteID string) bool {
	if bytes.Equal(onDisk, encoded) {
		return true
	}
	var stored messagesFileData
	if err := stored.UnmarshalJSON(onDisk); err != nil {
		return false
	}
	return stored.RewriteID == rewriteID && reflect.DeepEqual(stored.Messages, msgs)
}

// writeBytesAtomic writes data to path using a unique temp file in the same directory
// and renames it into place. A fixed ".tmp" suffix races when multiple goroutines patch
// the same session (e.g. markActivityRead from parallel UI tabs).
func writeBytesAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	base := filepath.Base(path)
	f, err := os.CreateTemp(dir, base+".tmp.")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return err
	}
	if err := renameWithRetry(tmpPath, path); err != nil {
		return err
	}
	committed = true
	return nil
}

// renameWithRetry renames tmpPath over path, retrying briefly on transient
// Windows sharing errors that occur when another handle holds the destination
// open. On POSIX isRetryableFileLockError is always false, so this is a single
// os.Rename with no behavior change.
func renameWithRetry(tmpPath, path string) error {
	const maxAttempts = 20
	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err = os.Rename(tmpPath, path); err == nil || !isRetryableFileLockError(err) {
			return err
		}
		time.Sleep(time.Duration(attempt+1) * time.Millisecond)
	}
	return err
}

// readFileWithRetry reads path, retrying briefly on the transient Windows sharing
// errors that an in-flight atomic write of the same file produces. Readers are not
// only tests: the session list and activity endpoints read a bundle while its turn
// keeps persisting. On POSIX isRetryableFileLockError is always false, so this is a
// single os.ReadFile with no behavior change.
func readFileWithRetry(path string) ([]byte, error) {
	const maxAttempts = 20
	var (
		b   []byte
		err error
	)
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if b, err = os.ReadFile(path); err == nil || !isRetryableFileLockError(err) {
			return b, err
		}
		time.Sleep(time.Duration(attempt+1) * time.Millisecond)
	}
	return b, err
}

func writeJSONAtomic(path string, v interface{}) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeBytesAtomic(path, data)
}

// SyncActiveTodoFile writes todos/active.md from the current plan (empty file if no items).
func SyncActiveTodoFile(sessionDir string, plan []acp.PlanEntry) error {
	tdir := filepath.Join(sessionDir, todosDirName)
	if err := os.MkdirAll(filepath.Join(tdir, todosArchiveName), 0o755); err != nil {
		return err
	}
	path := filepath.Join(tdir, activeTodoFile)
	text := todo.FormatPlanMarkdown(plan)
	var data []byte
	if text != "" {
		data = []byte(text + "\n")
	}
	return writeBytesAtomic(path, data)
}

// WritePlanArchivedMarkdown saves markdown to todos/archive/plan_<unix_seconds>.md.
// If another file already uses the same basename (same-second collision), tries plan_<sec>_1.md, etc.
func WritePlanArchivedMarkdown(sessionDir, markdown string) (writtenPath string, err error) {
	if strings.TrimSpace(sessionDir) == "" {
		return "", fmt.Errorf("session directory is empty")
	}
	raw := strings.TrimSpace(markdown)
	archDir := filepath.Join(sessionDir, todosDirName, todosArchiveName)
	if err := os.MkdirAll(archDir, 0o755); err != nil {
		return "", err
	}
	sec := time.Now().Unix()
	for i := range 4096 {
		var name string
		if i == 0 {
			name = fmt.Sprintf("plan_%d.md", sec)
		} else {
			name = fmt.Sprintf("plan_%d_%d.md", sec, i)
		}
		dest := filepath.Join(archDir, name)
		if _, statErr := os.Stat(dest); statErr == nil {
			continue
		}
		var data []byte
		if raw != "" {
			data = []byte(raw)
			if data[len(data)-1] != '\n' {
				data = append(data, '\n')
			}
		}
		if err := writeBytesAtomic(dest, data); err != nil {
			return "", err
		}
		return dest, nil
	}
	return "", fmt.Errorf("could not allocate unique archive file under sec=%d", sec)
}

// ArchiveActiveTodo moves todos/active.md to todos/archive/todo-<nanos>.md if it has content.
func ArchiveActiveTodo(sessionDir string) error {
	ap := ActiveTodoPath(sessionDir)
	b, err := os.ReadFile(ap)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(string(b)) == "" {
		return nil
	}
	archDir := filepath.Join(sessionDir, todosDirName, todosArchiveName)
	if err := os.MkdirAll(archDir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(archDir, fmt.Sprintf("todo-%d.md", time.Now().UnixNano()))
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		return err
	}
	return os.Remove(ap)
}
