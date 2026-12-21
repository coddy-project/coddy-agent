package session

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// One session bundle may be live in two processes. The turn lock keeps their
// turns apart, but each process also has to read what the other wrote before
// answering, and a stale process must not write its older history back.

// diskStamp records the last observed session.json or messages.json, with
// the corresponding in-memory revisions for the message history.
type diskStamp struct {
	set      bool
	exists   bool
	size     int64
	modTime  time.Time
	metaInfo os.FileInfo
	rev      uint64
	editRev  uint64
}

type sidecarRevisions struct {
	plan, uiLog, grants uint64
}

func (s *State) sidecarVersions() (sidecarRevisions, sidecarRevisions) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sidecarRev, s.savedSidecarRev
}

func (s *State) markSidecarsSaved(revs sidecarRevisions, plan, uiLog, grants bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if plan {
		s.savedSidecarRev.plan = revs.plan
	}
	if uiLog {
		s.savedSidecarRev.uiLog = revs.uiLog
	}
	if grants {
		s.savedSidecarRev.grants = revs.grants
	}
}

func (s *State) markRestoredSidecarsSaved() {
	s.mu.Lock()
	s.savedSidecarRev = s.sidecarRev
	s.mu.Unlock()
}

// statMessages describes the bundle's messages.json as a stamp without
// revisions. A missing file is a state of its own, so a history written later
// by another process still reads as a change.
func statMessages(dir string) diskStamp {
	return statDiskFile(dir, messagesFile)
}

func statMeta(dir string) diskStamp {
	return statDiskFile(dir, sessionMetaFile)
}

func statDiskFile(dir, name string) diskStamp {
	st, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		return diskStamp{set: true}
	}
	stamp := diskStamp{set: true, exists: true, size: st.Size(), modTime: st.ModTime()}
	// Windows resolves file IDs lazily by path. Capture the ID now, before
	// another process replaces session.json at that path.
	if name == sessionMetaFile && os.SameFile(st, st) {
		stamp.metaInfo = st
	}
	return stamp
}

// sameFile reports whether two stamps describe the same file contents.
func (d diskStamp) sameFile(o diskStamp) bool {
	if d.exists != o.exists {
		return false
	}
	return !d.exists || (d.size == o.size && d.modTime.Equal(o.modTime))
}

// Two atomic metadata saves can have the same size and timestamp.
func (d diskStamp) sameMetaFile(o diskStamp) bool {
	return d.sameFile(o) && (!o.exists || os.SameFile(d.metaInfo, o.metaInfo))
}

// setDiskStamp records the file as seen, together with the revisions the
// history had at that moment.
func (s *State) setDiskStamp(messages, meta diskStamp, rev, editRev uint64) {
	messages.rev, messages.editRev = rev, editRev
	s.mu.Lock()
	s.diskMsgs = messages
	s.diskMeta = meta
	s.mu.Unlock()
}

// stampCurrentDisk records the file as seen together with the history's
// current revisions: the two describe the same conversation right now.
func (s *State) stampCurrentDisk(messages, meta diskStamp) {
	s.mu.Lock()
	messages.rev, messages.editRev = s.msgRev, s.msgEditRev
	s.diskMsgs = messages
	s.diskMeta = meta
	s.mu.Unlock()
}

func (s *State) stampCurrentMeta(meta diskStamp) {
	s.mu.Lock()
	s.diskMeta = meta
	s.mu.Unlock()
}

func (s *State) stampCurrentMessages(file diskStamp, rev, editRev uint64) {
	file.rev, file.editRev = rev, editRev
	s.mu.Lock()
	s.diskMsgs = file
	s.mu.Unlock()
}

// LatestReplayPersisted reports whether the last appended envelope belongs
// to the revision written to the private bundle, not just to live history.
func (s *State) LatestReplayPersisted(replay *llm.ResponsesReplay) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return replay != nil && len(s.Messages) != 0 && s.Messages[len(s.Messages)-1].ResponsesReplay == replay &&
		s.diskMsgs.exists && s.diskMsgs.rev == s.msgRev && s.diskMsgs.editRev == s.msgEditRev
}

func (s *State) lastPersistedMeta() (SessionMeta, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.persistedMeta == nil {
		return SessionMeta{}, false
	}
	return *s.persistedMeta, true
}

func (s *State) recordPersistedMeta(meta SessionMeta) {
	s.mu.Lock()
	s.persistedMeta = &meta
	s.mu.Unlock()
}

// staleAgainstDisk reports whether messages.json holds a newer conversation
// than this State: the file changed since this State last saw it, the history
// in memory stayed where it was then, and what the file holds now is not an
// older copy of it (diskHistoryIsNewer).
func (s *State) staleAgainstDisk(dir string, msgs []llm.Message, rev, editRev uint64, rewriteID string) bool {
	s.mu.RLock()
	stamp := s.diskMsgs
	s.mu.RUnlock()
	if !stamp.set || stamp.rev != rev || stamp.editRev != editRev {
		return false
	}
	if stamp.sameFile(statMessages(dir)) {
		return false
	}
	disk := readMessagesAt(dir)
	return isNewHistoryRewrite(disk.RewriteID, rewriteID) || diskHistoryIsNewer(disk.Messages, msgs)
}

// readMessagesAt decodes the transcript and its rewrite identity together.
func readMessagesAt(dir string) messagesFileData {
	b, err := readFileWithRetry(filepath.Join(dir, messagesFile))
	if err != nil {
		return messagesFileData{}
	}
	var wrap messagesFileData
	if json.Unmarshal(b, &wrap) != nil {
		return messagesFileData{}
	}
	return wrap
}

func isNewHistoryRewrite(disk, local string) bool {
	return disk != "" && disk != local
}

