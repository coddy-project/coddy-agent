package session

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// Imported roots are siblings, never children of the writable main folder.
// A name from a ZIP is only a display label. No source path chooses a target.
func (m *Manager) ImportProjectArchive(ctx context.Context, src io.Reader, opts ProjectImportOptions) (ProjectArchiveInfo, error) {
	var p projectImport
	err := p.restore(ctx, m, src, opts)
	return p.info, err
}

func (p *projectImport) restore(ctx context.Context, m *Manager, src io.Reader, opts ProjectImportOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	home := m.Cfg().Paths.Home
	if !filepath.IsAbs(home) || m.store == nil || m.store.Root == "" {
		return ErrArchiveDestination
	}
	// Resolve aliases (including Windows short names) only after home exists.
	// The project-copies directory itself must still pass the no-link check.
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	base := filepath.Join(CanonicalWorkspacePath(home), projectCopies)
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	if !groupPathAvailable(base) {
		return ErrArchiveDestination
	}
	stage, err := os.MkdirTemp(base, ".import-")
	if err != nil {
		return err
	}
	defer m.removeArchiveStage(stage)
	f, err := os.CreateTemp(stage, "upload-*")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	n, err := io.Copy(f, io.LimitReader(searchContextReader{ctx, src}, archiveWireBytes+1))
	if err != nil {
		return err
	}
	if n > archiveWireBytes {
		return ErrArchiveLimit
	}
	if err := p.index(ctx, f, n); err != nil {
		return err
	}
	if p.info.Kind == "session" {
		if !opts.Preview {
			return ErrArchiveInvalid
		}
		_, _, err := readArchiveIndex(ctx, f, n, make(map[string]*zip.File))
		return err
	}
	if opts.Name != "" {
		p.manifest.Group.Name = strings.TrimSpace(opts.Name)
	}
	if !projectNameOK(p.manifest.Group.Name) {
		return ErrArchiveDestination
	}
	p.info.Name = p.manifest.Group.Name
	if err := p.checkName(home); err != nil {
		return err
	}
	if p.info.Conflict && !opts.Preview {
		return ErrProjectConflict
	}
	if err := os.MkdirAll(m.store.Root, 0700); err != nil {
		return err
	}
	chats, err := os.MkdirTemp(m.store.Root, ".project-import-")
	if err != nil {
		return err
	}
	defer m.removeArchiveStage(chats)
	// The upload already occupies n bytes. Leave room for rewritten JSON,
	// search indexes and the directory entries of many small files.
	need := p.info.Bytes + 2*(p.info.Bytes-p.sources) + int64(len(p.manifest.Files)+p.info.Files)*4096
	p.info.RequiredBytes = n + need
	for _, check := range []struct {
		path  string
		bytes int64
	}{{stage, need}, {chats, need - p.sources}} {
		if free, _, err := platform.DiskFree(check.path); err == nil && check.bytes > 0 && free < uint64(check.bytes) {
			return syscall.ENOSPC
		}
	}
	work := filepath.Join(stage, "sources")
	if err := os.Mkdir(work, 0700); err != nil {
		return err
	}
	group, err := p.extractSources(ctx, work)
	if err != nil {
		return err
	}
	var trees []projectTree
	for _, bundle := range p.manifest.Chats {
		t, err := p.extractChat(ctx, chats, bundle)
		if err != nil {
			return err
		}
		trees = append(trees, t)
	}
	ids, err := collectProjectIDs(ctx, trees)
	if err != nil {
		return err
	}
	dest, err := m.ArchiveImportDestination(ctx, filepath.Join(work, "main"), "")
	if err != nil {
		return err
	}
	if opts.Model != "" && !slices.Contains(dest.Models, opts.Model) {
		return ErrArchiveModel
	}
	if opts.Preview {
		// Use the proposed parent, not a transient and immediately deleted
		// staging path, when describing the destination in the client.
		p.info.setRoots(filepath.Join(base, "<new>", "main"), projectAt(group, filepath.Join(base, "<new>")))
		dest.Preview = true
		return p.prepareChats(ctx, m, group, trees, ids, dest, opts.Model)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.publish(ctx, m, work, base, group, trees, ids, dest, opts.Model)
}

func (p *projectImport) checkName(home string) error {
	groups, err := workspace.ListGroups(home)
	if err != nil {
		return err
	}
	name := foldedProjectName(p.info.Name)
	p.info.Conflict = slices.ContainsFunc(groups, func(g workspace.GroupIdentity) bool { return foldedProjectName(g.Name) == name })
	return nil
}

func projectAt(g workspace.Group, parent string) workspace.Group {
	g.Folders = slices.Clone(g.Folders)
	for i := range g.Folders {
		g.Folders[i].Path = filepath.Join(parent, projectRootName(i+1))
	}
	return g
}

func (p *projectImport) publish(ctx context.Context, m *Manager, work, base string, g workspace.Group, trees []projectTree, ids map[string]string, dest ArchiveDestination, model string) (err error) {
	home := m.Cfg().Paths.Home
	if err := ctx.Err(); err != nil {
		return err
	}
	root := filepath.Join(base, rand.Text())
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return ErrProjectConflict
	}
	if err := os.Rename(work, root); err != nil {
		return err
	}
	var published []string
	defer func() {
		if err != nil {
			for _, path := range published {
				m.removeArchiveStage(path)
			}
			m.removeArchiveStage(root)
		}
	}()
	dest.CWD = filepath.Join(root, "main")
	saved, err := workspace.CreateWithSessions(home, dest.CWD, projectAt(g, root), func(group workspace.Group) error {
		// The preview is advisory. Recheck under the registry write lock so
		// another process cannot claim the name while we publish the chats.
		if err := p.checkName(home); err != nil {
			return err
		}
		if p.info.Conflict {
			return ErrProjectConflict
		}
		if err := markProjectCopy(root, group); err != nil {
			return err
		}
		if err := p.prepareChats(ctx, m, group, trees, ids, dest, model); err != nil {
			return err
		}
		for _, t := range trees {
			if err := ctx.Err(); err != nil {
				return err
			}
			root := t.tree[0]
			if _, err := os.Lstat(root.final); !os.IsNotExist(err) {
				return ErrProjectConflict
			}
			if err := os.Rename(root.dir, root.final); err != nil {
				return err
			}
			published = append(published, root.final)
		}
		return ctx.Err()
	})
	if err != nil {
		var invalid *workspace.InvalidDefinition
		if errors.As(err, &invalid) || errors.Is(err, workspace.ErrDefinitionTooLarge) {
			return ErrArchiveInvalid
		}
		return err
	}
	p.info.setRoots(dest.CWD, saved)
	p.info.Group = &saved
	return nil
}

