package canvas

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

const (
	linkFileLimit    = 5000
	linkByteLimit    = 50 << 20
	linkNodeLimit    = 30
	linkPathLimit    = 4096
	linkEntryLimit   = 50000
	linkPatternLimit = 4096
	linkDepthLimit   = 64
)

type noteScan struct {
	files   []string
	text    map[string]string
	limited bool
}

func scanNotes(workspace string) (noteScan, error) {
	result := noteScan{text: map[string]string{}}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return result, err
	}
	defer func() { _ = root.Close() }()
	deadline := time.Now().Add(3 * time.Second)
	entries, total, patternCount := 0, int64(0), 0
	readPatterns := func(patternRoot *os.Root, name, dir string, patterns []gitignore.Pattern) ([]gitignore.Pattern, error) {
		in, stat, e := openNoLinks(patternRoot, name)
		if e != nil {
			if os.IsNotExist(e) {
				return patterns, nil
			}
			return nil, fmt.Errorf("read %s: %w", name, e)
		}
		defer func() { _ = in.Close() }()
		if stat.Size() > 1<<20 || total+stat.Size() > linkByteLimit {
			result.limited = true
			return patterns, nil
		}
		total += stat.Size()
		scanner := bufio.NewScanner(io.LimitReader(in, 1<<20))
		var domain []string
		if dir != "." {
			domain = strings.Split(dir, "/")
		}
		for scanner.Scan() {
			line := strings.TrimSuffix(scanner.Text(), "\r")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			patternCount++
			if patternCount > linkPatternLimit || time.Now().After(deadline) {
				result.limited = true
				return patterns, nil
			}
			patterns = append(patterns, gitignore.ParsePattern(line, domain))
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
		return patterns, nil
	}
	excludeRoot := root
	if info, e := root.Lstat(".git"); e == nil && !info.IsDir() {
		if !info.Mode().IsRegular() {
			return result, fmt.Errorf("unsafe .git entry in workspace")
		}
		main, ok := gitws.MainCheckoutFolder(workspace)
		if !ok {
			return result, fmt.Errorf("cannot verify the workspace's .git file")
		}
		excludeRoot, err = os.OpenRoot(main)
		if err != nil {
			return result, err
		}
		defer func() { _ = excludeRoot.Close() }()
	} else if e != nil && !os.IsNotExist(e) {
		return result, e
	}
	initial, err := readPatterns(excludeRoot, ".git/info/exclude", ".", nil)
	if err != nil {
		return result, err
	}
	var walk func(string, []gitignore.Pattern) error
	walk = func(dir string, inherited []gitignore.Pattern) error {
		if result.limited {
			return nil
		}
		if time.Now().After(deadline) {
			result.limited = true
			return nil
		}
		info, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		f, err := root.Open(dir)
		if err != nil {
			return err
		}
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			_ = f.Close()
			return fmt.Errorf("directory changed during link scan: %s", dir)
		}
		defer func() { _ = f.Close() }()
		patterns, err := readPatterns(root, path.Join(dir, ".gitignore"), dir, append([]gitignore.Pattern(nil), inherited...))
		if err != nil {
			return err
		}
		if result.limited {
			return nil
		}
		matcher := gitignore.NewMatcher(patterns)
		for {
			list, e := f.ReadDir(128)
			for _, ent := range list {
				entries++
				if entries > linkEntryLimit || time.Now().After(deadline) {
					result.limited = true
					return nil
				}
				name := ent.Name()
				if strings.HasPrefix(name, ".") {
					continue
				}
				p := path.Join(dir, name)
				if len(p) > linkPathLimit {
					result.limited = true
					continue
				}
				if ent.Type()&os.ModeSymlink != 0 || matcher.Match(strings.Split(p, "/"), ent.IsDir()) {
					continue
				}
				if ent.IsDir() {
					if strings.Count(p, "/") >= linkDepthLimit {
						result.limited = true
						return nil
					}
					if e := walk(p, patterns); e != nil {
						return e
					}
					if result.limited {
						return nil
					}
					continue
				}
				if !strings.EqualFold(path.Ext(name), ".md") {
					continue
				}
				file, st, e := openNoLinks(root, p)
				if e != nil {
					continue
				}
				if len(result.files) >= linkFileLimit || st.Size() > int64(linkByteLimit)-total {
					_ = file.Close()
					result.limited = true
					return nil
				}
				data, e := io.ReadAll(io.LimitReader(file, int64(linkByteLimit)-total+1))
				_ = file.Close()
				if e != nil {
					return e
				}
				total += int64(len(data))
				if total > linkByteLimit {
					result.limited = true
					return nil
				}
				result.files = append(result.files, p)
				result.text[p] = string(data)
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				return e
			}
		}
		return nil
	}
	err = walk(".", initial)
	sort.Strings(result.files)
	return result, err
}