// diskHistoryIsNewer reports whether the history read from disk is newer than
// ours: anything except no history at all or a prefix of ours, which is where
// an older writer - or a deleted file - leaves the bundle.
func diskHistoryIsNewer(disk, ours []llm.Message) bool {
	if len(disk) == 0 || len(disk) > len(ours) {
		return len(disk) > 0
	}
	for i := range disk {
		a, errA := json.Marshal(disk[i])
		b, errB := json.Marshal(ours[i])
		if errA != nil || errB != nil || !bytes.Equal(a, b) {
			return true
		}
	}
	return false
}

// restorePersistedFields copies what a bundle stores into st without
// persisting anything: the history, the plan, the grants, the UI log and the
// meta fields a client can change. Loading a bundle and refreshing a live
// session from it share the same rules.
func restorePersistedNonMessageFields(st *State, snap *LoadedSnapshot) {
	mode := Mode(snap.Meta.Mode)
	if !IsValidMode(string(mode)) && !IsExtensionMode(string(mode)) {
		mode = ModeAgent
	}
	st.RestoreMetaWithoutPersist(mode, snap.Meta.SelectedModelID, snap.Meta.SelectedReasoning, snap.Meta.SelectedServiceTier, snap.Meta.AgentMemory)
	st.restoreTurnServiceTier(snap.Meta.TurnServiceTier)
	st.RestoreToolsetWithoutPersist(snap.Meta.SelectedToolset)
	st.restoreWorkspaceTab(snap.Meta.WorkspaceTab)
	if snap.Meta.Goal != nil {
		st.RestoreGoalWithoutPersist(*snap.Meta.Goal)
	}
	st.SetAdditionalDirectoriesWithoutPersist(snap.Meta.AdditionalDirectories)
	st.setGroupSnapshot(snap.Meta.WorkspaceGroup)
	st.SetACPSystemPromptWithoutPersist(snap.Meta.ACPSystemPrompt)
	st.SetTitlePinnedWithoutPersist(snap.Meta.TitlePinned)
	st.setTitlePinnedGeneratedWithoutPersist(snap.Meta.TitlePinnedGenerated)
	st.SetTagsWithoutPersist(snap.Meta.Tags)
	st.SetArchivedWithoutPersist(snap.Meta.Archived, snap.Meta.ArchivedAt)
	st.SetOriginWithoutPersist(snap.Meta.Origin)
	st.setHTTPWakeProfile(snap.Meta.HTTPWakeProfile)
	st.SetPinnedWithoutPersist(snap.Meta.Pinned, snap.Meta.PinnedAt, snap.Meta.PinnedRank)
	st.RestoreHookContextWithoutPersist(snap.Meta.HookContext)
	st.SetPlanWithoutPersist(snap.Plan)
	st.RestorePermissionGrantsWithoutPersist(snap.PermissionCommands, snap.PermissionWriteKeys, snap.PermissionHTTPKeys)
	st.RestoreUILogWithoutPersist(snap.UILog)
	st.markRestoredSidecarsSaved()
	st.recordPersistedMeta(snap.Meta)
}

func restorePersistedFields(st *State, snap *LoadedSnapshot) {
	restorePersistedNonMessageFields(st, snap)
	st.replaceMessagesWithRewrite(snap.Messages, false, &snap.HistoryRewriteID)
}

// refreshFromDiskIfChanged re-reads a live session whose messages.json another
// process changed since this State last saw it. It runs under the turn lock,
// so the other process is not in a turn and the file is not moving.
//
// The State is refreshed in place rather than replaced: the turn about to run
// holds this pointer, and so do the MCP clients, the sender and the queue a
// fresh State would not have.
func (m *Manager) refreshFromDiskIfChanged(st *State) {
	if m == nil || m.store == nil || st == nil || st.SessionDir == "" || st.Subagent() != nil {
		return
	}
	st.mu.RLock()
	stamp, metaStamp, rev, editRev, rewriteID := st.diskMsgs, st.diskMeta, st.msgRev, st.msgEditRev, st.historyRewriteID
	st.mu.RUnlock()
	if !stamp.set || stamp.rev != rev || stamp.editRev != editRev {
		return
	}
	// Stat before the read: a write racing the read still reads as a change the
	// next time, instead of being stamped as already seen.
	file, metaFile := statMessages(st.SessionDir), statMeta(st.SessionDir)
	msgsChanged, metaChanged := !stamp.sameFile(file), !metaStamp.sameMetaFile(metaFile)
	if !msgsChanged && !metaChanged {
		return
	}
	snap, err := m.store.readSnapshotAt(st.SessionDir, st.ID)
	if err != nil {
		m.log.Warn("session changed on disk; re-reading it failed", "session", st.ID, "error", err)
		return
	}
	rewritten := msgsChanged && isNewHistoryRewrite(snap.HistoryRewriteID, rewriteID)
	ours := st.GetMessages()
	if msgsChanged && !rewritten && !diskHistoryIsNewer(snap.Messages, ours) {
		// The file is older than this State: its next save writes it back.
		return
	}
	before := len(ours)
	if msgsChanged {
		llm.InvalidateCodexCacheBaseline(st.RuntimeID())
		restorePersistedFields(st, snap)
	} else {
		restorePersistedNonMessageFields(st, snap)
	}
	st.RestoreActivityFromSnapshot(snap.Meta.ActivitySeq, snap.Meta.ReadActivitySeq, snap.Meta.LastErrorSeq)
	st.stampCurrentDisk(file, metaFile)
	restoreContextBreakdown(st)
	m.sendContextUsageUpdate(st.ID, st)
	m.log.Info("session changed on disk by another process; re-read it before the turn",
		"session", st.ID, "messages_before", before, "messages", len(snap.Messages))
}
