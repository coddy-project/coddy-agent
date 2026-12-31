//go:build cli

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

type archiveCompletion struct {
	start     int
	query     string
	qualifier string
	project   bool
	importing bool
	format    bool
}

func archiveCompletionAt(before string) (archiveCompletion, bool) {
	if !strings.HasPrefix(before, "/import") && !strings.HasPrefix(before, "/export") {
		return archiveCompletion{}, false
	}
	words, unfinished := archiveWords(before)
	if len(words) == 0 || (words[0].text != "/import" && words[0].text != "/export") {
		return archiveCompletion{}, false
	}
	if len(before) <= len(words[0].text) {
		return archiveCompletion{}, false
	}
	c := archiveCompletion{start: len(before), importing: words[0].text == "/import"}
	args := words[1:]
	if len(args) > 0 && (unfinished || strings.TrimRightFunc(before, unicode.IsSpace) == before) {
		last := args[len(args)-1]
		c.start, c.query = last.start, last.text
		args = args[:len(args)-1]
	}
	if c.importing {
		if len(args) > 0 {
			prev := args[len(args)-1].text
			c.project = prev == "-p" || prev == "--project"
		}
		if option, value, ok := strings.Cut(c.query, "="); ok && (option == "-p" || option == "--project") {
			c.qualifier, c.query, c.project = option+"=", value, true
		}
	} else {
		if len(args) > 0 && !strings.EqualFold(args[0].text, "zip") {
			return archiveCompletion{}, false
		}
		c.format = len(args) == 0
	}
	return c, true
}

func archiveCompletionItems(c archiveCompletion, cwd string, projects []workspace.GroupIdentity, directories bool) []tui.AutocompleteItem {
	var items []tui.AutocompleteItem
	add := func(value, description string) {
		items = append(items, tui.AutocompleteItem{Value: value, Label: value, Description: description})
	}
	prefix := strings.ToLower(c.query)
	if c.format && strings.HasPrefix("zip", prefix) {
		add("zip", "Portable session archive")
	}
	if c.importing && !c.project {
		switch {
		case prefix == "-p":
			add("-p", "Restore to a project or folder")
		case strings.HasPrefix("--project", prefix):
			add("--project", "Restore to a project or folder")
		}
	}
	if c.project {
		for _, p := range projects {
			if len(items) >= mentionListLimit {
				break
			}
			if strings.HasPrefix(strings.ToLower(p.Name), prefix) {
				add(p.Name, "Saved project")
			}
		}
		if !directories {
			return items
		}
	}
	if cwd == "" {
		return items
	}
	dir, base := filepath.Split(c.query)
	folder := dir
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(cwd, folder)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return items
	}
	for _, e := range entries {
		if len(items) >= mentionListLimit {
			break
		}
		if !strings.HasPrefix(strings.ToLower(e.Name()), strings.ToLower(base)) || (strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(base, ".")) {
			continue
		}
		value := dir + e.Name()
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 {
			fi, err := os.Stat(filepath.Join(folder, e.Name()))
			isDir = err == nil && fi.IsDir()
		}
		switch {
		case isDir:
			add(value+string(filepath.Separator), "Folder")
		case !c.project && e.Type().IsRegular() && archiveZIP(value):
			add(value, "Session ZIP")
		}
	}
	return items
}

func quoteArchiveCompletion(value string) string {
	if strings.IndexFunc(value, unicode.IsSpace) == -1 && !strings.ContainsAny(value, `'"`) {
		return value
	}
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func applyArchiveCompletion(c archiveCompletion, before, after string, item tui.AutocompleteItem) (string, int) {
	// Replace the rest of the same token when completing in the middle of it.
	if c.start < len(before) {
		if words, _ := archiveWords(before[c.start:] + after); len(words) > 0 {
			if n := words[0].end - (len(before) - c.start); n > 0 {
				after = after[n:]
			}
		}
	}
	value := quoteArchiveCompletion(item.Value)
	head := before[:c.start] + c.qualifier + value
	if item.Description == "Folder" {
		cursor := len(head)
		if strings.HasSuffix(value, `"`) {
			cursor--
		}
		return head + after, cursor
	}
	if after == "" || !unicode.IsSpace(rune(after[0])) {
		after = " " + after
	}
	return head + after, len(head) + 1
}

// The cache belongs to one project argument. Only the UI loop reads or
// replaces it; the worker posts its result rather than mutating the cache.
type archiveProjectLookup struct {
	groups []workspace.GroupIdentity
	cancel context.CancelFunc
}

func (p *completionProvider) clearArchiveProjects() {
	if lookup := p.archiveProjects; lookup != nil && lookup.cancel != nil {
		lookup.cancel()
	}
	p.archiveProjects = nil
}

func (a *App) archiveSuggestions(p *completionProvider, c archiveCompletion) []tui.AutocompleteItem {
	remote := a.remoteURL != ""
	if c.project {
		groups := a.archiveProjectGroups(p, remote)
		if remote {
			return archiveCompletionItems(c, "", groups, false)
		}
		cwd, _ := a.archiveClientFolder()
		return archiveCompletionItems(c, cwd, groups, true)
	}
	cwd, _ := a.archiveClientFolder()
	return archiveCompletionItems(c, cwd, nil, !remote)
}

func (a *App) archiveProjectGroups(p *completionProvider, remote bool) []workspace.GroupIdentity {
	if lookup := p.archiveProjects; lookup != nil {
		return lookup.groups
	}
	lookup := &archiveProjectLookup{}
	p.archiveProjects = lookup
	if !remote {
		lookup.groups, _ = workspace.ListGroups(a.config().Paths.Home)
		return lookup.groups
	}
	b, ok := a.mgr.(interface {
		WorkspaceGroups(context.Context) ([]workspace.GroupIdentity, error)
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(a.workCtx)
	lookup.cancel = cancel
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		groups, err := b.WorkspaceGroups(ctx)
		if err != nil {
			return
		}
		p.post(func() {
			if p.archiveProjects == lookup {
				lookup.groups = groups
				p.refresh()
			}
		})
	}()
	return nil
}
