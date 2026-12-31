package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// ReplaySessionArchiveHistory refreshes the console only. Loading a session
// again would also apply the client's workspace and prompt settings.
func (m *Manager) ReplaySessionArchiveHistory(ctx context.Context, id string, before func()) error {
	st := m.getSession(id)
	if st == nil {
		return os.ErrNotExist
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	before()
	return m.replayConversation(id, st.GetMessages(), st.GetPersistedSessionDir(), st.GetUILog())
}

// MergeSessionArchive is the explicit append operation of the interactive
// console. The ordinary import endpoint never calls it. Do not load a runtime
// for a cold session: loading one could run hooks or start a provider.
func (m *Manager) MergeSessionArchive(ctx context.Context, id string, src io.Reader) (ArchiveInfo, error) {
	if ValidateFolderSessionID(id) != nil {
		return ArchiveInfo{}, ErrArchiveInvalid
	}
	if m.SessionTurnActiveInProcess(id) {
		return ArchiveInfo{}, ErrSessionTurnBusy
	}
	return m.importArchive(ctx, src, ArchiveDestination{}, id)
}

// MergeNewSessionArchive is for a remote console whose new chat only has a
// client-side ID. Unlike a normal merge it cannot touch an existing bundle.
func (m *Manager) MergeNewSessionArchive(ctx context.Context, id, cwd, mode, model string, src io.Reader) (ArchiveInfo, error) {
	if ValidateFolderSessionID(id) != nil || !filepath.IsAbs(cwd) {
		return ArchiveInfo{}, ErrArchiveInvalid
	}
	if fi, err := os.Stat(cwd); err != nil || !fi.IsDir() {
		return ArchiveInfo{}, ErrArchiveInvalid
	}
	ch := SettingsChange{}
	if mode != "" {
		ch.Mode = &mode
	}
	if model != "" {
		ch.Model = &model
	}
	values, err := validateSettingsChange(m.activeCfg(), &State{}, ch)
	if err != nil {
		return ArchiveInfo{}, ErrArchiveInvalid
	}
	return m.importArchive(ctx, src, ArchiveDestination{CWD: cwd, FreshMode: values[SettingMode], Model: values[SettingModel]}, id)
}

func (m *Manager) mergeArchiveTree(ctx context.Context, id, freshCWD, freshMode, freshModel string, tree archiveTree, files []archiveEntry, info ArchiveInfo) (ArchiveInfo, error) {
	dir, err := filepath.Abs(filepath.Join(m.store.Root, id))
	if err != nil {
		return info, err
	}
	final := dir
	st := m.getSession(id)
	if freshCWD != "" && st != nil {
		return info, ErrSessionTurnBusy
	}
	fresh := freshCWD != "" || st != nil && st.BundleDeferred()
	mu := m.store.pathMutex(filepath.Join(final, messagesFile))
	if !mu.TryLock() {
		return info, ErrSessionTurnBusy
	}
	defer mu.Unlock()
	if fresh {
		if m.store.sessionPath(id, true) != filepath.Join(m.store.Root, id) {
			return info, ErrSessionTurnBusy
		}
		if _, err := os.Lstat(final); !os.IsNotExist(err) {
			return info, ErrSessionTurnBusy
		}
		dir, err = filepath.Abs(filepath.Join(filepath.Dir(tree[0].dir), "new"))
		if err != nil {
			return info, err
		}
		if err := m.store.ensureLayoutAt(id, dir); err != nil {
			return info, err
		}
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return info, err
	}
	if !fi.IsDir() {
		return info, ErrArchiveInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return info, err
	}
	defer func() { _ = root.Close() }()
	if pinned, err := root.Stat("."); err != nil || !os.SameFile(fi, pinned) {
		return info, ErrArchiveInvalid
	}
	if !fresh {
		unlock, err := m.lockArchiveBundle(id, dir, fi)
		if err != nil {
			return info, err
		}
		defer unlock()
	}
	var current SessionMeta
	if err := checkMergeFolders(root); err != nil {
		return info, err
	}
	if err := readPortableJSON(ctx, root, sessionMetaFile, &current); err != nil {
		return info, err
	}
	if fresh {
		if err := seedMergeSettings(dir, freshCWD, freshMode, freshModel, st, &current); err != nil {
			return info, err
		}
	}
	if current.Version != sessionFileLayout || current.ID != id || current.IsSubagentRun() || current.ParentSessionID != "" || current.SchedulerRun {
		return info, ErrArchiveInvalid
	}
	names, err := newMergeNames(root, files)
	if err != nil {
		return info, err
	}
	tree[0].id, tree[0].final, tree[0].merge = id, final, names
	dest := ArchiveDestination{CWD: current.CWD, Group: current.WorkspaceGroup, Model: current.SelectedModelID}
	if cfg := m.Cfg(); cfg != nil {
		for _, model := range cfg.ChatModels() {
			dest.Models = append(dest.Models, model.Model)
		}
	}
	if err := tree.prepare(ctx, &dest, m.store, files); err != nil {
		return info, err
	}
	info.ID, info.CWD, info.Model, info.Entries = id, current.CWD, current.SelectedModelID, tree[0].entries
	stage := tree[0].dir
	batch, err := prepareMerge(ctx, root, stage, &current)
	if err != nil {
		return info, err
	}
	if st != nil {
		st.mu.Lock()
		defer st.mu.Unlock()
		// A UI update can still be waiting for our bundle lock to persist.
		// Generation summaries replace rows, so length or revision alone is insufficient.
		if len(st.UILog) != len(batch.previousLog) || len(st.UILog) > 0 && !reflect.DeepEqual(st.UILog, batch.previousLog) {
			return info, ErrSessionTurnBusy
		}
		// A failed local save must never be replaced with a shorter disk copy.
		if st.superseded.Load() || fresh != st.BundleDeferred() || st.msgRev != st.diskMsgs.rev || st.msgEditRev != st.diskMsgs.editRev || m.SessionTurnActiveInProcess(id) {
			return info, ErrSessionTurnBusy
		}
	}
	if _, err := os.Stat(artifactManifestPath(stage)); err == nil {
		_, err = withArtifactLock(dir, func() (Artifact, error) {
			return Artifact{}, m.publishMerge(ctx, root, stage, names)
		})
		if err != nil {
			return info, err
		}
	} else if !os.IsNotExist(err) {
		return info, err
	} else if err := m.publishMerge(ctx, root, stage, names); err != nil {
		return info, err
	}
	if fresh {
		if err := root.Close(); err != nil {
			return info, err
		}
		if err := ctx.Err(); err != nil {
			return info, err
		}
		if _, err := os.Lstat(final); !os.IsNotExist(err) {
			return info, ErrSessionTurnBusy
		}
		if err := os.Rename(dir, final); err != nil {
			return info, err
		}
		if st != nil {
			st.SessionDir = final
			st.bundleDeferred.Store(false)
		}
	}
	if st != nil {
		st.Messages, st.UILog, st.historyRewriteID = batch.Messages, batch.UILog, batch.HistoryRewriteID
		st.LastContextBreakdown = nil
		st.markMessagesEdited()
		st.diskMsgs, st.diskMeta = statMessages(final), statMeta(final)
		st.diskMsgs.rev, st.diskMsgs.editRev = st.msgRev, st.msgEditRev
		llm.InvalidateCodexCacheBaseline(st.RuntimeID())
		if len(names.tasks) > 0 {
			bgtask.Default().SetSessionDir(id, final)
		}
	}
	return info, nil
}

func seedMergeSettings(dir, freshCWD, freshMode, freshModel string, st *State, current *SessionMeta) error {

	current.Mode, current.CWD = string(ModeAgent), freshCWD
	if freshMode != "" {
		current.Mode = freshMode
	}
	if freshModel != "" {
		current.SelectedModelID = freshModel
	}
	if st != nil {
		current.CWD, current.Mode = st.CWDForPersist(), st.GetMode()
		current.SelectedModelID, current.SelectedReasoning, current.SelectedServiceTier = st.GetSelectedModelID(), st.GetSelectedReasoning(), st.GetSelectedServiceTier()
		current.SelectedToolset, current.SessionPermissionMode = st.GetSelectedToolset(), st.GetPermissionMode()
		current.TitlePinned, current.Tags = st.GetTitlePinned(), st.GetTags()
		current.AdditionalDirectories, current.WorkspaceGroup = st.AdditionalDirectoriesForPersist(), st.groupSnapshot()
		current.ACPSystemPrompt, current.HookContext = st.GetACPSystemPrompt(), st.GetHookContext()
		current.Origin, current.AgentMemory = st.GetOrigin(), st.GetAgentMemory()
		if err := writeJSONAtomic(filepath.Join(dir, uiLogFile), uiLogFileData{Version: uiLogLayout, Entries: st.GetUILog()}); err != nil {
			return err
		}
	}
	return nil
}

type mergeHistory struct {
	LoadedSnapshot
	previousLog []UILogEntry
}

func prepareMerge(ctx context.Context, root *os.Root, stage string, meta *SessionMeta) (*mergeHistory, error) {
	var history messagesFileData
	if err := readPortableJSON(ctx, root, messagesFile, &history); err != nil {
		return nil, err
	}
	if history.Version != messagesLayout {
		return nil, ErrArchiveInvalid
	}
	var log uiLogFileData
	if err := readPortableJSON(ctx, root, uiLogFile, &log); err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
	} else if log.Version != uiLogLayout {
		return nil, ErrArchiveInvalid
	}
	previousLog := log.Entries
	var added messagesFileData
	if err := readSnapshotJSON(filepath.Join(stage, messagesFile), &added); err != nil {
		return nil, err
	}
	base := CountUserTurns(history.Messages)
	for _, e := range readUILog(stage) {
		if e.UserTurnIndex < 0 || e.UserTurnIndex > len(added.Messages) {
			return nil, ErrArchiveInvalid
		}
		e.UserTurnIndex += base
		e.ID = rand.Text()
		log.Entries = append(log.Entries, e)
	}
	log.Version = uiLogLayout
	history.Messages = append(history.Messages, added.Messages...)
	history.RewriteID = rand.Text()
	// Build all replacement files privately, including the metadata stamp of
	// the new transcript. Publishing a file by rename preserves that stamp.
	staged, err := os.OpenRoot(stage)
	if err != nil {
		return nil, err
	}
	defer func() { _ = staged.Close() }()
	write := func(name string, v any) error {
		if err := (portableBinding{}).writeJSON(staged, name, v); err != nil {
			return err
		}
		data, err := staged.ReadFile(name)
		if err != nil {
			return err
		}
		if err = checkArchiveJSON(ctx, data); err != nil {
			return fmt.Errorf("combined %s: %w", name, err)
		}
		return nil
	}
	if err := write(messagesFile, history); err != nil {
		return nil, err
	}
	if err := write(uiLogFile, log); err != nil {
		return nil, err
	}
	if meta.Title == "" {
		meta.Title = titleFromMessages(history.Messages)
	}
	meta.setMessageCountMetadata(filepath.Join(stage, messagesFile), len(history.Messages))
	meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := write(sessionMetaFile, meta); err != nil {
		return nil, err
	}
	return &mergeHistory{LoadedSnapshot: LoadedSnapshot{Messages: history.Messages, UILog: log.Entries, HistoryRewriteID: history.RewriteID}, previousLog: previousLog}, nil
}

