package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/go-git/go-git/v5/plumbing"
)

const maxFolders = 64

// ErrWorktreeMaterialization identifies failures resolving a validated group to effective worktrees.
var ErrWorktreeMaterialization = errors.New("worktree materialization failed")

// Validate returns a normalized copy without creating worktrees or files.
func Validate(cwd string, g Group) (Group, error) {
	if strings.TrimSpace(cwd) == "" {
		return Group{}, fmt.Errorf("empty project path")
	}
	primary, err := directory(cwd)
	if err != nil {
		return Group{}, fmt.Errorf("primary: %w", err)
	}
	if len(g.Folders) > maxFolders {
		return Group{}, fmt.Errorf("too many folders (maximum %d)", maxFolders)
	}
	g.Folders = append([]Folder(nil), g.Folders...)
	g.DependsOn = append([]string(nil), g.DependsOn...)
	if len(g.Name) > 256 || len(g.Description) > 8192 {
		return Group{}, fmt.Errorf("group metadata too long")
	}
	if len(g.Folders) == 0 && g.Name != "" && strings.TrimSpace(g.Name) == "" {
		return Group{}, fmt.Errorf("blank project name")
	}
	names := map[string]bool{"main": true}
	paths := []string{primary}
	for i := range g.Folders {
		f := &g.Folders[i]
		f.DependsOn = append([]string(nil), f.DependsOn...)
		f.MCPTools = slices.Clone(f.MCPTools)
		f.Name = strings.TrimSpace(f.Name)
		f.Branch = strings.TrimSpace(f.Branch)
		if f.Name == "" || len(f.Name) > 128 || strings.ContainsAny(f.Name, "/\\\x00") || f.Name == "." || f.Name == ".." {
			return Group{}, fmt.Errorf("invalid folder name %q", f.Name)
		}
		key := strings.ToLower(f.Name)
		if names[key] {
			return Group{}, fmt.Errorf("duplicate or reserved folder name %q", f.Name)
		}
		names[key] = true
		if len(f.Description) > 8192 || len(f.Branch) > 256 || len(f.DependsOn) > maxFolders+1 {
			return Group{}, fmt.Errorf("folder %q exceeds bounds", f.Name)
		}
		if f.Access == "" {
			f.Access = "instructions"
		}
		switch f.Access {
		case "instructions", "read_only", "workspace":
		default:
			return Group{}, fmt.Errorf("invalid access %q", f.Access)
		}
		if f.Instructions == "" {
			f.Instructions = "on_demand"
		}
		switch f.Instructions {
		case "off", "startup", "on_demand":
		default:
			return Group{}, fmt.Errorf("invalid instructions %q", f.Instructions)
		}
		if len(f.MCPTools) > 0 {
			if f.Access != "workspace" || len(f.MCPTools) > 64 {
				return Group{}, fmt.Errorf("mcpTools requires workspace access and at most 64 tool names")
			}
			for j, name := range f.MCPTools {
				server, tool, ok := strings.Cut(name, "__")
				if !ok || server == "" || tool == "" || len(name) > 256 || strings.Contains(tool, "__") || strings.ContainsAny(name, "*?[] \r\n\t\x00") || slices.Contains(f.MCPTools[:j], name) {
					return Group{}, fmt.Errorf("invalid or duplicate MCP tool %q (expected server__tool)", name)
				}
			}
		}
		if f.Branch != "" && f.Access != "workspace" {
			return Group{}, fmt.Errorf("branch requires workspace access")
		}
		if strings.TrimSpace(f.Path) == "" {
			return Group{}, fmt.Errorf("empty folder path")
		}
		p := f.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(primary, p)
		}
		p, err = directory(p)
		if err != nil {
			return Group{}, fmt.Errorf("folder %q: %w", f.Name, err)
		}
		f.Path = p
		if f.Branch != "" {
			if strings.HasPrefix(f.Branch, "-") {
				return Group{}, fmt.Errorf("invalid branch %q", f.Branch)
			}
			if err := plumbing.ReferenceName("refs/heads/" + f.Branch).Validate(); err != nil {
				return Group{}, fmt.Errorf("invalid branch %q: %w", f.Branch, err)
			}
			if gitws.MainCheckoutRoot(p) == "" {
				return Group{}, fmt.Errorf("folder %q is not a git checkout", f.Name)
			}
		}
		for _, prev := range paths {
			if overlaps(prev, p) {
				return Group{}, fmt.Errorf("overlapping workspace folders %q and %q", prev, p)
			}
		}
		paths = append(paths, p)
	}
	if len(g.DependsOn) > maxFolders+1 {
		return Group{}, fmt.Errorf("too many dependencies")
	}
	graph := map[string][]string{"main": g.DependsOn}
	for _, f := range g.Folders {
		graph[strings.ToLower(f.Name)] = f.DependsOn
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(n string) error {
		if state[n] == 1 {
			return fmt.Errorf("dependency cycle at %q", n)
		}
		if state[n] == 2 {
			return nil
		}
		state[n] = 1
		seen := map[string]bool{}
		for i, d := range graph[n] {
			graph[n][i] = strings.TrimSpace(d)
			k := strings.ToLower(strings.TrimSpace(d))
			if !names[k] {
				return fmt.Errorf("unknown dependency %q", d)
			}
			if seen[k] {
				return fmt.Errorf("duplicate dependency %q", d)
			}
			seen[k] = true
			if err := visit(k); err != nil {
				return err
			}
		}
		state[n] = 2
		return nil
	}
	for n := range graph {
		if err := visit(n); err != nil {
			return Group{}, err
		}
	}
	return g, nil
}

