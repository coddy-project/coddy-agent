package gitws

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// WorktreeIncludeFile names, at the root of a main checkout and in .gitignore
// syntax, the ignored files a new worktree gets a copy of: what a branch
// needs to run but git does not carry - a .env, a local .coddy/mcp.json. The
// convention is Claude Code's.
const WorktreeIncludeFile = ".worktreeinclude"

// CopyWorktreeIncludes copies into the worktree at worktree the files of the
// main checkout at main that WorktreeIncludeFile names and git ignores, and
// returns their paths relative to the checkout, in slash form and sorted. A
// file is copied only when git ignores it in the worktree too, so a branch
// whose .gitignore does not cover it (an older branch, an ignore rule not yet
// committed) never gets a copy git would offer to commit. A file git tracks is
// never copied (the branch has its own), nor an untracked file git does not
// ignore, a link, or a file the worktree already has. Without an include file
// nothing is copied.
func CopyWorktreeIncludes(main, worktree string) ([]string, error) {
	files, err := includedFiles(main, filepath.Join(main, WorktreeIncludeFile))
	if err != nil || len(files) == 0 {
		return nil, err
	}
	src, err := os.OpenRoot(main)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dst.Close() }()
	// A path whose folder in the worktree is a link is never copied, and git
	// refuses to judge one: it leaves before the worktree is asked.
	var reachable []string
	for _, rel := range files {
		if realFolders(dst, filepath.Dir(filepath.FromSlash(rel))) {
			reachable = append(reachable, rel)
		}
	}
	if files, err = ignoredIn(worktree, reachable); err != nil || len(files) == 0 {
		return nil, err
	}
	var copied []string
	var errs []error
	made := map[string]os.FileMode{}
	for _, rel := range files {
		ok, err := copyIncluded(src, dst, rel, made)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", rel, err))
			continue
		}
		if ok {
			copied = append(copied, rel)
		}
	}
	// The folders the copy made were writable while it filled them; now they
	// get the mode of their source folder, the deepest first.
	folders := make([]string, 0, len(made))
	for dir := range made {
		folders = append(folders, dir)
	}
	sort.Slice(folders, func(i, j int) bool { return len(folders[i]) > len(folders[j]) })
	for _, dir := range folders {
		if err := dst.Chmod(dir, made[dir]); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.ToSlash(dir), err))
		}
	}
	sort.Strings(copied)
	return copied, errors.Join(errs...)
}

// realFolders reports whether every folder of dir that exists under root is
// a real folder, not a link or a file.
func realFolders(root *os.Root, dir string) bool {
	if dir == "." || dir == "" {
		return true
	}
	parts := strings.Split(dir, string(filepath.Separator))
	for i := range parts {
		fi, err := root.Lstat(filepath.Join(parts[:i+1]...))
		if os.IsNotExist(err) {
			return true
		}
		if err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// copyIncluded copies one regular file from src to dst under the same
// relative path, keeping its mode, and reports whether it did: a link, a
// folder or a file dst already has is left alone, and so is a file whose
// folder is a link on either side (a link the branch tracks would carry the
// copy somewhere git does not ignore it). Both roots keep every path inside
// its checkout.
func copyIncluded(src, dst *os.Root, rel string, made map[string]os.FileMode) (bool, error) {
	name := filepath.FromSlash(rel)
	fi, err := src.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return false, nil
	}
	if _, err := dst.Lstat(name); err == nil {
		return false, nil
	}
	if ok, err := makeParents(src, dst, filepath.Dir(name), made); !ok || err != nil {
		return false, err
	}
	in, err := src.Open(name)
	if err != nil {
		return false, err
	}
	defer func() { _ = in.Close() }()
	out, err := dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return false, err
	}
	// The mode OpenFile was given went through the umask: set it as it is.
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Chmod(fi.Mode().Perm())
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = dst.Remove(name)
		return false, err
	}
	return true, nil
}

