//go:build http && swarm

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const remoteEvalOutput = 48 << 10
const remoteEvalWalkLimit = 4096
const remoteEvalFileLimit = 1 << 20
const remoteEvalTruncated = "[truncated]\n"

type remoteEvalWorkspace struct {
	root      *os.Root
	cwd       string
	denied    []string
	protected []os.FileInfo
}

type remoteEvalArgs struct {
	Path          string `json:"path"`
	Offset        int    `json:"offset"`
	Limit         int    `json:"limit"`
	Pattern       string `json:"pattern"`
	Glob          string `json:"glob"`
	CaseSensitive bool   `json:"case_sensitive"`
	MaxResults    int    `json:"max_results"`
	Depth         int    `json:"depth"`
}

func (w remoteEvalWorkspace) allowed(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		// On Windows, equivalent filenames may end in spaces or periods.
		part = strings.TrimRight(part, " .")
		if strings.EqualFold(part, ".coddy") || strings.EqualFold(part, ".git") {
			return false
		}
	}
	abs := filepath.Join(w.cwd, rel)
	for _, home := range w.denied {
		if home == "" {
			continue
		}
		if within, err := filepath.Rel(home, abs); err == nil && (within == "." || filepath.IsLocal(within)) {
			return false
		}
	}
	return true
}

// entry checks the identity returned by the filesystem, not the spelling of
// the requested name. Check repository-local protected roots at each level.
func (w remoteEvalWorkspace) entry(parent *os.Root, name string) (os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if remoteEvalProtected(info, w.protected) {
		return nil, errRemoteEvalDenied
	}
	for _, reserved := range []string{".coddy", ".git"} {
		other, err := parent.Lstat(reserved)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, errRemoteEvalDenied
		}
		if err == nil && os.SameFile(info, other) {
			return nil, errRemoteEvalDenied
		}
	}
	return info, nil
}

func remoteEvalProtected(info os.FileInfo, protected []os.FileInfo) bool {
	for _, other := range protected {
		if os.SameFile(info, other) {
			return true
		}
	}
	return false
}

func (w remoteEvalWorkspace) openDir(parent *os.Root, name string) (*os.Root, error) {
	before, err := w.entry(parent, name)
	if err != nil || !before.IsDir() {
		return nil, errRemoteEvalDenied
	}
	dir, err := remoteEvalOpenDir(parent, name)
	if err != nil {
		return nil, err
	}
	after, err := dir.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		_ = dir.Close()
		return nil, errRemoteEvalDenied
	}
	return dir, nil
}

func (w remoteEvalWorkspace) openFile(parent *os.Root, name string) (*os.File, error) {
	before, err := w.entry(parent, name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errRemoteEvalDenied
	}
	file, err := remoteEvalOpen(parent, name, false)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		_ = file.Close()
		return nil, errRemoteEvalDenied
	}
	return file, nil
}

func (w remoteEvalWorkspace) args(name string, raw json.RawMessage) (remoteEvalArgs, error) {
	var args remoteEvalArgs
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) == 0 || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' || dec.Decode(&args) != nil {
		return args, errRemoteEvalDenied
	}
	if args.Path == "" && name != "read" {
		args.Path = "."
	}
	if !filepath.IsLocal(args.Path) || strings.ContainsAny(args.Path, "\\:\x00") {
		return args, errRemoteEvalDenied
	}
	for part := range strings.SplitSeq(args.Path, "/") {
		if part == ".." {
			return args, errRemoteEvalDenied
		}
	}
	args.Path = filepath.Clean(args.Path)
	if !w.allowed(args.Path) || len(args.Path) > 4096 || len(args.Pattern) > 1024 || len(args.Glob) > 1024 || args.Offset < 0 || args.Limit < 0 || args.Depth < 0 || args.MaxResults < 0 {
		return args, errRemoteEvalDenied
	}
	if (name == "glob" || name == "grep") && args.Pattern == "" {
		return args, errRemoteEvalDenied
	}
	return args, nil
}

