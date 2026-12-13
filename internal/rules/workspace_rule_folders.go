package rules

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// QualifyProjectRules adds project and directory scope to the displayed names
// without changing paths, rule identity, or the shared catalog's names.
func QualifyProjectRules(project, root string, rs []*Rule) []*Rule {
	out := make([]*Rule, 0, len(rs))
	for _, r := range rs {
		if r != nil && r.Source != SourceUser {
			copy := *r
			name := r.CanonicalName()
			if r.ScopeDir != "" {
				if dir, err := filepath.Rel(root, r.ScopeDir); err == nil && filepath.IsLocal(dir) && dir != "." {
					name = filepath.ToSlash(dir) + "/" + name
				}
			}
			copy.Name = project + "/" + name
			r = &copy
		}
		out = append(out, r)
	}
	return out
}

// WorkspaceStartupRules discovers a startup project's unconditional root rules.
func WorkspaceStartupRules(folder workspace.Folder, systems []Source) []*Rule {
	if folder.Instructions != "startup" || !filepath.IsAbs(folder.Path) {
		return nil
	}
	root, err := os.OpenRoot(folder.Path)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	rs := workspaceRuleFolder(root, folder.Path, ".", admittedBy(systems), nil)
	return QualifyProjectRules(folder.Name, folder.Path, AlwaysOnRules(rs))
}

// WorkspacePathRules finds root and nested rules on the named paths only.
// Keys are the standing documents already read this generation; in a startup
// root they still establish provider priority without opening those files again.
// Directory tool targets activate only unconditional on-demand root rules;
// directoryScopes enables glob and nested matching for explicit mentions.
func WorkspacePathRules(folder workspace.Folder, paths []string, directoryScopes bool, systems []Source, keys map[string]bool) []*Rule {
	if (folder.Instructions != "startup" && folder.Instructions != "on_demand") || !filepath.IsAbs(folder.Path) {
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

	var localPaths []string
	var dirs []string
	touched := false
	seen := map[string]bool{}
	for _, name := range names {
		info, err := root.Stat(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		touched = true
		isDir := err == nil && info.IsDir()
		if isDir && !directoryScopes {
			continue
		}
		localPaths = append(localPaths, filepath.Join(folder.Path, name))
		target := name
		if !isDir {
			target = filepath.Dir(name)
		}
		dir := "."
		for _, segment := range strings.Split(target, string(filepath.Separator)) {
			if strings.HasPrefix(segment, ".") || agentsSkipDirs[segment] {
				break
			}
			dir = filepath.Join(dir, segment)
			if !seen[dir] {
				seen[dir] = true
				dirs = append(dirs, dir)
			}
		}
	}
	startup := folder.Instructions == "startup"
	if !touched || (startup && len(localPaths) == 0) {
		return nil
	}
	admitted := admittedBy(systems)
	if !startup {
		keys = nil
	}
	rootRules := workspaceRuleFolder(root, folder.Path, ".", admitted, keys)
	var matched []*Rule
	if !startup {
		matched = append(matched, AlwaysOnRules(rootRules)...)
	}
	matched = append(matched, MatchScoped(rootRules, localPaths)...)
	for _, dir := range dirs {
		nested := workspaceRuleFolder(root, folder.Path, dir, admitted, nil)
		matched = append(matched, MatchScoped(nested, localPaths)...)
	}
	return QualifyProjectRules(folder.Name, folder.Path, matched)
}

func workspaceRuleFolder(root *os.Root, project, dir string, admitted func(Provider) bool, keys map[string]bool) []*Rule {
	for _, provider := range DefaultFactory("").chain {
		if !admitted(provider) {
			continue
		}
		w := rootedRuleWalk{root: root, project: project, base: filepath.Join(dir, provider.RulesRoot()), source: provider.ID(), keys: keys, names: map[string]bool{}}
		w.walk(w.base, 0)
		if w.found {
			for _, r := range w.rules {
				r.Root = filepath.Join(project, dir)
				if dir != "." {
					r.ScopeDir = r.Root
				}
			}
			return w.rules
		}
	}
	return nil
}

type rootedRuleWalk struct {
	root          *os.Root
	project, base string
	source        Source
	keys, names   map[string]bool
	entries       int
	found         bool
	rules         []*Rule
}

func (w *rootedRuleWalk) walk(dir string, depth int) {
	remaining := maxRuleFolderEntries - w.entries
	if depth > maxRuleFolderDepth || remaining <= 0 {
		return
	}
	info, err := w.root.Stat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	f, err := platform.OpenRootNonblocking(w.root, dir)
	if err != nil {
		return
	}
	entries, _ := f.ReadDir(remaining)
	_ = f.Close()
	w.entries += len(entries)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || agentsSkipDirs[name] {
			continue
		}
		path := filepath.Join(dir, name)
		if entry.IsDir() {
			w.walk(path, depth+1)
			continue
		}
		// Do not recurse into a symlinked child directory. A linked file is
		// still eligible if the rooted read can resolve it inside the project.
		if _, ok := FormatForPath(name); ok {
			w.take(path)
		}
	}
}

func (w *rootedRuleWalk) take(path string) {
	info, err := w.root.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	abs := filepath.Join(w.project, path)
	if len(w.keys) != 0 && w.keys[DocKey(abs)] {
		w.found = true
		return
	}
	if info.Size() > projectDocMaxBytes {
		return
	}
	data, err := readRootedRegular(w.root, path)
	if err != nil || len(data) > projectDocMaxBytes {
		return
	}
	r, err := ParseRuleFile(abs, w.source, data)
	if err != nil {
		return
	}
	w.found = true
	rel, err := filepath.Rel(w.base, path)
	if err != nil || !filepath.IsLocal(rel) {
		return
	}
	r.RelPath = filepath.ToSlash(rel)
	r.Name = strings.TrimSuffix(r.RelPath, filepath.Ext(r.RelPath))
	if key := r.DedupeKey(); !w.names[key] {
		w.names[key] = true
		w.rules = append(w.rules, r)
	}
}

func readRootedRegular(root *os.Root, name string) ([]byte, error) {
	f, err := platform.OpenRootNonblocking(root, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrDocNotAFile
	}
	return io.ReadAll(io.LimitReader(f, projectDocMaxBytes+1))
}