// makeParents makes sure every folder of dir, relative to both roots, is a
// real folder in src and in dst, creating the ones dst lacks writable by the
// owner (so their files can go in) and recording in made the mode of the
// folder in src, which the caller sets once they are filled: a private folder
// stays private, a read-only one read-only. It reports false when a folder is
// a link or no folder on either side.
func makeParents(src, dst *os.Root, dir string, made map[string]os.FileMode) (bool, error) {
	if dir == "." || dir == "" {
		return true, nil
	}
	parts := strings.Split(dir, string(filepath.Separator))
	for i := range parts {
		prefix := filepath.Join(parts[:i+1]...)
		from, err := src.Lstat(prefix)
		if err != nil || !from.IsDir() {
			return false, nil
		}
		at, err := dst.Lstat(prefix)
		switch {
		case err == nil && at.IsDir():
			continue
		case err == nil, !os.IsNotExist(err):
			return false, nil
		}
		if err := dst.Mkdir(prefix, 0o700); err != nil {
			return false, err
		}
		if err := dst.Chmod(prefix, from.Mode().Perm()|0o700); err != nil {
			return false, err
		}
		made[prefix] = from.Mode().Perm()
	}
	return true, nil
}

// includedFiles lists, relative to dir in slash form and sorted, the files of
// the checkout at dir that the include file (in .gitignore syntax) names and
// that git ignores there: untracked regular paths, never a folder git did not
// enter. Without an include file, nothing is listed.
func includedFiles(dir, include string) ([]string, error) {
	if fi, err := os.Lstat(include); err != nil || !fi.Mode().IsRegular() {
		return nil, nil
	}
	if !GitAvailable() {
		return builtinIncludedFiles(dir, include)
	}
	// The untracked files the include file names, then those of them git
	// ignores: both lists are git's own reading of the patterns.
	named, _, err := runGitStdin(dir, nil, "ls-files", "--others", "--ignored", "-z", "--exclude-from="+include)
	if err != nil {
		return nil, fmt.Errorf("list the files %s names: %w", WorktreeIncludeFile, err)
	}
	var candidates []string
	for _, rel := range strings.Split(string(named), "\x00") {
		// A folder git did not enter (a repository of its own, another
		// worktree) is listed with a trailing slash: never taken whole.
		if rel == "" || strings.HasSuffix(rel, "/") || !safeRelative(rel) {
			continue
		}
		candidates = append(candidates, rel)
	}
	return ignoredIn(dir, candidates)
}

// ignoredIn keeps of rels, paths relative to the checkout at dir in slash
// form, those git ignores there (a file the index holds is not ignored), in
// slash form and sorted. The paths need not exist.
func ignoredIn(dir string, rels []string) ([]string, error) {
	if len(rels) == 0 {
		return nil, nil
	}
	if !GitAvailable() {
		ignore, err := loadWorktreeIgnore(dir)
		if err != nil {
			return nil, err
		}
		var files []string
		for _, rel := range rels {
			if ignore.matches(rel) {
				files = append(files, rel)
			}
		}
		sort.Strings(files)
		return files, nil
	}
	ignored, code, err := runGitStdin(dir, []byte(strings.Join(rels, "\x00")+"\x00"), "check-ignore", "--stdin", "-z")
	if err != nil && code != 1 { // 1: none of them is ignored
		return nil, fmt.Errorf("check which files git ignores: %w", err)
	}
	var files []string
	for _, rel := range strings.Split(string(ignored), "\x00") {
		if rel != "" && safeRelative(rel) {
			files = append(files, rel)
		}
	}
	sort.Strings(files)
	return files, nil
}

// ChangedIncludes lists the files of the worktree at worktree that the main
// checkout's .worktreeinclude names, that git ignores there, and that differ
// from the main checkout's file of the same name or have none there: a copied
// .env edited in the worktree, a local file written there. Removing the
// worktree would lose them, though git sees nothing. Links count as changed
// when the main checkout has no link of the same target.
func ChangedIncludes(main, worktree string) ([]string, error) {
	files, err := includedFiles(worktree, filepath.Join(main, WorktreeIncludeFile))
	if err != nil || len(files) == 0 {
		return nil, err
	}
	src, err := os.OpenRoot(main)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	wt, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = wt.Close() }()
	var changed []string
	for _, rel := range files {
		if !sameIncluded(src, wt, filepath.FromSlash(rel)) {
			changed = append(changed, rel)
		}
	}
	return changed, nil
}