// New payloads only go under fixed, real bundle directories. os.Root contains
// concurrent path substitutions; a pre-existing alias is never a destination.
func checkMergeFolders(root *os.Root) error {
	for _, name := range []string{sessionMetaFile, messagesFile, uiLogFile, "stats.json", "artifacts/manifest.json"} {
		fi, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() || fi.Size() > archiveFileLimit(name) {
			return ErrArchiveInvalid
		}
	}
	for _, name := range []string{"assets", "assets/thumbnails", "assets/peer-files", "artifacts", "plans", "todos", "todos/archive", toolCallsDirName, "background", ChildSessionsDirName} {
		fi, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return ErrArchiveInvalid
		}
	}
	return nil
}

// The merge uses renamed, non-overlapping payloads. Of the original files
// only JSON sidecars need backups. The final atomic messages rename is the
// commit point: no reader sees new messages referring to unpublished files.
type mergeTransaction struct {
	root  *os.Root
	stash string
	undo  []func() error
}

func (tx *mergeTransaction) restore() error {
	var err error
	for i := len(tx.undo) - 1; i >= 0; i-- {
		err = errors.Join(err, tx.undo[i]())
	}
	return err
}

func (tx *mergeTransaction) add(from, to string) error {
	if _, err := tx.root.Lstat(to); !os.IsNotExist(err) {
		return ErrSessionTurnBusy
	}
	if err := tx.root.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return err
	}
	if err := tx.root.Rename(filepath.Join(tx.stash, from), to); err != nil {
		return err
	}
	tx.undo = append(tx.undo, func() error { return tx.root.Rename(to, filepath.Join(tx.stash, from)) })
	return nil
}

