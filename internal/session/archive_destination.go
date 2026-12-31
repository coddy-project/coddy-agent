package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// ErrArchiveDestination identifies an invalid user-supplied project or folder.
var ErrArchiveDestination = errors.New("invalid archive destination")

func archiveDestinationDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("destination folder must be absolute: %s", path)
	}
	path = filepath.Clean(path)
	fi, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("destination folder %s: %w", path, err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("destination is not a folder: %s", path)
	}
	return path, nil
}

// ArchiveImportDestination resolves an operator-selected project or folder.
func (m *Manager) ArchiveImportDestination(ctx context.Context, base, project string) (ArchiveDestination, error) {
	var dest ArchiveDestination
	if err := ctx.Err(); err != nil {
		return dest, err
	}
	if filepath.IsAbs(base) {
		base = filepath.Clean(base)
	}
	var err error
	cfg := m.Cfg()
	if cfg == nil {
		return dest, fmt.Errorf("configuration unavailable")
	}
	for _, model := range cfg.ChatModels() {
		dest.Models = append(dest.Models, model.Model)
	}
	def := ResolveModelID(cfg, "")
	if slices.Contains(dest.Models, def) {
		dest.DefaultModel = def
	}
	if dest.DefaultModel == "" && len(dest.Models) > 0 {
		dest.DefaultModel = dest.Models[0]
	}
	if project == "" {
		dest.CWD, err = archiveDestinationDirectory(base)
		return dest, err
	}
	explicit := filepath.IsAbs(project) || strings.ContainsAny(project, `/\`) || project == "." || project == ".."
	if !explicit {
		matches, hint, err := workspace.FindGroupsByName(cfg.Paths.Home, project)
		if err != nil {
			return dest, err
		}
		if err := ctx.Err(); err != nil {
			return dest, err
		}
		if len(matches) > 1 {
			return dest, fmt.Errorf("%w: multiple saved projects named %q; choose a folder using ./path", ErrArchiveDestination, project)
		}
		if len(matches) == 1 {
			candidates := []string{hint}
			if filepath.IsAbs(base) {
				candidates = append(candidates, base, filepath.Join(base, project))
			}
			resolve := func(candidates []string) bool {
				for _, cwd := range candidates {
					if ctx.Err() != nil {
						return false
					}
					if cwd == "" {
						continue
					}
					cwd, err := archiveDestinationDirectory(cwd)
					if err != nil {
						continue
					}
					g, err := workspace.LoadForEdit(cfg.Paths.Home, cwd)
					if err == nil && g.Revision != "" && g.ID == matches[0].ID {
						dest.CWD, dest.Group = cwd, &g
						return true
					}
				}
				return false
			}
			if resolve(candidates) {
				return dest, nil
			}
			if err := ctx.Err(); err != nil {
				return dest, err
			}
			if m.store != nil {
				rows, err := m.store.ListSnapshots("", true)
				if err != nil {
					return dest, err
				}
				if err := ctx.Err(); err != nil {
					return dest, err
				}
				candidates = nil
				for _, row := range rows {
					if err := ctx.Err(); err != nil {
						return dest, err
					}
					if row.WorkspaceGroupID == matches[0].ID || row.WorkspaceGroupName == project {
						candidates = append(candidates, row.CWD)
					}
				}
				if resolve(candidates) {
					return dest, nil
				}
				if err := ctx.Err(); err != nil {
					return dest, err
				}
			}
			return dest, fmt.Errorf("%w: saved project %q folder unavailable; choose an existing folder using ./path", ErrArchiveDestination, project)
		}
	}
	path := project
	if !filepath.IsAbs(path) {
		if !filepath.IsAbs(base) {
			return dest, fmt.Errorf("%w: base folder must be absolute: %s", ErrArchiveDestination, base)
		}
		path = filepath.Join(base, path)
	}
	dest.CWD, err = archiveDestinationDirectory(path)
	if err != nil {
		return dest, fmt.Errorf("%w: project %q not found; choose an existing folder using ./path: %w", ErrArchiveDestination, project, err)
	}
	return dest, nil
}

// RestoreSessionArchive imports into a separately chosen destination from a root session.
func (m *Manager) RestoreSessionArchive(ctx context.Context, sessionID, project string, src io.Reader) (ArchiveInfo, error) {
	if strings.TrimSpace(project) == "" {
		return ArchiveInfo{}, fmt.Errorf("destination project is required")
	}
	if err := ValidateFolderSessionID(sessionID); err != nil {
		return ArchiveInfo{}, err
	}
	if m.store == nil || m.store.Root == "" {
		return ArchiveInfo{}, os.ErrNotExist
	}
	var cwd string
	if st := m.SessionByID(sessionID); st != nil {
		if st.IsSubagentRun() || st.IsSchedulerJob() {
			return ArchiveInfo{}, fmt.Errorf("%w: root session required", ErrArchiveInvalid)
		}
		cwd = st.GetCWD()
	} else {
		dir := filepath.Join(m.store.Root, sessionID)
		fi, err := os.Lstat(dir)
		if err != nil {
			return ArchiveInfo{}, err
		}
		if !fi.IsDir() {
			return ArchiveInfo{}, fmt.Errorf("%w: root session required", ErrArchiveInvalid)
		}
		meta, err := warmReadMeta(ctx, dir)
		if err != nil {
			return ArchiveInfo{}, fmt.Errorf("%w: session metadata: %w", ErrArchiveInvalid, err)
		}
		if meta.ID != sessionID || meta.IsSubagentRun() || meta.ParentSessionID != "" || meta.SchedulerRun {
			return ArchiveInfo{}, fmt.Errorf("%w: root session required", ErrArchiveInvalid)
		}
		cwd = meta.CWD
	}
	dest, err := m.ArchiveImportDestination(ctx, cwd, project)
	if err != nil {
		return ArchiveInfo{}, err
	}
	return m.ImportSessionArchive(ctx, src, dest)
}