// Pin each directory separately, so a link substituted in an ancestor cannot
// redirect a later lookup. Compare the opened object before using its contents.
func remoteEvalOpenDir(parent *os.Root, name string) (*os.Root, error) {
	before, err := parent.Lstat(name)
	if err != nil || !before.IsDir() {
		return nil, errRemoteEvalDenied
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, errRemoteEvalDenied
	}
	after, err := dir.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		_ = dir.Close()
		return nil, errRemoteEvalDenied
	}
	return dir, nil
}

func remoteEvalOpen(parent *os.Root, name string, directory bool) (*os.File, error) {
	before, err := parent.Lstat(name)
	if err != nil || (directory && !before.IsDir()) || (!directory && !before.Mode().IsRegular()) {
		return nil, errRemoteEvalDenied
	}
	file, err := parent.OpenFile(name, remoteEvalOpenFlags, 0)
	if err != nil {
		return nil, errRemoteEvalDenied
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || (!directory && !remoteEvalSingleLink(file, after)) {
		_ = file.Close()
		return nil, errRemoteEvalDenied
	}
	return file, nil
}

func (w remoteEvalWorkspace) call(ctx context.Context, name string, args remoteEvalArgs) (string, error) {
	if !w.allowed(args.Path) {
		return "", errRemoteEvalDenied
	}
	for _, path := range w.denied {
		info, err := os.Stat(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", errRemoteEvalDenied
		}
		if err == nil {
			// Some filesystems defer identity lookup until SameFile.
			if !os.SameFile(info, info) {
				return "", errRemoteEvalDenied
			}
			w.protected = append(w.protected, info)
		}
	}
	if len(w.protected) > 0 {
		pinned, err := w.root.Stat(".")
		if err != nil || remoteEvalProtected(pinned, w.protected) {
			return "", errRemoteEvalDenied
		}
		for current := w.cwd; ; current = filepath.Dir(current) {
			info, err := os.Stat(current)
			if err != nil || !os.SameFile(info, info) || remoteEvalProtected(info, w.protected) {
				return "", errRemoteEvalDenied
			}
			if filepath.Dir(current) == current {
				break
			}
		}
	}
	parent := w.root
	defer func() {
		if parent != w.root {
			_ = parent.Close()
		}
	}()
	parts := strings.Split(filepath.ToSlash(args.Path), "/")
	for _, part := range parts[:len(parts)-1] {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		dir, err := w.openDir(parent, part)
		if err != nil {
			return "", err
		}
		if parent != w.root {
			_ = parent.Close()
		}
		parent = dir
	}
	base := parts[len(parts)-1]
	if name == "read" {
		file, err := w.openFile(parent, base)
		if err != nil {
			return "", err
		}
		defer func() { _ = file.Close() }()
		var output strings.Builder
		offset := max(args.Offset, 1)
		limit := args.Limit
		if limit == 0 {
			limit = 2000
		}
		data, truncated, _, err := remoteEvalReadBytes(file, remoteEvalFileLimit)
		if err != nil {
			return "", err
		}
		err = remoteEvalLines(ctx, bytes.NewReader(data), func(i int, line string) bool {
			if i < offset {
				return true
			}
			if i-offset >= limit || !remoteEvalAppend(&output, fmt.Sprintf("%d: %s\n", i, line)) {
				truncated = true
				return false
			}
			return true
		})
		return remoteEvalResult(&output, truncated), err
	}
	var matcher *regexp.Regexp
	if name == "grep" {
		pattern := args.Pattern
		if !args.CaseSensitive {
			pattern = "(?i)" + pattern
		}
		var err error
		matcher, err = regexp.Compile(pattern)
		if err != nil {
			return "", errRemoteEvalDenied
		}
	}
	pattern := args.Glob
	if name == "glob" {
		pattern = args.Pattern
	}
	if _, err := filepath.Match(pattern, ""); err != nil {
		return "", errRemoteEvalDenied
	}
	var output strings.Builder
	visited, hits := 0, 0
	byteBudget := int64(8 << 20)
	truncated, stop := false, false
	limit := args.MaxResults
	if limit == 0 {
		limit = 100
	}
	depth := 32
	if name == "print_tree" {
		depth = args.Depth
		if depth == 0 {
			depth = 3
		}
		depth = min(depth, 32)
	}
	var walk func(*os.Root, string, string, int) error
	walk = func(root *os.Root, rel, subtree string, remaining int) error {
		dir, err := remoteEvalOpen(root, ".", true)
		if err != nil {
			return err
		}
		defer func() { _ = dir.Close() }()
		for !stop && ctx.Err() == nil {
			entries, err := dir.ReadDir(64)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if len(entries) == 0 {
				break
			}
			for _, entry := range entries {
				if stop || ctx.Err() != nil {
					break
				}
				if visited == remoteEvalWalkLimit {
					truncated, stop = true, true
					break
				}
				visited++
				child := filepath.Join(rel, entry.Name())
				if !w.allowed(child) {
					continue
				}
				info, err := w.entry(root, entry.Name())
				if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
					continue
				}
				if remaining == 0 {
					truncated = true
					return nil
				}
				sub := filepath.ToSlash(filepath.Join(subtree, entry.Name()))
				if name == "print_tree" {
					suffix := ""
					if info.IsDir() {
						suffix = "/"
					}
					if !remoteEvalAppend(&output, sub+suffix+"\n") {
						truncated, stop = true, true
						break
					}
				}
				if info.IsDir() {
					childRoot, err := w.openDir(root, entry.Name())
					if err != nil {
						continue
					}
					// Probe at the boundary without emitting entries below the depth limit.
					err = walk(childRoot, child, sub, remaining-1)
					_ = childRoot.Close()
					if err != nil {
						return err
					}
					continue
				}
				if !remoteEvalMatch(pattern, sub) {
					continue
				}
				if name == "glob" {
					if !remoteEvalAppend(&output, sub+"\n") {
						truncated, stop = true, true
						break
					}
				} else if name == "grep" {
					file, err := w.openFile(root, entry.Name())
					if err != nil {
						continue
					}
					data, clipped, read, err := remoteEvalReadBytes(file, min(byteBudget, remoteEvalFileLimit))
					_ = file.Close()
					if err != nil {
						return err
					}
					byteBudget -= read
					truncated = truncated || clipped
					if byteBudget <= 0 && clipped {
						stop = true
					}
					err = remoteEvalLines(ctx, bytes.NewReader(data), func(i int, line string) bool {
						if !matcher.MatchString(line) {
							return true
						}
						if hits >= limit || !remoteEvalAppend(&output, fmt.Sprintf("%s:%d:%s\n", sub, i, line)) {
							truncated, stop = true, true
							return false
						}
						hits++
						return true
					})
					if err != nil {
						return err
					}
				}
			}
		}
		return ctx.Err()
	}
	dir, err := w.openDir(parent, base)
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Close() }()
	err = walk(dir, args.Path, "", depth)
	return remoteEvalResult(&output, truncated), err
}

