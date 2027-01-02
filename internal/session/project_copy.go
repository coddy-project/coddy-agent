package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

const projectCopyOwner = ".coddy-owner"

var ErrProjectCopyUnmanaged = errors.New("not an app-owned project copy")

type ProjectCopyPreview struct {
	Revision string `json:"revision"`
	Roots    int    `json:"roots"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Chats    int    `json:"chats"`
	Shared   int    `json:"shared"`
	Location string `json:"location"`
}

func projectCopyRoots(parent string, g workspace.Group) ([]string, error) {
	token := filepath.Base(parent)
	if !filepath.IsAbs(parent) || filepath.Clean(parent) != parent || filepath.Base(filepath.Dir(parent)) != projectCopies || parent != CanonicalWorkspacePath(parent) || len(token) != 26 || strings.Trim(token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" || g.ID == "" {
		return nil, ErrProjectCopyUnmanaged
	}
	roots := []string{filepath.Join(parent, "main")}
	for i, f := range g.Folders {
		path := filepath.Join(parent, projectRootName(i+1))
		if f.Path != path || f.Branch != "" {
			return nil, ErrProjectCopyUnmanaged
		}
		roots = append(roots, path)
	}
	return roots, nil
}

func markProjectCopy(parent string, g workspace.Group) error {
	roots, err := projectCopyRoots(parent, g)
	if err != nil {
		return err
	}
	record := projectCopyIdentity(g.ID, roots)
	f, err := os.OpenFile(filepath.Join(parent, projectCopyOwner), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, record)
	return errors.Join(err, f.Close())
}

func projectCopyIdentity(id string, roots []string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id+"\x00"+strings.Join(roots, "\x00"))))
}

func openProjectCopy(home, cwd string, g workspace.Group) (*os.Root, []string, error) {
	parent := filepath.Dir(cwd)
	roots, err := projectCopyRoots(parent, g)
	if err != nil || cwd != filepath.Join(parent, "main") || filepath.Dir(parent) != filepath.Join(CanonicalWorkspacePath(home), projectCopies) {
		return nil, nil, ErrProjectCopyUnmanaged
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = root.Close()
		}
	}()
	want := projectCopyIdentity(g.ID, roots)
	f, err := gitws.OpenRegularIn(root, projectCopyOwner)
	if err != nil {
		return nil, nil, ErrProjectCopyUnmanaged
	}
	data, readErr := io.ReadAll(io.LimitReader(f, int64(len(want)+1)))
	if err := errors.Join(readErr, f.Close()); err != nil {
		return nil, nil, err
	}
	if string(data) != want {
		return nil, nil, ErrProjectCopyUnmanaged
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, nil, err
	}
	if len(entries) != len(roots)+1 {
		return nil, nil, ErrProjectCopyUnmanaged
	}
	for _, path := range roots {
		info, err := root.Lstat(filepath.Base(path))
		if err != nil {
			return nil, nil, err
		}
		if !info.IsDir() {
			return nil, nil, ErrProjectCopyUnmanaged
		}
	}
	ok = true
	return root, roots, nil
}

func (m *Manager) ForgetProjectCopy(ctx context.Context, id, revision string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	home := m.Cfg().Paths.Home
	return workspace.ForgetVerifiedCopy(home, id, revision, func(cwd string, g workspace.Group) error {
		root, _, err := openProjectCopy(home, cwd, g)
		if err != nil {
			return err
		}
		return errors.Join(root.Close(), ctx.Err())
	})
}

func (m *Manager) PreviewProjectCopy(ctx context.Context, id string) (ProjectCopyPreview, error) {
	var p ProjectCopyPreview
	home := m.Cfg().Paths.Home
	type projectReference struct {
		cwd   string
		group workspace.Group
	}
	var cwd string
	var g workspace.Group
	matches := 0
	var others []projectReference
	err := workspace.VisitProjectReferences(ctx, home, func(other, path string, group workspace.Group) {
		if other == id {
			matches++
			cwd, g = path, group
			return
		}
		others = append(others, projectReference{path, group})
	})
	if err != nil {
		return p, err
	}
	if id == "" || matches != 1 || cwd == "" {
		return p, os.ErrNotExist
	}
	root, roots, err := openProjectCopy(home, cwd, g)
	if err != nil {
		return p, err
	}
	defer func() { _ = root.Close() }()
	p.Roots = len(roots)
	p.Location = filepath.Dir(cwd)
	visited := 0
	for _, path := range roots {
		if err := fs.WalkDir(root.FS(), filepath.Base(path), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			visited++
			if visited > archiveFiles {
				return ErrArchiveLimit
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				return ErrProjectCopyUnmanaged
			}
			if !info.IsDir() {
				p.Files++
				if info.Size() < 0 || info.Size() > archiveBytes-p.Bytes {
					return ErrArchiveLimit
				}
				p.Bytes += info.Size()
			}
			return nil
		}); err != nil {
			return p, err
		}
	}
	for _, other := range others {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if projectCopyReferences(roots, other.cwd, nil, &other.group) {
			p.Shared++
		}
	}
	if m.store == nil || m.store.Root == "" {
		return p, ErrArchiveDestination
	}
	seen := map[string]bool{}
	if err := scanProjectCopyChats(ctx, m.store.Root, roots, seen); err != nil {
		return p, err
	}
	m.mu.RLock()
	live := maps.Clone(m.sessions)
	m.mu.RUnlock()
	for id, s := range live {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if projectCopyReferences(roots, s.GetCWD(), s.AdditionalDirectoriesForPersist(), s.groupSnapshot()) {
			seen[id] = true
		}
	}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	latestPath, latest, err := workspace.LookupProject(home, id, cwd)
	if err != nil {
		return p, err
	}
	if latestPath != cwd || latest.Revision != g.Revision {
		return p, ErrProjectConflict
	}

	p.Chats = len(seen)
	p.Revision = g.Revision
	return p, nil
}

func projectCopyReferences(roots []string, cwd string, extra []string, g *workspace.Group) bool {
	paths := append([]string{cwd}, extra...)
	if g != nil {
		for _, f := range g.Folders {
			paths = append(paths, f.Path)
		}
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		clean, canonical := filepath.Clean(p), CanonicalWorkspacePath(p)
		for _, root := range roots {
			for _, a := range [...]string{clean, canonical} {
				if withinProject(root, a) || withinProject(a, root) {
					return true
				}
			}
		}
	}
	return false
}

func scanProjectCopyChats(ctx context.Context, dir string, roots []string, seen map[string]bool) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := d.Name()
		if ValidateFolderSessionID(id) != nil {
			continue
		}
		if !d.IsDir() {
			return ErrArchiveDestination
		}
		bundle := filepath.Join(dir, id)
		meta, err := warmReadMeta(ctx, bundle)
		if err != nil {
			return err
		}
		if meta.ID != id {
			return ErrArchiveDestination
		}
		if projectCopyReferences(roots, meta.CWD, meta.AdditionalDirectories, meta.WorkspaceGroup) {
			seen[id] = true
		}
		children := filepath.Join(bundle, "subagents")
		if info, err := os.Lstat(children); err == nil {
			if !info.IsDir() {
				return ErrArchiveDestination
			}
			if err := scanProjectCopyChats(ctx, children, roots, seen); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