func (tx *mergeTransaction) replace(name string) error {
	fi, err := tx.root.Lstat(name)
	if os.IsNotExist(err) {
		return tx.add(name, name)
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > archiveFileLimit(name) {
		return ErrArchiveInvalid
	}
	if name != messagesFile {
		backup := filepath.Join(tx.stash, ".backup-"+rand.Text())
		raw, err := tx.root.ReadFile(name)
		if err != nil {
			return err
		}
		if err := tx.root.WriteFile(backup, raw, 0600); err != nil {
			return err
		}
		tx.undo = append(tx.undo, func() error { return tx.root.Rename(backup, name) })
	}
	return tx.root.Rename(filepath.Join(tx.stash, name), name)
}

// Move the staged tree through its common parent. Root.Rename contains both
// paths even if a directory is swapped for a link during the operation.
func (tx *mergeTransaction) stage(stage string) error {
	pinned, err := tx.root.Stat(".")
	if err != nil {
		return err
	}
	parent := filepath.Dir(tx.root.Name())
	store, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	target := filepath.Base(tx.root.Name())
	if fi, err := store.Lstat(target); err != nil || !os.SameFile(pinned, fi) {
		return ErrSessionTurnBusy
	}
	source, err := filepath.Abs(stage)
	if err != nil {
		return err
	}
	from, err := filepath.Rel(parent, source)
	if err != nil {
		return err
	}
	if err := store.Rename(from, filepath.Join(target, tx.stash)); err != nil {
		return err
	}
	if _, err := tx.root.Lstat(tx.stash); err != nil {
		return ErrSessionTurnBusy
	}
	return nil
}

func (m *Manager) publishMerge(ctx context.Context, root *os.Root, stage string, n *mergeNames) (err error) {
	tx := mergeTransaction{root: root, stash: ".merge-" + rand.Text()}
	if err = tx.stage(stage); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if rollbackErr := tx.restore(); rollbackErr != nil {
				// Keep backups available if the filesystem could not restore them.
				err = errors.Join(err, fmt.Errorf("archive rollback failed; retained %s: %w", tx.stash, rollbackErr))
				return
			}
		}
		if cleanup := root.RemoveAll(tx.stash); cleanup != nil {
			m.log.Warn("could not remove temporary merge files", "error", cleanup)
		}
	}()
	for _, folder := range []string{"assets", "assets/thumbnails", "assets/peer-files", "plans", "todos", "todos/archive", toolCallsDirName, "background", ChildSessionsDirName} {
		entries, e := fs.ReadDir(root.FS(), filepath.ToSlash(filepath.Join(tx.stash, folder)))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			from := folder + "/" + name
			var to string
			switch folder {
			case toolCallsDirName:
				to = folder + "/" + importedName(n.calls, name)
			case "background":
				to = folder + "/" + n.tasks[name]
			case ChildSessionsDirName:
				to = from
			default:
				if entry.IsDir() {
					continue
				}
				to = n.path(from)
			}
			if err := tx.add(from, to); err != nil {
				return err
			}
		}
	}
	if err := tx.clearContextEstimate(ctx); err != nil {
		return err
	}
	if err := tx.artifacts(ctx); err != nil {
		return err
	}
	for _, name := range []string{sessionMetaFile, uiLogFile, messagesFile} {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := tx.replace(name); err != nil {
			return err
		}
	}
	return nil
}

