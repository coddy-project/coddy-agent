package session

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

type projectExport struct {
	info     ProjectArchiveInfo
	manifest projectManifest
	opts     ProjectExportOptions
	writer   *zip.Writer
	blobs    map[string]bool
	names    projectNames
	observed map[string]os.FileInfo
	private  []string
}

// ExportProjectArchive only accepts a saved project identity. Path is a hint
// for legacy records, never an independent source of folders to download.
// Write to private staging: a failed review invalidates all bytes written to out.
func (m *Manager) ExportProjectArchive(ctx context.Context, id string, opts ProjectExportOptions, out io.Writer) (ProjectArchiveInfo, error) {
	x := projectExport{opts: opts, blobs: map[string]bool{}, names: projectNames{}, observed: map[string]os.FileInfo{}}
	if err := ctx.Err(); err != nil {
		return x.info, err
	}
	home := m.Cfg().Paths.Home
	cwd, g, err := workspace.LookupProject(home, id, opts.Path)
	if err != nil {
		return x.info, err
	}
	x.info.Kind = "project"
	if opts.Source {
		x.info.Kind = "source"
	}
	x.info.setRoots(cwd, g)
	x.private = []string{CanonicalWorkspacePath(home)}
	if m.store != nil && m.store.Root != "" {
		x.private = append(x.private, CanonicalWorkspacePath(m.store.Root))
	}
	if out != nil {
		if opts.Review == "" {
			return x.info, ErrProjectConflict
		}
		x.writer = zip.NewWriter(out)
	}
	for i, r := range x.info.Roots {
		if !filepath.IsAbs(r.Path) || !groupPathAvailable(r.Path) || x.protected(r.Path, true) {
			x.info.Blocked = append(x.info.Blocked, r.Name+": folder unavailable or private")
		} else if i > 0 && g.Folders[i-1].Branch != "" {
			x.info.Blocked = append(x.info.Blocked, r.Name+": select the checked-out folder directly")
		}
	}
	if len(x.info.Blocked) == 0 {
		g, err = workspace.Validate(cwd, g)
		if err != nil {
			return x.info, ErrArchiveDestination
		}
		x.info.setRoots(cwd, g)
		x.manifest = projectManifest{Format: projectFormat, Version: projectVersion, Group: x.portableGroup(g)}
		for i, r := range x.info.Roots {
			if err := x.folder(ctx, i, r); err != nil {
				return x.info, err
			}
		}
		if !opts.Source {
			if err := x.sessions(ctx, m); err != nil {
				return x.info, err
			}
		} else if len(x.manifest.Files) == 0 {
			x.info.Blocked = append(x.info.Blocked, "No source files or folders remain after exclusions")
		}
	}
	if len(x.info.Blocked) > 0 {
		if out != nil {
			return x.info, ErrProjectConflict
		}
		return x.info, nil
	}
	if err := x.unchanged(ctx, home, g); err != nil {
		return x.info, err
	}
	x.manifest.Excluded, x.manifest.Warnings = x.info.Excluded, x.info.Warnings
	data, err := json.Marshal(x.manifest)
	if err != nil {
		return x.info, err
	}
	if len(data) > archiveManifestBytes {
		return x.info, ErrArchiveLimit
	}
	if err := checkArchiveJSON(ctx, data); err != nil {
		return x.info, err
	}
	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "%s\x00%s\x00%s\x00%t\x00", id, g.Revision, x.info.Kind, opts.Dotfiles)
	_, _ = hash.Write(data)
	x.info.Review = hex.EncodeToString(hash.Sum(nil))
	x.info.RequiredBytes = x.info.Bytes + int64(len(data))
	if out == nil {
		return x.info, nil
	}
	if opts.Review != x.info.Review {
		return x.info, ErrProjectConflict
	}
	if !opts.Source {
		w, err := x.writer.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Store})
		if err != nil {
			return x.info, err
		}
		if _, err = w.Write(data); err != nil {
			return x.info, err
		}
	}
	return x.info, x.writer.Close()
}