func directory(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", p)
	}
	return filepath.Clean(p), nil
}

func overlaps(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		a = strings.ToLower(a)
		b = strings.ToLower(b)
	}
	inside := func(x, y string) bool {
		r, e := filepath.Rel(x, y)
		return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
	}
	return inside(a, b) || inside(b, a)
}

// Resolve validates the complete group before materializing its branches.
func Resolve(cwd string, g Group) (result Group, resultErr error) {
	g, err := Validate(cwd, g)
	if err != nil {
		return Group{}, err
	}
	var created []string
	defer func() {
		if resultErr != nil {
			resultErr = fmt.Errorf("%w: %w", ErrWorktreeMaterialization, resultErr)
		}
		if resultErr != nil && len(created) > 0 {
			resultErr = fmt.Errorf("%w; newly created worktrees were kept because they may be in use: %s; inspect and remove them manually if no longer needed", resultErr, strings.Join(created, ", "))
		}
	}()
	for i := range g.Folders {
		f := &g.Folders[i]
		if f.Branch == "" {
			continue
		}
		mainRoot := gitws.MainCheckoutRoot(f.Path)
		if mainRoot == "" {
			return Group{}, fmt.Errorf("folder %q is not a git checkout", f.Name)
		}
		mapped := mcp.TrustWorkspace(f.Path)
		rel, err := filepath.Rel(mainRoot, mapped)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return Group{}, fmt.Errorf("cannot map folder %q to its checkout", f.Name)
		}
		root, wasCreated, err := gitws.EnsureWorktree(f.Path, f.Branch)
		if wasCreated {
			created = append(created, root)
		}
		if err != nil {
			return Group{}, fmt.Errorf("folder %q: %w", f.Name, err)
		}
		if filepath.Clean(root) == filepath.Clean(mainRoot) {
			return Group{}, fmt.Errorf("branch %q uses the main checkout", f.Branch)
		}
		root, err = directory(root)
		if err != nil {
			return Group{}, fmt.Errorf("worktree for %q: %w", f.Name, err)
		}
		target, err := directory(filepath.Join(root, rel))
		if err != nil {
			return Group{}, fmt.Errorf("folder %q in worktree: %w", f.Name, err)
		}
		inside, err := filepath.Rel(root, target)
		if err != nil || inside == ".." || filepath.IsAbs(inside) || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			return Group{}, fmt.Errorf("folder %q resolves outside its worktree", f.Name)
		}
		f.Path = target
	}
	// Branch targets can overlap another declared folder.
	paths := []string{mcp.CanonicalWorkspace(cwd)}
	for _, f := range g.Folders {
		for _, p := range paths {
			if overlaps(p, f.Path) {
				return Group{}, fmt.Errorf("resolved folder %q overlaps %q", f.Name, p)
			}
		}
		paths = append(paths, f.Path)
	}
	return g, nil
}