// Keep only local token totals. The previous prompt estimate no longer
// describes the merged history, even if the chat is reopened from disk.
func (tx *mergeTransaction) clearContextEstimate(ctx context.Context) error {
	const name = "stats.json"
	var stats SessionStats
	if err := readPortableJSON(ctx, tx.root, name, &stats); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if stats.ContextBreakdown == nil {
		return nil
	}
	stats.ContextBreakdown = nil
	if err := (portableBinding{}).writeJSON(tx.root, filepath.Join(tx.stash, name), stats); err != nil {
		return err
	}
	return tx.replace(name)
}

func (tx *mergeTransaction) artifacts(ctx context.Context) error {
	const name = "artifacts/manifest.json"
	var add artifactManifest
	if err := readPortableJSON(ctx, tx.root, filepath.Join(tx.stash, name), &add); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var existing artifactManifest
	if err := readPortableJSON(ctx, tx.root, name, &existing); err != nil && !os.IsNotExist(err) {
		return err
	}
	index := make(map[string]Artifact)
	for _, a := range existing.Artifacts {
		index[a.ID] = a
	}
	for _, a := range add.Artifacts {
		file := "artifacts/" + a.SHA256
		if old, ok := index[a.ID]; ok {
			if old.SHA256 != a.SHA256 || old.Size != a.Size || verifyArchiveArtifact(ctx, tx.root, a) != nil {
				return ErrArchiveInvalid
			}
			continue
		}
		if err := tx.add(file, file); err != nil {
			return err
		}
		existing.Artifacts = append(existing.Artifacts, a)
	}
	if err := (portableBinding{}).writeJSON(tx.root, filepath.Join(tx.stash, name), existing); err != nil {
		return err
	}
	return tx.replace(name)
}