func withinProject(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func (x *projectExport) protected(path string, top bool) bool {
	if top {
		check := path
		if relative, err := filepath.Rel(filepath.Join(x.private[0], projectCopies), path); err == nil && filepath.IsLocal(relative) {
			check = relative
		}
		if private, _ := projectExcluded(filepath.ToSlash(check), true); private || filepath.Dir(path) == path {
			return true
		}
		if userHome, err := os.UserHomeDir(); err == nil && SameWorkspacePath(path, userHome) {
			return true
		}
	}
	for i, dir := range x.private {
		if !withinProject(dir, path) {
			continue
		}
		if i == 0 {
			base := filepath.Join(dir, projectCopies)
			if rel, err := filepath.Rel(base, path); err == nil && filepath.IsLocal(rel) && strings.ContainsRune(rel, filepath.Separator) {
				continue
			}
		}
		return true
	}
	return false
}

func (x *projectExport) portableGroup(g workspace.Group) workspace.Group {
	result := workspace.Group{Name: g.Name, Description: g.Description, DependsOn: g.DependsOn}
	for _, f := range g.Folders {
		// Match the recorded path against authorized canonical roots without
		// following a link that may have replaced a historical folder.
		path := filepath.Clean(f.Path)
		i := slices.IndexFunc(x.info.Roots, func(r ProjectArchiveRoot) bool {
			return r.Path == path || caseInsensitivePaths && strings.EqualFold(r.Path, path)
		})
		if i < 1 {
			x.info.Warnings = append(x.info.Warnings, "Removed folder: "+f.Name)
			continue
		}
		f.Path = projectRootName(i)
		f.Branch, f.MCPTools = "", nil
		result.Folders = append(result.Folders, f)
	}
	return result
}

func projectEntryInfo(root *os.Root, name string, d fs.DirEntry) (os.FileInfo, error) {
	listed, err := d.Info()
	if err != nil || !d.IsDir() || name == "" {
		return listed, err
	}
	// NTFS can cache an older last-write time in the parent directory's
	// listing. Pin the current metadata before walking the same directory.
	current, err := root.Lstat(filepath.FromSlash(name))
	if err != nil || !current.IsDir() || !os.SameFile(listed, current) {
		return nil, ErrProjectConflict
	}
	return current, nil
}

func (x *projectExport) folder(ctx context.Context, index int, r ProjectArchiveRoot) error {
	root, err := os.OpenRoot(r.Path)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	prefix := projectRootName(index) + "/"
	if x.opts.Source && len(x.info.Roots) == 1 {
		prefix = ""
	}
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(x.info.Excluded)+len(x.observed) > archiveFiles*2 {
			return ErrArchiveLimit
		}
		local := filepath.Join(r.Path, filepath.FromSlash(name))
		if name == "." {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			x.observed[local] = fi
			if !x.opts.Source || prefix == "" {
				return nil
			}
			name = ""
		}
		path := strings.TrimSuffix(prefix+name, "/")
		if name != "" && r.Access == "instructions" && (d.IsDir() || !projectInstructions(name)) {
			// The preview is not permission to enumerate the rest of this folder.
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		skip, sensitive := projectExcluded(name, !x.opts.Source || x.opts.Dotfiles)
		if skip || x.protected(local, false) || d.Type()&os.ModeSymlink != 0 {
			x.info.Excluded = append(x.info.Excluded, path)
			if sensitive {
				x.info.Sensitive = append(x.info.Sensitive, path)
			}
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err := x.names.add(path, d.IsDir()); err != nil {
			return err
		}
		fi, err := projectEntryInfo(root, name, d)
		if err != nil {
			return err
		}
		x.observed[local] = fi
		e := projectFile{archiveEntry: archiveEntry{Path: path}, Directory: d.IsDir()}
		if d.IsDir() {
			if x.opts.Source && x.writer != nil {
				if _, err := x.writer.Create(path + "/"); err != nil {
					return err
				}
			}
		} else {
			if !fi.Mode().IsRegular() {
				return ErrArchiveInvalid
			}
			e.Executable = fi.Mode().Perm()&0100 != 0
			if err := x.payload(ctx, root, name, fi, &e.archiveEntry, e.Executable); err != nil {
				return err
			}
		}
		x.manifest.Files = append(x.manifest.Files, e)
		if len(x.manifest.Files) > archiveFiles {
			return ErrArchiveLimit
		}
		return nil
	})
}

func (x *projectExport) payload(ctx context.Context, root *os.Root, name string, fi os.FileInfo, e *archiveEntry, exec bool) error {
	e.Size = fi.Size()
	if err := x.info.count(e.Size); err != nil {
		return err
	}
	f, err := gitws.OpenRegularIn(root, filepath.FromSlash(name))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if actual, err := f.Stat(); err != nil || !os.SameFile(actual, fi) {
		return ErrProjectConflict
	}
	copyTo := func(w io.Writer) (string, error) {
		digest := sha256.New()
		n, err := io.Copy(io.MultiWriter(w, digest), io.LimitReader(searchContextReader{ctx, f}, e.Size+1))
		if err != nil {
			return "", err
		}
		if n != e.Size {
			return "", ErrProjectConflict
		}
		return hex.EncodeToString(digest.Sum(nil)), nil
	}
	if x.writer == nil || !x.opts.Source {
		e.SHA256, err = copyTo(io.Discard)
		if err != nil || x.writer == nil || x.blobs[e.SHA256] {
			return err
		}
		x.blobs[e.SHA256] = true
		if _, err = f.Seek(0, 0); err != nil {
			return err
		}
	}
	h := zip.FileHeader{Name: "blobs/" + e.SHA256, Method: zip.Store}
	h.SetMode(0600)
	if x.opts.Source {
		h.Name = e.Path
		if exec {
			h.SetMode(0700)
		}
	}
	w, err := x.writer.CreateHeader(&h)
	if err != nil {
		return err
	}
	sum, err := copyTo(w)
	if err != nil {
		return err
	}
	if !x.opts.Source && sum != e.SHA256 {
		return ErrProjectConflict
	}
	e.SHA256 = sum
	return nil
}

func (x *projectExport) unchanged(ctx context.Context, home string, g workspace.Group) error {
	for path, before := range x.observed {
		if err := ctx.Err(); err != nil {
			return err
		}
		now, err := os.Lstat(path)
		if err != nil || !os.SameFile(before, now) || before.Size() != now.Size() || before.Mode() != now.Mode() || !before.ModTime().Equal(now.ModTime()) {
			return ErrProjectConflict
		}
	}
	_, current, err := workspace.LookupProject(home, g.ID, x.info.CWD)
	if err != nil || current.Revision != g.Revision {
		return ErrProjectConflict
	}
	return nil
}

// Membership comes from persisted IDs, not the current History page or cwd.
func (x *projectExport) members(ctx context.Context, m *Manager, report bool) ([]string, error) {
	if m.store == nil || m.store.Root == "" {
		return nil, ErrArchiveDestination
	}
	entries, err := os.ReadDir(m.store.Root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := entry.Name()
		if !entry.IsDir() || ValidateFolderSessionID(id) != nil {
			continue
		}
		meta, err := warmReadMeta(ctx, m.store.SessionPath(id))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || meta.ID != id {
			if report {
				x.info.Blocked = append(x.info.Blocked, "Unreadable chat metadata: "+id)
			}
			continue
		}
		g := meta.WorkspaceGroup
		if g == nil || meta.IsSubagentRun() || meta.ExcludedFromComposerSessionList(id) {
			continue
		}
		if g.ID == "" {
			if report && SameWorkspacePath(meta.CWD, x.info.CWD) {
				x.info.Warnings = append(x.info.Warnings, "Skipped legacy chat without a project ID: "+id)
			}
			continue
		}
		if g.ID == x.info.ID {
			ids = append(ids, id)
		}
		if len(ids)+len(x.info.Blocked)+len(x.info.Warnings) > archiveFiles {
			return nil, ErrArchiveLimit
		}
	}
	return ids, nil
}

func (x *projectExport) sessions(ctx context.Context, m *Manager) error {
	members, err := x.members(ctx, m, true)
	if err != nil || len(members) == 0 {
		return err
	}
	stage, err := os.MkdirTemp(m.store.Root, ".project-export-")
	if err != nil {
		return err
	}
	defer m.removeArchiveStage(stage)
	var trees []projectTree
	var budget int64
	for _, id := range members {
		bundle, err := x.snapshotChat(ctx, m, stage, id)
		if errors.Is(err, ErrSessionTurnBusy) {
			x.info.Blocked = append(x.info.Blocked, "Busy chat: "+id)
			continue
		}
		if err != nil {
			return err
		}
		for _, f := range bundle.files {
			budget += f.Size
		}
		if budget+x.info.Bytes > archiveBytes {
			return ErrArchiveLimit
		}
		trees = append(trees, bundle)
	}
	ids, err := collectProjectIDs(ctx, trees)
	if err != nil {
		return err
	}
	for _, t := range trees {
		meta := t.tree[0].meta
		bundle := projectBundle{ID: meta.ID, Group: x.portableGroup(*meta.WorkspaceGroup), Files: t.files}
		for i := range t.tree {
			t.tree[i].meta.CWD = ""
		}
		if err := t.tree.prepareWithIDs(ctx, nil, m.store, bundle.Files, ids); err != nil {
			return err
		}
		if err := x.chatFiles(ctx, t.tree[0].dir, bundle.Files); err != nil {
			return err
		}
		x.manifest.Chats = append(x.manifest.Chats, bundle)
		x.info.addChat(meta)
	}
	again, err := x.members(ctx, m, false)
	if err != nil {
		return err
	}
	if !slices.Equal(members, again) {
		return ErrProjectConflict
	}
	return nil
}

func (x *projectExport) snapshotChat(ctx context.Context, m *Manager, stage, id string) (projectTree, error) {
	var result projectTree
	path := m.store.SessionPath(id)
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		return result, ErrProjectConflict
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return result, err
	}
	defer func() { _ = root.Close() }()
	if current, err := root.Stat("."); err != nil || !os.SameFile(fi, current) {
		return result, ErrProjectConflict
	}
	dir := filepath.Join(stage, id)
	var unit archiveManifest
	if err := m.snapshotArchive(ctx, root, dir, &unit, false); err != nil {
		return result, err
	}
	for _, e := range unit.Files {
		name := filepath.FromSlash(strings.TrimPrefix(e.Path, "session/"))
		stat, err := root.Lstat(name)
		if err != nil {
			return result, err
		}
		x.observed[filepath.Join(path, name)] = stat
	}
	for _, p := range unit.Excluded {
		if len(x.info.Excluded) > archiveFiles {
			return result, ErrArchiveLimit
		}
		x.info.Excluded = append(x.info.Excluded, id+"/"+p)
	}
	tree, err := inspectArchive(ctx, dir, id, true)
	if err != nil {
		return result, err
	}
	if g := tree[0].meta.WorkspaceGroup; g == nil || g.ID != x.info.ID {
		return result, ErrProjectConflict
	}
	return projectTree{tree: tree, files: unit.Files}, nil
}

func (x *projectExport) chatFiles(ctx context.Context, dir string, files []archiveEntry) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	var budget archiveBudget
	for i := range files {
		e := &files[i]
		name := strings.TrimPrefix(e.Path, "session/")
		fi, err := root.Lstat(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		if err := budget.add(name, fi.Size()); err != nil {
			return err
		}
		if err := x.payload(ctx, root, name, fi, e, false); err != nil {
			return err
		}
	}
	return nil
}
