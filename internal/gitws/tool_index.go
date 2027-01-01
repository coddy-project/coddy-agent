package gitws

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/gitattributes"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/EvilFreelancer/coddy-agent/internal/linediff"
)

func (bw *builtinWorkspace) toolDiff(ctx context.Context, q ToolRequest) (string, error) {
	root, err := os.OpenRoot(bw.root)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	idx, err := bw.repo.Storer.Index()
	if err != nil {
		return "", err
	}
	var names []string
	for path, s := range bw.status {
		rel, ok := bw.under(path)
		if !ok || len(q.Paths) != 0 && !slices.Contains(q.Paths, rel) {
			continue
		}
		code := s.Worktree
		if q.Staged {
			code = s.Staging
		}
		if code != git.Unmodified && code != git.Untracked {
			names = append(names, path)
		}
	}
	sort.Strings(names)
	var out strings.Builder
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		rel, _ := bw.under(name)
		var staged []byte
		if e, err := idx.Entry(name); err == nil {
			staged, err = bw.toolBlob(e.Hash, maxCompareBytes)
			if err != nil {
				return "", err
			}
		}
		before, after := staged, staged
		if q.Staged {
			before = nil
			if bw.status[name].Staging != git.Added && bw.head != nil {
				e, err := bw.head.FindEntry(name)
				if err != nil {
					return "", err
				}
				before, err = bw.toolBlob(e.Hash, maxCompareBytes)
				if err != nil {
					return "", err
				}
			}
		} else {
			after = nil
			f, err := OpenRegularIn(root, filepath.FromSlash(name))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			if err == nil {
				after, err = io.ReadAll(io.LimitReader(f, maxCompareBytes+1))
				_ = f.Close()
				if err != nil {
					return "", err
				}
				if len(after) > maxCompareBytes {
					return "", tooLarge(rel)
				}
			}
		}
		truncated := false
		if !textualSide(before) || !textualSide(after) {
			fmt.Fprintf(&out, "Binary file %s differs\n", rel)
		} else {
			var patch string
			patch, truncated = linediff.Unified(rel, string(before), string(after), linediff.DefaultContext)
			if patch == "" {
				fmt.Fprintf(&out, "Changed file: %s\n", rel)
			}
			out.WriteString(patch)
		}
		if truncated || out.Len() >= gitToolOutputLimit {
			return out.String()[:min(out.Len(), gitToolOutputLimit)] + "\n[diff truncated]", nil
		}
	}
	return out.String(), nil
}

func (bw *builtinWorkspace) toolBlob(h plumbing.Hash, limit int64) ([]byte, error) {
	b, err := bw.repo.BlobObject(h)
	if err != nil {
		return nil, err
	}
	if b.Size > limit {
		return nil, fmt.Errorf("blob %s exceeds the %d byte limit", h, limit)
	}
	r, err := b.Reader()
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, limit))
}

// A single index.lock for the entire selection, including unborn branches.
// A mixed Reset would also move HEAD, and Worktree.Add writes once per path.
func (bw *builtinWorkspace) toolIndex(ctx context.Context, q ToolRequest) error {
	admin, _, ok := gitDirs(bw.root)
	if !ok {
		return ErrNotRepository
	}
	path := filepath.Join(admin, "index")
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	installed := false
	defer func() {
		if !installed {
			_ = lock.Close()
			_ = os.Remove(lock.Name())
		}
	}()
	root, err := os.OpenRoot(bw.root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	idx, err := bw.repo.Storer.Index()
	if err != nil {
		return err
	}
	// Like git check-attr, check the batch against the original index.
	// Removing .gitattributes must not change the result for a later path.
	if q.Action == "add" {
		filters := toolFilters{workspace: bw, staged: idx}
		for _, rel := range q.Paths {
			if err := filters.check(bw.prefix + rel); err != nil {
				return err
			}
		}
	}
	for _, rel := range q.Paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := bw.prefix + rel
		_, removeErr := idx.Remove(name)
		if q.Action == "unstage" {
			if bw.head != nil {
				e, err := bw.head.FindEntry(name)
				if err == nil {
					entry := idx.Add(name)
					entry.Hash, entry.Mode = e.Hash, e.Mode
				} else if !errors.Is(err, object.ErrEntryNotFound) && !errors.Is(err, object.ErrDirectoryNotFound) {
					return err
				}
			}
			continue
		}
		if removeErr != nil && !bw.status.IsUntracked(name) {
			return fmt.Errorf("missing or ignored file %q", rel)
		}
		if err := bw.stageFile(root, idx, name); err != nil {
			return err
		}
	}
	idx.Cache = nil
	if err := index.NewEncoder(lock).Encode(idx); err != nil {
		return err
	}
	if err := lock.Close(); err != nil {
		return err
	}
	if err := os.Rename(lock.Name(), path); err != nil {
		return err
	}
	installed = true
	return nil
}

