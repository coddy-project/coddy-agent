package session

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
)

// Only the archive root shares a namespace with existing data. Descendants
// already have fresh bundle IDs and retain their own local paths and call IDs.
type mergeNames struct {
	assets, plans, calls, tasks map[string]string
}

func newMergeNames(target *os.Root, files []archiveEntry) (*mergeNames, error) {
	n := &mergeNames{assets: map[string]string{}, plans: map[string]string{}, calls: map[string]string{}, tasks: map[string]string{}}
	entries, err := fs.ReadDir(target.FS(), "background")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var last uint64
	for _, e := range entries {
		if s, ok := strings.CutPrefix(e.Name(), "bg_"); ok {
			if id, err := strconv.ParseUint(s, 10, 31); err == nil {
				last = max(id, last)
			}
		}
	}
	for _, f := range files {
		if rel, ok := strings.CutPrefix(f.Path, "session/background/"); ok {
			id, _, _ := strings.Cut(rel, "/")
			if n.tasks[id] == "" {
				last++
				if last > 1<<31-1 {
					return nil, ErrArchiveLimit
				}
				n.tasks[id] = "bg_" + strconv.FormatUint(last, 10)
			}
		}
	}
	return n, nil
}

func importedName(names map[string]string, key string) string {
	if names[key] == "" {
		names[key] = "import-" + strings.ToLower(rand.Text())
	}
	return names[key]
}

func (n *mergeNames) callID(raw string) string {
	if raw == "" {
		return ""
	}
	return importedName(n.calls, ToolCallDirName(raw))
}

func (n *mergeNames) path(rel string) string {
	folder, name := path.Split(rel)
	switch folder {
	case "assets/thumbnails/":
		return folder + path.Base(n.path("assets/"+strings.TrimSuffix(name, ".png"))) + ".png"
	case "assets/", "assets/peer-files/":
		ext := path.Ext(name)
		if len(ext) > 32 {
			ext = ""
		}
		return folder + importedName(n.assets, rel) + ext
	case "plans/":
		return folder + importedName(n.plans, strings.TrimSuffix(name, plans.FileSuffix)) + plans.FileSuffix
	case "todos/", "todos/archive/":
		return "todos/archive/" + importedName(n.assets, rel) + ".md"
	}
	return rel
}

func (n *mergeNames) rebind(rows []llm.Message) {
	for i := range rows {
		m := &rows[i]
		// A foreign summary must never truncate the destination's model window.
		m.CompactionSummary, m.CompactionBlock, m.CompactionKeepFirst = false, false, false
		m.CompactionDepth, m.CompactionParents = 0, 0
		m.GoalTurn = nil
		m.ToolCallID = n.callID(m.ToolCallID)
		for j := range m.ToolCalls {
			m.ToolCalls[j].ID = n.callID(m.ToolCalls[j].ID)
		}
		if p := m.PlanDocument; p != nil {
			p.Slug = importedName(n.plans, p.Slug)
		}
		if w := m.BackgroundWake; w != nil {
			for j := range w.Tasks {
				w.Tasks[j].ID = n.tasks[w.Tasks[j].ID]
			}
		}
	}
}