type noteIndex struct {
	paths map[string][]string
	bases map[string][]string
}

func indexNotes(files []string) noteIndex {
	idx := noteIndex{paths: map[string][]string{}, bases: map[string][]string{}}
	for _, f := range files {
		key := strings.ToLower(f)
		idx.paths[key] = append(idx.paths[key], f)
		base := strings.ToLower(path.Base(f))
		idx.bases[base] = append(idx.bases[base], f)
	}
	return idx
}
func resolveNoteLink(files []string, source, target string, wiki bool) string {
	return indexNotes(files).resolve(source, target, wiki)
}
func (idx noteIndex) resolve(source, target string, wiki bool) string {
	target = strings.TrimSpace(target)
	if len(target) > linkPathLimit || strings.ContainsAny(target, "\\\x00") {
		return ""
	}
	if !wiki {
		u, err := url.Parse(target)
		if err != nil || u.IsAbs() || u.Host != "" {
			return ""
		}
		target = u.Path
	}
	if wiki {
		target, _, _ = strings.Cut(target, "#")
		target, _, _ = strings.Cut(target, "|")
	}
	if target == "" || strings.HasPrefix(target, "/") || strings.ContainsAny(target, "\\\x00") || len(target) > linkPathLimit {
		return ""
	}
	explicit := strings.Contains(target, "/")
	for _, part := range strings.Split(target, "/") {
		if strings.HasPrefix(part, ".") && part != "." && part != ".." {
			return ""
		}
		if wiki && part == ".." {
			return ""
		}
	}
	lookup := func(name string) string {
		if name == ".." || strings.HasPrefix(name, "../") {
			return ""
		}
		found := idx.paths[strings.ToLower(name)]
		if len(found) == 1 {
			return found[0]
		}
		return ""
	}
	names := []string{target}
	if path.Ext(target) == "" {
		names = append(names, target+".md")
	}
	if !wiki {
		for _, name := range names {
			p := path.Clean(path.Join(path.Dir(source), name))
			if p == ".." || strings.HasPrefix(p, "../") {
				return ""
			}
			if found := lookup(p); found != "" {
				return found
			}
		}
		return ""
	}
	for _, name := range names {
		if found := lookup(path.Clean(name)); found != "" {
			return found
		}
	}
	if explicit {
		return ""
	}
	for _, name := range names {
		found := idx.bases[strings.ToLower(name)]
		if len(found) == 1 {
			return found[0]
		}
		if len(found) > 1 {
			var same string
			for _, f := range found {
				if path.Dir(f) == path.Dir(source) {
					if same != "" {
						return ""
					}
					same = f
				}
			}
			return same
		}
	}
	return ""
}

type noteLink struct {
	target string
	wiki   bool
}