func (bw *builtinWorkspace) stageFile(root *os.Root, idx *index.Index, name string) error {
	file, err := OpenRegularIn(root, filepath.FromSlash(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil // stage deletion
	}
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	fi, err := file.Stat()
	if err != nil {
		return err
	}
	if fi.Size() > maxCompareBytes {
		return tooLarge(name)
	}
	mode, err := filemode.NewFromOSFileMode(fi.Mode())
	if err != nil {
		return err
	}
	blob := bw.repo.Storer.NewEncodedObject()
	blob.SetType(plumbing.BlobObject)
	blob.SetSize(fi.Size())
	w, err := blob.Writer()
	if err != nil {
		return err
	}
	_, err = io.CopyN(w, file, fi.Size())
	if closeErr := w.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	h, err := bw.repo.Storer.SetEncodedObject(blob)
	if err != nil {
		return err
	}
	e := idx.Add(name)
	e.Hash, e.Mode = h, mode
	return nil
}

// go-git cannot run clean or smudge filters. Resolve them for the files
// being written, caching each directory's rules only for this operation.
type toolFilters struct {
	workspace *builtinWorkspace
	staged    *index.Index
	target    *object.Tree
	common    string
	cache     map[string][]gitattributes.MatchAttribute
}

func (f *toolFilters) check(name string) error {
	if f.cache == nil {
		_, common, ok := gitDirs(f.workspace.root)
		if !ok {
			return ErrNotRepository
		}
		f.common = common
		f.cache = make(map[string][]gitattributes.MatchAttribute)
	}
	var attrs []gitattributes.MatchAttribute
	load := func(path string, domain []string) error {
		rules, ok := f.cache[path]
		if !ok {
			data, err := f.read(path, domain)
			if err != nil {
				return err
			}
			rules, err = gitattributes.ReadAttributes(bytes.NewReader(data), domain, len(domain) == 0)
			if err != nil {
				return err
			}
			f.cache[path] = rules
		}
		attrs = append(attrs, rules...)
		return nil
	}
	if disabled := os.Getenv("GIT_ATTR_NOSYSTEM"); disabled == "" || !gitBool(disabled) {
		if err := load("/etc/gitattributes", nil); err != nil {
			return err
		}
	}
	if err := load(filepath.Join(xdgConfigHome(), "git", "attributes"), nil); err != nil {
		return err
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		if err := load(filepath.Join(f.workspace.root, filepath.Join(parts[:i]...), ".gitattributes"), parts[:i]); err != nil {
			return err
		}
	}
	if err := load(filepath.Join(f.common, "info", "attributes"), nil); err != nil {
		return err
	}
	// The v5 matcher walks backwards and overwrites attributes. Asking for
	// one attribute also stops at the first unrelated match (e.g. -text).
	slices.Reverse(attrs)
	result, _ := gitattributes.NewMatcher(attrs).Match(parts, nil)
	if v := result["filter"]; v != nil && !v.IsUnspecified() && !v.IsUnset() {
		return fmt.Errorf("file requires a Git filter: %q", name)
	}
	return nil
}

// Checkouts use the incoming tree. For add, a missing .gitattributes in
// the working tree falls back to the corresponding entry in the index.
func (f *toolFilters) read(path string, domain []string) ([]byte, error) {
	if domain == nil {
		data, err := readSmallFile(path, configFileLimit)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return data, err
	}
	name := filepath.ToSlash(filepath.Join(filepath.Join(domain...), ".gitattributes"))
	var hash plumbing.Hash
	if f.target != nil {
		entry, err := f.target.FindEntry(name)
		if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		hash = entry.Hash
	} else {
		data, err := readSmallFile(path, configFileLimit)
		if !errors.Is(err, os.ErrNotExist) {
			return data, err
		}
		entry, err := f.staged.Entry(name)
		if errors.Is(err, index.ErrEntryNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		hash = entry.Hash
	}
	return f.workspace.toolBlob(hash, configFileLimit)
}