// sameIncluded reports whether name is the same in both roots: two regular
// files with the same bytes, or two links with the same target.
func sameIncluded(a, b *os.Root, name string) bool {
	fa, err := a.Lstat(name)
	if err != nil {
		return false
	}
	fb, err := b.Lstat(name)
	if err != nil || fa.Mode().Type() != fb.Mode().Type() {
		return false
	}
	if fa.Mode()&os.ModeSymlink != 0 {
		ta, errA := a.Readlink(name)
		tb, errB := b.Readlink(name)
		return errA == nil && errB == nil && ta == tb
	}
	if !fa.Mode().IsRegular() || fa.Size() != fb.Size() {
		return false
	}
	ra, err := a.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = ra.Close() }()
	rb, err := b.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = rb.Close() }()
	bufA, bufB := make([]byte, 32*1024), make([]byte, 32*1024)
	for {
		na, errA := io.ReadFull(ra, bufA)
		nb, errB := io.ReadFull(rb, bufB)
		if na != nb || !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false
		}
		if errA != nil || errB != nil {
			return (errA == io.EOF || errA == io.ErrUnexpectedEOF) && (errB == io.EOF || errB == io.ErrUnexpectedEOF)
		}
	}
}

// safeRelative reports whether rel, as git printed it, names a path inside
// the checkout: relative, no "..", and not inside a .git folder.
func safeRelative(rel string) bool {
	if path.IsAbs(rel) || filepath.IsAbs(rel) {
		return false
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return false
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".git" {
			return false
		}
	}
	return true
}

// runGitStdin runs git in dir with stdin and returns its standard output and
// exit code; a non-zero exit is an error that carries git's standard error.
func runGitStdin(dir string, stdin []byte, args ...string) ([]byte, int, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	platform.AdaptCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		code := -1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		return out, code, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, 0, nil
}

// builtinIncludedFiles reads include candidates only from this checkout.
// A nested repository may have its own ignore policy and files; skip it.
func builtinIncludedFiles(dir, include string) ([]string, error) {
	patterns, err := worktreePatterns(include, nil)
	if err != nil || len(patterns) == 0 {
		return nil, err
	}
	matcher := gitignore.NewMatcher(patterns)
	ignore, err := loadWorktreeIgnore(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	err = filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == dir {
			return err
		}
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if name == WorktreesRoot(dir) {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(name, ".git")); !os.IsNotExist(err) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() && entry.Type()&os.ModeSymlink == 0 {
			return nil
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if safeRelative(rel) && matcher.Match(strings.Split(rel, "/"), false) && ignore.matches(rel) {
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

type worktreeIgnore struct {
	root     string
	tracked  map[string]bool
	patterns map[string][]gitignore.Pattern
}

func loadWorktreeIgnore(dir string) (*worktreeIgnore, error) {
	repo, err := openRepo(dir)
	if err != nil {
		return nil, err
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, err
	}
	tracked := map[string]bool{}
	for _, entry := range idx.Entries {
		tracked[entry.Name] = true
	}
	return &worktreeIgnore{root: dir, tracked: tracked, patterns: map[string][]gitignore.Pattern{"": builtinExcludePatterns(dir)}}, nil
}

func builtinExcludePatterns(dir string) []gitignore.Pattern {
	patterns := globalExcludes()
	if _, common, ok := gitDirs(dir); ok {
		if local := excludesFileOf(filepath.Join(common, "config")); local != "" {
			if !filepath.IsAbs(local) {
				local = filepath.Join(dir, local)
			}
			patterns, _ = worktreePatterns(local, nil)
		}
		if info, err := worktreePatterns(filepath.Join(common, "info", "exclude"), nil); err == nil {
			patterns = append(patterns, info...)
		}
	}
	return patterns
}

func worktreePatterns(file string, domain []string) ([]gitignore.Pattern, error) {
	body, err := readSmallFile(file, configFileLimit)
	if err != nil {
		return nil, err
	}
	var patterns []gitignore.Pattern
	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
			patterns = append(patterns, gitignore.ParsePattern(line, domain))
		}
	}
	return patterns, nil
}

func (i *worktreeIgnore) matches(rel string) bool {
	if !safeRelative(rel) || i.tracked[rel] {
		return false
	}
	parts := strings.Split(rel, "/")
	var patterns []gitignore.Pattern
	patterns = append(patterns, i.patterns[""]...)
	for n := range parts {
		dir := strings.Join(parts[:n], "/")
		key := dir + "/.gitignore"
		local, ok := i.patterns[key]
		if !ok {
			local, _ = worktreePatterns(filepath.Join(i.root, filepath.FromSlash(dir), ".gitignore"), parts[:n:n])
			i.patterns[key] = local
		}
		patterns = append(patterns, local...)
		if gitignore.NewMatcher(patterns).Match(parts[:n+1], n < len(parts)-1) {
			return true
		}
	}
	return false
}