func noteLinks(text string) []noteLink {
	out, _ := noteLinksUntil(text, time.Now().Add(3*time.Second))
	return out
}
func noteLinksUntil(text string, deadline time.Time) ([]noteLink, bool) {
	var out []noteLink
	var fence byte
	fenceLen := 0
	for len(text) > 0 {
		if time.Now().After(deadline) {
			return out, true
		}
		end := strings.IndexByte(text, '\n')
		if end < 0 {
			end = len(text)
		}
		line := text[:end]
		if end < len(text) {
			text = text[end+1:]
		} else {
			text = ""
		}
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			mark := trimmed[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == mark {
				n++
			}
			if n >= 3 && fence == 0 {
				fence, fenceLen = mark, n
				continue
			}
			if fence == mark && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				fence = 0
				continue
			}
		}
		if fence != 0 {
			continue
		}
		inside := 0
		for len(line) > 0 {
			if time.Now().After(deadline) {
				return out, true
			}
			n := strings.IndexByte(line, '`')
			tick := n >= 0
			if n < 0 {
				n = len(line)
			}
			segment := line[:n]
			run := 0
			if tick {
				for n+run < len(line) && line[n+run] == '`' {
					run++
				}
				line = line[n+run:]
			} else {
				line = ""
			}
			if inside == 0 {
				for len(segment) > 0 {
					if time.Now().After(deadline) {
						return out, true
					}
					start := strings.IndexByte(segment, '[')
					if start < 0 {
						break
					}
					segment = segment[start+1:]
					wiki := strings.HasPrefix(segment, "[")
					if wiki {
						segment = segment[1:]
					}
					end := strings.IndexByte(segment, ']')
					if end < 0 {
						break
					}
					label := segment[:end]
					segment = segment[end+1:]
					var target string
					if wiki {
						if !strings.HasPrefix(segment, "]") {
							continue
						}
						segment = segment[1:]
						target = label
					} else {
						if !strings.HasPrefix(segment, "(") {
							continue
						}
						segment = segment[1:]
						end = strings.IndexByte(segment, ')')
						if end < 0 {
							break
						}
						body := segment[:end]
						segment = segment[end+1:]
						if n := strings.IndexAny(body, " \t\r"); n >= 0 {
							body = body[:n]
						}
						target = body
					}
					if target == "" {
						continue
					}
					if len(target) > linkPathLimit {
						target = "link target too long"
					}
					out = append(out, noteLink{target, wiki})
					if len(out) >= 5001 {
						return out, true
					}
				}
			}
			if tick {
				switch inside {
				case 0:
					inside = run
				case run:
					inside = 0
				}
			}
		}
	}
	return out, false
}

// PullLinks scans without holding the board's write lock, then commits only if
// the board and source node still match the snapshot it scanned.
func PullLinks(ref Ref, node, dir string) (EditResult, error) {
	if dir != "in" && dir != "out" {
		return EditResult{}, fmt.Errorf("direction must be in or out")
	}
	b, err := Load(ref)
	if err != nil {
		return EditResult{}, err
	}
	if !b.fileOK {
		return EditResult{}, fmt.Errorf("cannot edit %s: %s", b.File, b.Error)
	}
	var source string
	for _, item := range b.Items {
		if item.ID == node && item.Type == NodeFile {
			source = item.File
			break
		}
	}
	if source == "" {
		return EditResult{}, fmt.Errorf("node %s is not a note", node)
	}
	plan, err := prepareLinkPull(b.Workspace, source, dir)
	if err != nil {
		return EditResult{}, err
	}
	return commitLinkPull(ref, node, dir, source, b.stamp, plan)
}

type linkPullPlan struct {
	targets, skipped []string
	limited          bool
}

