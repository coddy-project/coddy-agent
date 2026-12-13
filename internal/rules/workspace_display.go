package rules

import (
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// WorkspaceDisplayNames maps stored project identifiers to unambiguous folder names.
func WorkspaceDisplayNames(cwd string, group workspace.Group) map[string]string {
	paths := map[string]string{"main": cwd}
	for _, folder := range group.Folders {
		paths[strings.ToLower(folder.Name)] = folder.Path
	}
	counts := map[string]int{}
	for _, path := range paths {
		counts[strings.ToLower(filepath.Base(filepath.Clean(path)))]++
	}
	names := make(map[string]string, len(paths))
	for id, path := range paths {
		name := filepath.Base(filepath.Clean(path))
		otherPath, reserved := paths[strings.ToLower(name)]
		if counts[strings.ToLower(name)] > 1 || (reserved && otherPath != path) || (id != "main" && strings.EqualFold(name, "main")) {
			name = filepath.ToSlash(filepath.Clean(path))
		}
		names[id] = name
	}
	return names
}

// WorkspaceDisplayGroup produces a copy suitable for model-facing labels.
func WorkspaceDisplayGroup(cwd string, group workspace.Group) (string, workspace.Group) {
	names := WorkspaceDisplayNames(cwd, group)
	translate := func(deps []string) []string {
		out := make([]string, len(deps))
		for i, dep := range deps {
			out[i] = names[strings.ToLower(dep)]
			if out[i] == "" {
				out[i] = dep
			}
		}
		return out
	}
	group.DependsOn = translate(group.DependsOn)
	group.Folders = append([]workspace.Folder(nil), group.Folders...)
	for i := range group.Folders {
		f := &group.Folders[i]
		f.Name = names[strings.ToLower(f.Name)]
		f.DependsOn = translate(f.DependsOn)
	}
	return names["main"], group
}