func (p *projectImport) prepareChats(ctx context.Context, m *Manager, g workspace.Group, trees []projectTree, ids map[string]string, dest ArchiveDestination, model string) error {
	for i, t := range trees {
		root := &t.tree[0]
		final, err := filepath.Abs(m.store.SessionPath(root.id))
		if err != nil {
			return err
		}
		root.final = final
		group, err := projectChatGroup(dest.CWD, g, p.manifest.Chats[i].Group)
		if err != nil {
			return err
		}
		dest.Group = &group
		dest.Model = model
		if dest.Model == "" {
			dest.Model = root.meta.SelectedModelID
			if !slices.Contains(dest.Models, dest.Model) {
				if dest.Model != "" {
					p.info.Warnings = append(p.info.Warnings, "Unavailable model: "+dest.Model)
				}
				dest.Model = dest.DefaultModel
			}
		}
		if err := t.tree.prepareWithIDs(ctx, &dest, m.store, t.files, ids); err != nil {
			return err
		}
		id := root.id
		if dest.Preview {
			id = root.meta.ID
		}
		p.info.SessionIDs = append(p.info.SessionIDs, id)
	}
	return ctx.Err()
}

// Keep a chat's narrower snapshot at the new revision. Never let a historic
// alias or a path from the archive add a root or a live MCP tool grant.
func projectChatGroup(cwd string, current, old workspace.Group) (workspace.Group, error) {
	group := workspace.Group{ID: current.ID, Revision: current.Revision, Name: current.Name, Description: old.Description, DependsOn: old.DependsOn}
	levels := map[string]int{"instructions": 1, "read_only": 2, "workspace": 3}
	known := map[string]bool{"main": true}
	for _, folder := range old.Folders {
		index := slices.IndexFunc(current.Folders, func(f workspace.Folder) bool { return filepath.Base(f.Path) == folder.Path })
		if index < 0 || folder.Branch != "" || len(folder.MCPTools) != 0 {
			return group, ErrArchiveInvalid
		}
		limit := current.Folders[index]
		folder.Path = limit.Path
		if levels[folder.Access] > levels[limit.Access] {
			folder.Access = limit.Access
		}
		if limit.Instructions == "off" || limit.Instructions == "on_demand" && folder.Instructions == "startup" {
			folder.Instructions = limit.Instructions
		}
		group.Folders = append(group.Folders, folder)
		known[strings.ToLower(folder.Name)] = true
	}
	prune := func(deps []string) []string {
		return slices.DeleteFunc(slices.Clone(deps), func(d string) bool { return !known[strings.ToLower(d)] })
	}
	group.DependsOn = prune(group.DependsOn)
	for i, f := range group.Folders {
		group.Folders[i].DependsOn = prune(f.DependsOn)
	}
	group, err := workspace.Validate(cwd, group)
	if err != nil {
		return group, ErrArchiveInvalid
	}
	return group, nil
}