// Read one extra byte to distinguish an exact limit from an incomplete file.
// A clipped line is not a real line and must not be used for a grep match.
func remoteEvalReadBytes(file *os.File, limit int64) ([]byte, bool, int64, error) {
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	used := int64(len(data))
	if used <= limit {
		return data, false, used, err
	}
	end := bytes.LastIndexByte(data[:limit], '\n') + 1
	return data[:end], true, limit, err
}

func remoteEvalResult(output *strings.Builder, truncated bool) string {
	if truncated {
		output.WriteString(remoteEvalTruncated)
	}
	return output.String()
}

func remoteEvalLines(ctx context.Context, reader io.Reader, consume func(int, string) bool) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(nil, remoteEvalFileLimit+1)
	for i := 1; ctx.Err() == nil && scanner.Scan(); i++ {
		if !consume(i, scanner.Text()) {
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return scanner.Err()
}

func remoteEvalAppend(b *strings.Builder, text string) bool {
	if b.Len()+len(text)+len(remoteEvalTruncated) > remoteEvalOutput {
		return false
	}
	b.WriteString(text)
	return true
}

func remoteEvalMatch(pattern, path string) bool {
	if pattern == "" {
		return true
	}
	if suffix, ok := strings.CutPrefix(pattern, "**/"); ok {
		for {
			if match, _ := filepath.Match(suffix, path); match {
				return true
			}
			_, rest, ok := strings.Cut(path, "/")
			if !ok {
				return false
			}
			path = rest
		}
	}
	if !strings.Contains(pattern, "/") {
		path = filepath.Base(path)
	}
	match, _ := filepath.Match(pattern, path)
	return match
}
