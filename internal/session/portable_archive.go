package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

const importedMarker = ".imported"

// ArchiveStore is the offline surface. It cannot load a live session, merge
// into a running conversation, or start a provider or tool runtime.
type ArchiveStore interface {
	ExportSessionArchive(context.Context, string, io.Writer) (ArchiveInfo, error)
	ArchiveImportDestination(context.Context, string, string) (ArchiveDestination, error)
	ImportSessionArchive(context.Context, io.Reader, ArchiveDestination) (ArchiveInfo, error)
}

func NewArchiveStore(cfg *config.Config, store *FileStore) ArchiveStore {
	m := &Manager{store: store, log: slog.Default()}
	m.cfgAt.Store(cfg)
	return m
}

// ArchiveInfo describes the portable payload, excluding the ZIP envelope.
type ArchiveInfo struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Tags           []string `json:"tags,omitempty"`
	CWD            string   `json:"cwd"`
	Model          string   `json:"model"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
	Files          int      `json:"files"`
	Entries        int      `json:"entries"`
	Bytes          int64    `json:"bytes"`
	Excluded       []string `json:"excluded,omitempty"`
	Dependencies   []string `json:"dependencies,omitempty"`
	ModelAvailable bool     `json:"modelAvailable"`
}

// ArchiveDestination is resolved by the receiving host, not the manifest.
type ArchiveDestination struct {
	FreshMode    string
	Preview      bool
	CWD          string
	Group        *workspace.Group
	Model        string
	DefaultModel string
	Models       []string
}

// ExportSessionArchive snapshots a cold or open root. A nil writer requests
// the same inventory without creating a ZIP or starting a turn.
func (m *Manager) ExportSessionArchive(ctx context.Context, id string, out io.Writer) (ArchiveInfo, error) {
	var info ArchiveInfo
	if ValidateFolderSessionID(id) != nil {
		return info, ErrArchiveInvalid
	}
	if m.store == nil || m.store.Root == "" {
		return info, os.ErrNotExist
	}
	source := filepath.Join(m.store.Root, id)
	fi, err := os.Lstat(source)
	if err != nil {
		return info, err
	}
	if !fi.IsDir() {
		return info, ErrArchiveInvalid
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return info, err
	}
	defer func() { _ = root.Close() }()
	if fi2, err := root.Stat("."); err != nil || !os.SameFile(fi, fi2) {
		return info, ErrArchiveInvalid
	}
	stage, err := os.MkdirTemp(m.store.Root, ".export-")
	if err != nil {
		return info, err
	}
	defer m.removeArchiveStage(stage)
	manifest := archiveManifest{Format: archiveFormat, Version: archiveVersion}
	if err := m.snapshotArchive(ctx, root, stage, &manifest, out == nil); err != nil {
		return info, err
	}
	tree, err := inspectArchive(ctx, stage, id, true)
	if err != nil {
		return info, err
	}
	meta := tree[0].meta
	if meta.WorkspaceGroup != nil {
		for _, folder := range meta.WorkspaceGroup.Folders {
			manifest.Dependencies = append(manifest.Dependencies, folder.Path)
		}
	}
	manifest.Dependencies = append(manifest.Dependencies, meta.AdditionalDirectories...)
	if err := tree.prepare(ctx, nil, m.store, manifest.Files); err != nil {
		return info, err
	}
	size, err := writeArchive(ctx, out, stage, manifest)
	if err != nil {
		return info, err
	}
	return tree.info(manifest, size), nil
}

// splitBundlePath separates repeated subagents/<id>/ components from a
// session-relative file name. Both parts use slash separators.
func splitBundlePath(name string) (string, string) {
	tail := name
	for strings.HasPrefix(tail, "subagents/") {
		_, rest, ok := strings.Cut(tail[len("subagents/"):], "/")
		if !ok {
			break
		}
		tail = rest
	}
	return strings.TrimSuffix(name, tail), tail
}

func (m *Manager) removeArchiveStage(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		m.log.Warn("could not remove temporary session archive", "error", err)
	}
}

func (m *Manager) lockArchiveBundle(id, dir string, pinned os.FileInfo) (func(), error) {
	// The platform lock APIs take a path. Verify that it still names the
	// directory pinned by os.Root on both sides of lock acquisition.
	unchanged := func() bool { fi, err := os.Lstat(dir); return err == nil && fi.IsDir() && os.SameFile(pinned, fi) }
	if !unchanged() {
		return nil, ErrSessionTurnBusy
	}
	if m.SessionTurnActiveInProcess(id) || bgtask.Default().RunningCount(id) > 0 {
		return nil, ErrSessionTurnBusy
	}
	for _, name := range []string{sessionWriteLockFile, ".coddy-turn.lock"} {
		if fi, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) && (err != nil || !fi.Mode().IsRegular()) {
			return nil, ErrArchiveInvalid
		}
	}
	// A Unix turn normally writes process metadata. Only take its advisory
	// lock during a snapshot; never truncate a file supplied by the bundle.
	var turn func()
	var err error
	if runtime.GOOS == "windows" || !platform.FileLockingAvailable {
		turn, err = m.acquireDeleteTurnLock(id, dir)
	} else {
		turn, err = tryArchiveLock(filepath.Join(dir, ".coddy-turn.lock"))
	}
	if err != nil {
		return nil, err
	}
	write, err := tryArchiveLock(filepath.Join(dir, sessionWriteLockFile))
	if err != nil {
		turn()
		return nil, err
	}
	release := func() { write(); turn() }
	if !unchanged() {
		release()
		return nil, ErrSessionTurnBusy
	}
	return release, nil
}

func tryArchiveLock(path string) (func(), error) {
	unlock, ok, err := platform.TryLockFile(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrSessionTurnBusy
	}
	return unlock, nil
}

func (m *Manager) snapshotArchive(ctx context.Context, root *os.Root, stage string, manifest *archiveManifest, preview bool) error {
	var locks []func()
	defer func() {
		for _, unlock := range locks {
			unlock()
		}
	}()
	var budget archiveBudget
	seen := make(map[string]os.FileInfo)
	// The second walk also catches a concurrent change by a sidecar writer
	// that does not take the transcript lock (e.g. background output).
	for pass := range 2 {
		err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.Type()&os.ModeSymlink != 0 {
				return ErrArchiveInvalid
			}
			if d.IsDir() {
				if pass == 0 {
					_, leaf := splitBundlePath(name + "/")
					if name == "." || leaf == "" {
						if len(locks) >= 256 {
							return ErrArchiveLimit
						}
						dir := filepath.Join(root.Name(), filepath.FromSlash(name))
						id := filepath.Base(dir)
						if ValidateFolderSessionID(id) != nil {
							return ErrArchiveInvalid
						}
						pinned, err := d.Info()
						if err != nil {
							return err
						}
						release, err := m.lockArchiveBundle(id, dir, pinned)
						if err != nil {
							return err
						}
						locks = append(locks, release)
					}
				}
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			if !fi.Mode().IsRegular() {
				return ErrArchiveInvalid
			}
			_, leaf := splitBundlePath(name)
			if leaf == "artifacts/.lock" {
				return ErrSessionTurnBusy
			}
			if !portablePath(name) {
				if pass == 0 {
					if len(manifest.Excluded) >= archiveFiles || len(name) > 2048 {
						return ErrArchiveLimit
					}
					manifest.Excluded = append(manifest.Excluded, name)
				}
				return nil
			}
			if pass == 1 {
				prev, ok := seen[name]
				if !ok || !os.SameFile(prev, fi) || prev.Size() != fi.Size() || !prev.ModTime().Equal(fi.ModTime()) {
					return ErrSessionTurnBusy
				}
				delete(seen, name)
				return nil
			}
			if err := budget.add(name, fi.Size()); err != nil {
				return err
			}
			if err := copyArchiveFile(ctx, root, name, stage, fi, preview && strings.HasPrefix(leaf, "assets/")); err != nil {
				return err
			}
			if strings.HasPrefix(leaf, "background/") && strings.HasSuffix(leaf, "/meta.json") {
				var snap bgtask.Snapshot
				if err := readSnapshotJSON(filepath.Join(stage, filepath.FromSlash(name)), &snap); err != nil {
					return ErrArchiveInvalid
				}
				if !snap.Status.Finished() {
					return ErrSessionTurnBusy
				}
			}
			seen[name] = fi
			manifest.Files = append(manifest.Files, archiveEntry{Path: "session/" + name, Size: fi.Size()})
			return nil
		})
		if err != nil {
			return err
		}
	}
	if len(seen) != 0 {
		return ErrSessionTurnBusy
	}
	return nil
}

func copyArchiveFile(ctx context.Context, root *os.Root, name, stage string, fi os.FileInfo, metadataOnly bool) error {
	local := filepath.FromSlash(name)
	f, err := gitws.OpenRegularIn(root, local)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if actual, err := f.Stat(); err != nil || !os.SameFile(fi, actual) {
		return ErrSessionTurnBusy
	}
	dest := filepath.Join(stage, local)
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	w, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	// Preview checks asset references against regular files, but needs no payload.
	if metadataOnly {
		return w.Close()
	}
	n, err := io.Copy(w, io.LimitReader(searchContextReader{ctx, f}, fi.Size()+1))
	if closeErr := w.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if n != fi.Size() {
		return ErrSessionTurnBusy
	}
	return nil
}

// ImportSessionArchive verifies the complete input even for previews. No
// manager state, workspace, hook, pool or provider is opened for the new id.
func (m *Manager) ImportSessionArchive(ctx context.Context, src io.Reader, dest ArchiveDestination) (ArchiveInfo, error) {
	return m.importArchive(ctx, src, dest, "")
}

func (m *Manager) importArchive(ctx context.Context, src io.Reader, dest ArchiveDestination, mergeID string) (ArchiveInfo, error) {
	var info ArchiveInfo
	if m.store == nil || m.store.Root == "" {
		return info, os.ErrNotExist
	}
	if err := os.MkdirAll(m.store.Root, 0700); err != nil {
		return info, err
	}
	stage, err := os.MkdirTemp(m.store.Root, ".import-")
	if err != nil {
		return info, err
	}
	defer m.removeArchiveStage(stage)
	manifest, size, err := readArchive(ctx, src, stage)
	if err != nil {
		return info, err
	}
	dir := filepath.Join(stage, "session")
	tree, err := inspectArchive(ctx, dir, "", false)
	if err != nil {
		return info, err
	}
	info = tree.info(manifest, size)
	if mergeID != "" {
		return m.mergeArchiveTree(ctx, mergeID, dest.CWD, dest.FreshMode, dest.Model, tree, manifest.Files, info)
	}
	if dest.Model == "" {
		dest.Model = info.Model
		if dest.DefaultModel != "" && (dest.Model == "" || !slices.Contains(dest.Models, dest.Model)) {
			dest.Model = dest.DefaultModel
		}
	}
	info.ModelAvailable = dest.Model == "" || slices.Contains(dest.Models, dest.Model)
	if !dest.Preview && !info.ModelAvailable {
		return info, ErrArchiveModel
	}
	if !filepath.IsAbs(dest.CWD) {
		return info, ErrArchiveInvalid
	}
	if fi, err := os.Stat(dest.CWD); err != nil || !fi.IsDir() {
		return info, ErrArchiveInvalid
	}
	final, err := filepath.Abs(filepath.Join(m.store.Root, tree[0].id))
	if err != nil {
		return info, err
	}
	tree[0].final = final
	if err := tree.prepare(ctx, &dest, m.store, manifest.Files); err != nil {
		return info, err
	}
	info.Entries = tree[0].entries
	if dest.Preview {
		return info, nil
	}
	if _, err := os.Lstat(final); !os.IsNotExist(err) {
		return info, os.ErrExist
	}
	if err := ctx.Err(); err != nil {
		return info, err
	}
	if err := os.Rename(dir, final); err != nil {
		return info, err
	}
	info.ID, info.CWD, info.Model = tree[0].id, dest.CWD, dest.Model
	return info, nil
}

type archiveNode struct {
	merge          *mergeNames
	dir, final, id string
	entries        int
	parent, depth  int
	children       map[string]string
	meta           SessionMeta
}
type archiveTree []archiveNode

func inspectArchive(ctx context.Context, dir, id string, export bool) (archiveTree, error) {
	var tree archiveTree
	seen := make(map[string]bool)
	var visit func(string, string, int, int) error
	visit = func(dir, expected string, parent, depth int) error {
		if depth > maxChildNesting || len(tree) >= 256 {
			return ErrArchiveLimit
		}
		var meta SessionMeta
		raw, err := os.ReadFile(filepath.Join(dir, sessionMetaFile))
		if err != nil {
			return ErrArchiveInvalid
		}
		if err := checkArchiveJSON(ctx, raw); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &meta); err != nil || ValidateFolderSessionID(meta.ID) != nil || seen[meta.ID] || expected != "" && expected != meta.ID {
			return ErrArchiveInvalid
		}
		if parent < 0 && (meta.SubagentRun || meta.ParentSessionID != "" || meta.SchedulerRun) {
			return ErrArchiveInvalid
		}
		seen[meta.ID] = true
		node := archiveNode{dir: dir, id: meta.ID, parent: parent, depth: depth, meta: meta}
		if parent >= 0 {
			node.meta = SessionMeta{ID: meta.ID, CWD: meta.CWD, SelectedModelID: meta.SelectedModelID}
		}
		if !export {
			node.id = NewSessionID()
		}
		index := len(tree)
		tree = append(tree, node)
		children := filepath.Join(dir, ChildSessionsDirName)
		entries, err := os.ReadDir(children)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, child := range entries {
			if !child.IsDir() {
				return ErrArchiveInvalid
			}
			if err := visit(filepath.Join(children, child.Name()), child.Name(), index, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	err := visit(dir, id, -1, 0)
	return tree, err
}

func (tree archiveTree) info(manifest archiveManifest, size int64) ArchiveInfo {
	m := tree[0].meta
	title := m.TitlePinned
	if title == "" {
		title = m.Title
	}
	return ArchiveInfo{
		ID: m.ID, Title: title, Tags: NormalizeTags(m.Tags), CWD: m.CWD, Model: m.SelectedModelID,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt, Files: len(manifest.Files), Entries: tree[0].entries, Bytes: size,
		Excluded: manifest.Excluded, Dependencies: manifest.Dependencies, ModelAvailable: true,
	}
}

func (tree archiveTree) prepare(ctx context.Context, dest *ArchiveDestination, store *FileStore, files []archiveEntry) error {
	return tree.prepareWithIDs(ctx, dest, store, files, make(map[string]string, len(tree)))
}

func (tree archiveTree) prepareWithIDs(ctx context.Context, dest *ArchiveDestination, store *FileStore, files []archiveEntry, ids map[string]string) error {
	remaining := int64(archiveBytes)
	for _, f := range files {
		remaining -= f.Size
	}
	for i, n := range tree {
		ids[n.meta.ID] = n.id
		if n.parent >= 0 {
			parent := &tree[n.parent]
			if parent.children == nil {
				parent.children = make(map[string]string)
			}
			parent.children[n.meta.ID] = n.id
			if dest != nil {
				tree[i].final = filepath.Join(parent.final, ChildSessionsDirName, n.id)
			}
		}
	}
	// Children move first, while their parent's staging path is still valid.
	for i := len(tree) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := tree[i]
		b := portableBinding{
			merge: n.merge,
			ID:    n.id, IDs: ids, Children: n.children, Depth: n.depth, entries: &tree[i].entries,
			Export: dest == nil, CWD: n.meta.CWD, FinalDir: n.final, remaining: &remaining,
		}
		if n.parent >= 0 {
			b.ParentID = tree[n.parent].id
			b.parentMerge = tree[n.parent].merge
		}
		if dest != nil {
			b.CWD, b.Group, b.Model = dest.CWD, dest.Group, dest.Model
			if n.parent >= 0 && slices.Contains(dest.Models, n.meta.SelectedModelID) {
				b.Model = n.meta.SelectedModelID
			}
		}
		if err := portableContent(ctx, n.dir, b); err != nil {
			if errors.Is(err, ErrSessionTurnBusy) || errors.Is(err, ErrArchiveLimit) || ctx.Err() != nil {
				return err
			}
			return fmt.Errorf("%w: %w", ErrArchiveInvalid, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if dest == nil || dest.Preview {
			continue
		}
		if err := store.ensureLayoutAt(n.id, n.dir); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(n.dir, importedMarker), nil, 0600); err != nil {
			return err
		}
		if err := ensureSearchSidecar(ctx, filepath.Join(n.dir, messagesFile)); err != nil {
			return err
		}
		if n.parent >= 0 {
			if err := os.Rename(n.dir, filepath.Join(filepath.Dir(n.dir), n.id)); err != nil {
				return err
			}
		}
	}
	return nil
}