func prepareLinkPull(workspace, source, dir string) (linkPullPlan, error) {
	scan, err := scanNotes(workspace)
	if err != nil {
		return linkPullPlan{}, err
	}
	if scan.limited {
		return linkPullPlan{}, fmt.Errorf("link scan limit reached; no links were added")
	}
	if _, ok := scan.text[source]; !ok {
		return linkPullPlan{}, fmt.Errorf("note %s is unavailable or ignored", source)
	}
	idx := indexNotes(scan.files)
	var targets, skipped []string
	skip := func(text string) {
		if len(skipped) >= 100 {
			scan.limited = true
			return
		}
		if len(text) > 240 {
			end := 240
			for end > 0 && !utf8.RuneStart(text[end]) {
				end--
			}
			text = text[:end] + "..."
		}
		skipped = append(skipped, text)
	}
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && p != source && !seen[p] {
			seen[p] = true
			targets = append(targets, p)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	checked := 0
	check := func() bool {
		checked++
		if checked > 5000 || time.Now().After(deadline) {
			scan.limited = true
			return false
		}
		return true
	}
	if dir == "out" {
		links, limited := noteLinksUntil(scan.text[source], deadline)
		if limited {
			scan.limited = true
		}
		for _, l := range links {
			if !check() {
				break
			}
			p := idx.resolve(source, l.target, l.wiki)
			if p == "" {
				skip(l.target)
			} else {
				add(p)
			}
		}
	} else {
		for _, f := range scan.files {
			if f == source {
				continue
			}
			if time.Now().After(deadline) {
				scan.limited = true
				break
			}
			links, limited := noteLinksUntil(scan.text[f], deadline)
			if limited {
				scan.limited = true
			}
			for _, l := range links {
				if !check() {
					break
				}
				if idx.resolve(f, l.target, l.wiki) == source {
					add(f)
					break
				}
			}
			if scan.limited {
				break
			}
		}
	}

	return linkPullPlan{targets: targets, skipped: skipped, limited: scan.limited}, nil
}

func commitLinkPull(ref Ref, node, dir, source, stamp string, plan linkPullPlan) (EditResult, error) {
	return editDocument(ref, false, func(b *Board, d *Document, out *EditResult) error {
		i := d.findNode(node)
		if b.stamp != stamp || i < 0 || d.nodes[i].str("type") != NodeFile || d.nodes[i].str("file") != source {
			return ErrEditConflict
		}
		out.Skipped = append(out.Skipped, plan.skipped...)
		limited := plan.limited
		skip := func(text string) {
			if len(out.Skipped) >= 100 {
				limited = true
				return
			}
			if len(text) > 240 {
				end := 240
				for end > 0 && !utf8.RuneStart(text[end]) {
					end--
				}
				text = text[:end] + "..."
			}
			out.Skipped = append(out.Skipped, text)
		}
		ids := map[string]string{}
		for _, n := range d.nodes {
			if n.str("type") == NodeFile {
				ids[n.str("file")] = n.str("id")
			}
		}
		edges := map[[2]string]bool{}
		for _, e := range d.edges {
			edges[[2]string{e.str("fromNode"), e.str("toNode")}] = true
		}
		x := d.nodes[i].num("x") + d.nodes[i].num("width") + 80
		y := d.nodes[i].num("y")
		added := 0
		for _, p := range plan.targets {
			id := ids[p]
			if id == "" {
				if added >= linkNodeLimit {
					skip(p + ": node limit reached")
					continue
				}
				id = newNodeID()
				n := object{}
				n.set("id", id)
				n.set("type", NodeFile)
				n.set("file", p)
				n.set("x", x)
				n.set("y", y+added*380)
				n.set("width", 400)
				n.set("height", 300)
				d.nodes = append(d.nodes, n)
				out.Added = append(out.Added, id)
				ids[p] = id
				added++
			}
			from, to := node, id
			if dir == "in" {
				from, to = id, node
			}
			key := [2]string{from, to}
			exists := edges[key]
			if !exists {
				e := object{}
				e.set("id", newNodeID())
				e.set("fromNode", from)
				e.set("toNode", to)
				d.edges = append(d.edges, e)
				edges[key] = true
			}
		}
		if limited {
			out.Skipped = append(out.Skipped, "link scan limit reached")
		}
		return nil
	})
}
