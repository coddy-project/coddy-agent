package rules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// HasWorkspaceGroup distinguishes an explicit group from a legacy session.
func HasWorkspaceGroup(group workspace.Group) bool {
	return group.Name != "" || group.Description != "" || len(group.DependsOn) != 0 || len(group.Folders) != 0
}

func workspaceRootDocs(folder workspace.Folder) []ProjectDoc {
	if !filepath.IsAbs(folder.Path) {
		return nil
	}
	root, err := os.OpenRoot(folder.Path)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	var docs []ProjectDoc
	for _, name := range preambleFiles {
		if doc, ok := readWorkspaceDoc(root, folder, name); ok {
			docs = append(docs, doc)
		}
	}
	return docs
}

// WorkspaceDocuments reads only the document pair on the chain of directories
// touched by paths. Startup roots already delivered their root pair; on-demand
// roots deliver it here. Rule folders are discovered separately.
func WorkspaceDocuments(folder workspace.Folder, paths []string) []*Rule {
	if len(paths) == 0 || !filepath.IsAbs(folder.Path) || (folder.Instructions != "startup" && folder.Instructions != "on_demand") {
		return nil
	}
	var names []string
	for _, path := range paths {
		if rel, err := filepath.Rel(folder.Path, path); err == nil && filepath.IsLocal(rel) {
			names = append(names, rel)
		}
	}
	if len(names) == 0 {
		return nil
	}
	root, err := os.OpenRoot(folder.Path)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()

	seenDirs, seenDocs := map[string]bool{}, map[string]bool{}
	var out []*Rule
	for _, rel := range names {
		info, err := root.Stat(rel)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue // including a link that leads out of this project
		}
		if err != nil || !info.IsDir() {
			rel = filepath.Dir(rel)
		}
		take := func(dir string) {
			if seenDirs[dir] {
				return
			}
			seenDirs[dir] = true
			for _, name := range preambleFiles {
				doc, ok := readWorkspaceDoc(root, folder, filepath.Join(dir, name))
				if !ok {
					continue
				}
				key := DocKey(doc.Path)
				if seenDocs[key] {
					continue
				}
				seenDocs[key] = true
				out = append(out, &Rule{
					ID: string(SourceAgents) + ":" + doc.Path, Name: doc.Label, FilePath: doc.Path,
					Source: SourceAgents, Format: FormatAgentsMD, ApplyMode: ApplyAuto, AlwaysApply: true,
					Content: doc.Content, Root: folder.Path, ScopeDir: filepath.Join(folder.Path, dir),
				})
			}
		}
		if folder.Instructions == "on_demand" {
			take(".")
		}
		dir := "."
		for _, segment := range strings.Split(rel, string(filepath.Separator)) {
			if strings.HasPrefix(segment, ".") || agentsSkipDirs[segment] {
				break
			}
			dir = filepath.Join(dir, segment)
			take(dir)
		}
	}
	return out
}

func readWorkspaceDoc(root *os.Root, folder workspace.Folder, rel string) (ProjectDoc, bool) {
	st, err := root.Stat(rel)
	if err != nil || !st.Mode().IsRegular() {
		return ProjectDoc{}, false
	}
	data, err := readRootedRegular(root, rel)
	if err != nil {
		return ProjectDoc{}, false
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return ProjectDoc{}, false
	}
	if len(data) > projectDocMaxBytes {
		content = strings.TrimSpace(string(data[:projectDocMaxBytes])) + "\n\n...(truncated)"
	}
	return ProjectDoc{
		Label: folder.Name + "/" + filepath.ToSlash(rel), Path: filepath.Join(folder.Path, rel), Content: content,
	}, true
}
