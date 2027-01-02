package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

const (
	projectFormat  = "coddy.project"
	projectVersion = 1
	projectCopies  = "project-copies"
)

var ErrProjectConflict = errors.New("project changed, unavailable or already exists")

type ProjectExportOptions struct {
	Path, Review     string
	Source, Dotfiles bool
}

type ProjectImportOptions struct {
	Preview     bool
	Name, Model string
}

type ProjectArchiveRoot struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Access string `json:"access"`
}

type ProjectArchiveInfo struct {
	Kind          string               `json:"kind"`
	ID            string               `json:"id,omitempty"`
	Name          string               `json:"name"`
	CWD           string               `json:"cwd"`
	Roots         []ProjectArchiveRoot `json:"roots"`
	Files         int                  `json:"files"`
	Bytes         int64                `json:"bytes"`
	Chats         int                  `json:"chats"`
	Archived      int                  `json:"archived"`
	RequiredBytes int64                `json:"requiredBytes"`
	Excluded      []string             `json:"excluded,omitempty"`
	Sensitive     []string             `json:"sensitive,omitempty"`
	Warnings      []string             `json:"warnings,omitempty"`
	Blocked       []string             `json:"blocked,omitempty"`
	Models        []string             `json:"models,omitempty"`
	Conflict      bool                 `json:"conflict,omitempty"`
	SessionIDs    []string             `json:"sessionIds,omitempty"`
	Review        string               `json:"review,omitempty"`
	Group         *workspace.Group     `json:"group,omitempty"`
}

// A project contains the normalized session entries, not ZIPs inside a ZIP.
// A blob can back several paths, but each path consumes the full restore budget.
type projectManifest struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Group    workspace.Group `json:"group"`
	Files    []projectFile   `json:"files"`
	Chats    []projectBundle `json:"chats,omitempty"`
	Excluded []string        `json:"excluded,omitempty"`
	Warnings []string        `json:"warnings,omitempty"`
}

type projectFile struct {
	archiveEntry
	Directory  bool `json:"directory,omitempty"`
	Executable bool `json:"executable,omitempty"`
}

type projectBundle struct {
	ID    string          `json:"id"`
	Group workspace.Group `json:"group"`
	Files []archiveEntry  `json:"files"`
}

type projectTree struct {
	tree  archiveTree
	files []archiveEntry
}

func (info *ProjectArchiveInfo) setRoots(cwd string, g workspace.Group) {
	info.CWD, info.Name, info.ID = cwd, g.Name, g.ID
	info.Roots = []ProjectArchiveRoot{{Name: "main", Path: cwd, Access: "workspace"}}
	for _, f := range g.Folders {
		info.Roots = append(info.Roots, ProjectArchiveRoot{f.Name, f.Path, f.Access})
	}
}

func (info *ProjectArchiveInfo) addChat(meta SessionMeta) {
	info.Chats++
	if meta.Archived {
		info.Archived++
	}
	if model := meta.SelectedModelID; model != "" && !slices.Contains(info.Models, model) {
		info.Models = append(info.Models, model)
	}
}

func (info *ProjectArchiveInfo) count(size int64) error {
	if size < 0 {
		return ErrArchiveInvalid
	}
	if info.Files >= archiveFiles || size > 512<<20 || size > archiveBytes-info.Bytes {
		return ErrArchiveLimit
	}
	info.Files++
	info.Bytes += size
	return nil
}

func projectRootName(i int) string {
	if i == 0 {
		return "main"
	}
	return fmt.Sprintf("folder-%d", i)
}

func projectNameOK(name string) bool {
	return len(name) <= 256 && strings.TrimSpace(name) != "" && strings.IndexFunc(name, unicode.IsControl) < 0
}

// Reserve parent components too: A/a and a/b alias the same folder on a
// case-insensitive volume. A file must never be another entry's parent.
type projectNames map[string]struct {
	path          string
	dir, explicit bool
}

func foldedProjectName(s string) string { return cases.Fold().String(norm.NFC.String(s)) }

func (names projectNames) add(name string, dir bool) error {
	if !archiveName(name) || strings.Count(name, "/") > 64 {
		return ErrArchiveInvalid
	}
	for path, leaf := name, true; ; leaf = false {
		key := foldedProjectName(path)
		item, ok := names[key]
		if ok {
			if item.path != path || !item.dir || leaf && (!dir || item.explicit) {
				return ErrArchiveInvalid
			}
			if leaf {
				item.explicit = true
				names[key] = item
			}
			return nil
		}
		if len(names) >= archiveFiles*2 {
			return ErrArchiveLimit
		}
		item.path, item.dir, item.explicit = path, !leaf || dir, leaf
		names[key] = item
		pos := strings.LastIndexByte(path, '/')
		if pos < 0 {
			return nil
		}
		path = path[:pos]
	}
}

// Classify both incoming and outgoing sources. Neither manifest permission
// settings nor a filename supplied by a client can opt into host state.
func projectExcluded(path string, dots bool) (skip, sensitive bool) {
	for _, part := range strings.Split(strings.ToLower(path), "/") {
		switch part {
		case ".git", ".coddy", ".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".config",
			".netrc", "_netrc", ".npmrc", ".yarnrc", ".yarnrc.yml", ".pypirc", ".git-credentials", ".gitcookies", ".gitconfig",
			"credentials.json", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "auth.json",
			"mcp-trust.json", "scheduler-trust.json", "hooks-trust.json", "subagents-trust.json", "skills-trust.json":
			return true, true
		}
		if part == ".env" || strings.HasPrefix(part, ".env.") || strings.HasPrefix(part, ".envrc") {
			return true, true
		}
		switch filepath.Ext(part) {
		case ".pem", ".key", ".p12", ".pfx", ".keystore", ".jks":
			return true, true
		}
		if !dots && strings.HasPrefix(part, ".") {
			return true, false
		}
	}
	return false, false
}

func projectInstructions(path string) bool { return path == "AGENTS.md" || path == "DESIGN.md" }

func collectProjectIDs(ctx context.Context, trees []projectTree) (map[string]string, error) {
	ids := map[string]string{}
	for _, t := range trees {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, n := range t.tree {
			if _, found := ids[n.meta.ID]; found {
				return nil, ErrArchiveInvalid
			}
			ids[n.meta.ID] = n.id
		}
	}
	return ids, nil
}
