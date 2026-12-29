package skills

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const (
	maxProjectSkillRoots      = 32
	maxProjectSkillDirEntries = 1024
	maxProjectSkillEntries    = 4096
	maxProjectSkillBytes      = 256 << 10
	maxProjectSkillTotalBytes = 4 << 20
)

// ProjectSkills checks the run's policy before reading any skill body.
// Never follow a project link out to a user or another project's skill.
func (p Policy) ProjectSkills(dirs []string, cwd, home, managed string) map[string]*Skill {
	if p.Empty() {
		return nil
	}
	out := make(map[string]*Skill)
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return out
	}
	defer func() { _ = root.Close() }()
	disabled := ReadDisabled(managed)
	remaining := maxProjectSkillTotalBytes
	roots, entriesSeen := 0, 0
	// Start with the strongest root so a lower-priority copy cannot spend
	// the budget before the version that would win.
	for _, dir := range slices.Backward(SearchRoots(dirs, cwd, home)) {
		if roots >= maxProjectSkillRoots || entriesSeen >= maxProjectSkillEntries || remaining <= 0 {
			break
		}
		rel, err := filepath.Rel(cwd, dir)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		roots++
		limit := min(maxProjectSkillDirEntries+1, maxProjectSkillEntries-entriesSeen)
		entries := readProjectSkillDir(root, rel, limit)
		entriesSeen += len(entries)
		if len(entries) == limit {
			// Don't use a filesystem-order subset of an oversized folder.
			continue
		}
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, e := range slices.Backward(entries) {
			if remaining <= 0 {
				break
			}
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			file := filepath.Join(rel, e.Name())
			info, err := root.Stat(file)
			if err != nil {
				continue
			}
			if info.IsDir() {
				file = filepath.Join(file, "SKILL.md")
			} else if ext := strings.ToLower(filepath.Ext(file)); ext != ".md" && ext != ".mdc" {
				continue
			}
			path := filepath.Join(cwd, file)
			name := CanonicalCommandName(&Skill{FilePath: path})
			if name == "" || !p.allows(name) || out[name] != nil || IsDisabled(disabled, name) {
				continue
			}
			data, ok := readProjectSkill(root, file, min(maxProjectSkillBytes, remaining))
			remaining -= len(data)
			if ok {
				out[name] = parseSkillFile(path, data)
			}
		}
	}
	return out
}

func readProjectSkillDir(root *os.Root, name string, limit int) []fs.DirEntry {
	info, err := root.Stat(name)
	if err != nil || !info.IsDir() {
		return nil
	}
	f, err := platform.OpenRootNonblocking(root, name)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err = f.Stat()
	if err != nil || !info.IsDir() {
		return nil
	}
	entries, err := f.ReadDir(limit)
	if err != nil && err != io.EOF {
		return nil
	}
	return entries
}

func readProjectSkill(root *os.Root, file string, limit int) ([]byte, bool) {
	info, err := root.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, false
	}
	f, err := platform.OpenRootNonblocking(root, file)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	return data, err == nil && len(data) <= limit
}
