package gitws

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	gitformat "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

// worktreeRepository validates the layout before doing anything that can write
// to the shared repository. A copied .git pointer doesn't make a checkout.
func worktreeRepository(dir string) (repo *git.Repository, top, common string, err error) {
	top, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, "", "", err
	}
	top, err = filepath.Abs(top)
	if err != nil {
		return nil, "", "", err
	}
	top, _, ok := nearestDotGit(top)
	if !ok {
		return nil, "", "", git.ErrRepositoryNotExists
	}
	gitDir, common, ok := gitDirs(top)
	if !ok || filepath.Base(common) != ".git" || isBare(common) {
		return nil, "", "", fmt.Errorf("cannot locate the main checkout of %s", dir)
	}
	for _, path := range []string{common, gitDir} {
		if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
			return nil, "", "", fmt.Errorf("refusing linked or missing git storage %s", path)
		}
	}
	if top != filepath.Dir(common) {
		if _, ok := MainCheckoutFolder(top); !ok {
			return nil, "", "", fmt.Errorf("%w: %s is not registered in %s", ErrNotLinkedWorktree, top, common)
		}
	}
	repo, err = openRepo(top)
	return repo, top, common, err
}

func builtinEnsureWorktree(dir, name string, baseMode WorktreeBase, local bool, mainOut *string) (string, bool, error) {
	if err := validateWorktreeBranch(name); err != nil {
		return "", false, err
	}
	repo, _, common, err := worktreeRepository(dir)
	if err != nil {
		return "", false, err
	}
	if !local {
		cfg, err := repo.Config()
		if err != nil {
			return "", false, fmt.Errorf("read configured remotes: %w", err)
		}
		if len(cfg.Remotes) == 0 {
			if err := refuseLocalDefaultBranch(name); err != nil {
				return "", false, err
			}
			local = true
		}
	}
	main := filepath.Dir(common)
	*mainOut = main
	root := WorktreesRoot(main)
	if err := checkWorktreesRoot(main, root); err != nil {
		return "", false, err
	}
	// Serialize built-in operations sharing this repository, including from
	// different Coddy processes. Git ref and config writes have their own locks.
	unlock, err := lockBuiltinWorktrees(common)
	if err != nil {
		return "", false, err
	}
	defer unlock()
	if !local {
		if err := refuseDefaultBranch(dir, name, builtinBaseBranch(repo)); err != nil {
			return "", false, err
		}
	}
	target := BranchTarget{Branch: name}
	if !local {
		target, err = ResolveBranch(dir, name)
		if err != nil {
			return "", false, err
		}
		if err := refuseDefaultBranch(dir, target.Branch, builtinBaseBranch(repo)); err != nil {
			return "", false, err
		}
	}
	if path, found, err := builtinReuseWorktree(common, root, target.Branch); found || err != nil {
		return path, false, err
	}

	var start plumbing.ReferenceName
	if local || baseMode == BaseHead {
		start = plumbing.HEAD
	}
	if !local {
		if err := refreshBuiltinOrigin(repo, main); err != nil {
			return "", false, err
		}
		// An explicit remote that was not fetched before may be the only
		// place the selected branch exists.
		if remote, _, ok := splitRemoteName(builtinListRemotes(dir), name); ok && target.Branch == name && !refExists(dir, "refs/heads/"+name) {
			if remote != "origin" {
				if err := fetchBuiltinWorktreeRemote(repo, main, remote); err != nil {
					return "", false, err
				}
			}
			if !refExists(dir, "refs/remotes/"+name) {
				return "", false, fmt.Errorf("no branch %q on remote %s", strings.TrimPrefix(name, remote+"/"), remote)
			}
		}
		target, err = ResolveBranch(dir, name)
		if err != nil {
			return "", false, err
		}
		base := builtinBaseBranch(repo)
		if base == "" {
			return "", false, fmt.Errorf("origin/HEAD does not name a default branch")
		}
		if err := refuseDefaultBranch(dir, target.Branch, base); err != nil {
			return "", false, err
		}
		if path, found, err := builtinReuseWorktree(common, root, target.Branch); found || err != nil {
			return path, false, err
		}
		if start == "" {
			start = plumbing.NewRemoteReferenceName("origin", base)
		}
	}
	if err := validateWorktreeBranch(target.Branch); err != nil {
		return "", false, err
	}
	branch := plumbing.NewBranchReferenceName(target.Branch)
	existing, err := repo.Reference(branch, false)
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", false, err
	}
	if existing != nil {
		start = branch
	} else if target.Remote != "" {
		start = plumbing.ReferenceName(target.upstreamRef())
	}
	tip, err := builtinCommitOf(repo, start)
	if err != nil {
		return "", false, fmt.Errorf("resolve %s to start %q: %w", start, target.Branch, err)
	}
	if err := realMkdirAll(main, root); err != nil {
		return "", false, err
	}
	if err := checkWorktreesRoot(main, root); err != nil {
		return "", false, err
	}
	// Unlike read/reuse, writing a new checkout may not follow even an
	// internal link: it could make the same folder the root of two projects.
	if real, err := filepath.EvalSymlinks(root); err != nil || real != root {
		return "", false, fmt.Errorf("refusing linked worktrees root %s", root)
	}
	if err := writeWorktreesIgnore(root); err != nil {
		return "", false, err
	}
	path := filepath.Join(root, BranchDirName(target.Branch))
	if err := createBuiltinWorktree(repo, common, path, branch, tip, existing == nil, target); err != nil {
		return "", false, err
	}
	return path, true, nil
}

func validateWorktreeBranch(name string) error {
	if name == "HEAD" || strings.HasPrefix(name, "-") || BranchDirName(name) == "" {
		return fmt.Errorf("invalid branch name %q", name)
	}
	if err := plumbing.NewBranchReferenceName(name).Validate(); err != nil {
		return fmt.Errorf("invalid branch name %q: %w", name, err)
	}
	return nil
}

func fetchBuiltinWorktreeRemote(repo *git.Repository, main, name string) error {
	remote, err := builtinWorktreeRemote(repo, main, name)
	if err != nil {
		return fmt.Errorf("refresh %s before creating a worktree: %w", name, err)
	}
	return refreshBuiltinWorktreeRemote(remote)
}

func builtinWorktreeRemote(repo *git.Repository, main, name string) (*git.Remote, error) {
	remote, err := repo.Remote(name)
	if err != nil {
		return nil, err
	}
	cfg := *remote.Config()
	cfg.URLs = append([]string(nil), cfg.URLs...)
	for i, url := range cfg.URLs {
		if ep, err := transport.NewEndpoint(url); err == nil && ep.Protocol == "file" && ep.Host == "" && !strings.Contains(url, "://") && !filepath.IsAbs(filepath.FromSlash(url)) {
			cfg.URLs[i] = filepath.Join(main, filepath.FromSlash(url))
		}
	}
	return git.NewRemote(repo.Storer, &cfg), nil
}

func refreshBuiltinWorktreeRemote(remote *git.Remote) error {
	installFileTransport()
	var specs []string
	for _, spec := range remote.Config().Fetch {
		specs = append(specs, spec.String())
	}
	if dst := unsafeRefspecDestination(specs); dst != "" {
		return fmt.Errorf("remote %s: not refreshed, its fetch refspec writes to %s outside refs/remotes/", remote.Config().Name, dst)
	}
	if err := remote.Fetch(&git.FetchOptions{Tags: git.NoTags}); err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("refresh %s before creating a worktree: %s", remote.Config().Name, redactURLCredentials(err.Error()))
	}
	return nil
}

func refreshBuiltinOrigin(repo *git.Repository, main string) error {
	remote, err := builtinWorktreeRemote(repo, main, "origin")
	if err != nil {
		return fmt.Errorf("refresh origin before creating a worktree: %w", err)
	}
	if err := refreshBuiltinWorktreeRemote(remote); err != nil {
		return err
	}
	refs, err := remote.List(&git.ListOptions{})
	if err != nil {
		return fmt.Errorf("resolve origin/HEAD: %s", redactURLCredentials(err.Error()))
	}
	for _, ref := range refs {
		if ref.Name() != plumbing.HEAD || ref.Type() != plumbing.SymbolicReference || !ref.Target().IsBranch() {
			continue
		}
		tracked := plumbing.NewRemoteReferenceName("origin", ref.Target().Short())
		if _, err := repo.Reference(tracked, true); err != nil {
			return fmt.Errorf("resolve origin/HEAD: %w", err)
		}
		return repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.NewRemoteHEADReferenceName("origin"), tracked))
	}
	return fmt.Errorf("origin/HEAD does not name a default branch")
}

func builtinCommitOf(repo *git.Repository, name plumbing.ReferenceName) (plumbing.Hash, error) {
	ref, err := repo.Reference(name, true)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	_, err = repo.CommitObject(ref.Hash())
	return ref.Hash(), err
}

func lockBuiltinWorktrees(common string) (func(), error) {
	path := filepath.Join(common, "coddy-worktrees.lock")
	if info, err := os.Lstat(path); (!os.IsNotExist(err) && err != nil) || (err == nil && !info.Mode().IsRegular()) {
		return nil, fmt.Errorf("worktree lock %s is not a regular file", path)
	}
	unlock, acquired, err := platform.TryLockFile(path)
	if err != nil {
		return nil, fmt.Errorf("lock worktrees in %s: %w", common, err)
	}
	if !acquired {
		return nil, fmt.Errorf("worktrees in %s are already locked or locking is unavailable", common)
	}
	return unlock, nil
}

func builtinReuseWorktree(common, root, branch string) (string, bool, error) {
	if headRefBranch(common) == branch {
		return "", false, fmt.Errorf("branch %q is checked out in the main checkout; switch it away before creating a worktree", branch)
	}
	for _, wt := range builtinWorktreeEntries(common) {
		if wt.Branch != branch {
			continue
		}
		if _, err := os.Lstat(wt.Path); os.IsNotExist(err) {
			if wt.Locked {
				return "", false, fmt.Errorf("the missing worktree %s for %q is locked", wt.Path, branch)
			}
			if err := pruneBuiltinWorktrees(common); err != nil {
				return "", false, err
			}
			continue
		}
		owner, registered := MainCheckoutFolder(wt.Path)
		gitDir, _, opened := gitDirs(wt.Path)
		if !registered || !opened || owner != filepath.Dir(common) || gitDir != wt.admin {
			return "", false, fmt.Errorf("worktree %s for %q is not an intact linked checkout", wt.Path, branch)
		}
		if isManagedWorktree(filepath.Dir(common), wt.Path) {
			if err := writeWorktreesIgnore(root); err != nil {
				return "", false, err
			}
		}
		return wt.Path, true, nil
	}
	return "", false, nil
}

func createBuiltinWorktree(repo *git.Repository, common, path string, branch plumbing.ReferenceName, tip plumbing.Hash, newBranch bool, target BranchTarget) (err error) {
	adminRoot := filepath.Join(common, "worktrees")
	if err := os.Mkdir(adminRoot, 0o755); err != nil && !os.IsExist(err) {
		return err
	}
	if info, err := os.Lstat(adminRoot); err != nil || !info.IsDir() {
		return fmt.Errorf("worktree storage %s is not a real directory", adminRoot)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		return fmt.Errorf("create worktree %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, removeBuiltinWorktreePath(filepath.Dir(path), path))
		}
	}()
	// A unique administrative name also handles Git-created worktrees with
	// the same basename. The destination itself is reserved without clobbering.
	admin, err := os.MkdirTemp(adminRoot, filepath.Base(path)+"-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, removeBuiltinWorktreePath(adminRoot, admin))
		}
	}()
	if strings.ContainsAny(path+admin, "\n\r") {
		return fmt.Errorf("a worktree path cannot contain a newline")
	}
	if err := os.WriteFile(filepath.Join(admin, "locked"), []byte("initializing\n"), 0o644); err != nil {
		return err
	}
	storage := filesystem.NewStorage(dotgit.NewRepositoryFilesystem(osfs.New(admin), osfs.New(common)), cache.NewObjectLRUDefault())
	if err := storage.SetReference(plumbing.NewHashReference(plumbing.HEAD, tip)); err != nil {
		return err
	}
	checkout, err := git.Open(storage, osfs.New(path, osfs.WithBoundOS()))
	if err != nil {
		return err
	}
	wt, err := checkout.Worktree()
	if err != nil {
		return err
	}
	if err := wt.Reset(&git.ResetOptions{Commit: tip, Mode: git.HardReset}); err != nil {
		return fmt.Errorf("populate worktree %s: %w", path, err)
	}
	for file, body := range map[string]string{
		"commondir": "../..\n",
		"gitdir":    filepath.ToSlash(filepath.Join(path, ".git")) + "\n",
	} {
		if err := os.WriteFile(filepath.Join(admin, file), []byte(body), 0o644); err != nil {
			return err
		}
	}
	if err := writeExclusive(filepath.Join(path, ".git"), "gitdir: "+filepath.ToSlash(admin)+"\n"); err != nil {
		return err
	}
	if newBranch {
		var configureTracking func() error
		if target.Remote != "" {
			configureTracking = func() error { return trackBuiltinWorktreeBranch(common, target) }
		}
		if err := createBuiltinRefBeforePublish(repo, common, branch, tip, configureTracking); err != nil {
			return err
		}
		// After the branch is published, retain it on failure: another Git
		// process could already be using it. Never risk deleting that work.
	}
	if err := storage.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, branch)); err != nil {
		return err
	}
	return os.Remove(filepath.Join(admin, "locked"))
}

func writeExclusive(path, contents string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(contents)
	return errors.Join(err, f.Close())
}

func createBuiltinRef(repo *git.Repository, common string, name plumbing.ReferenceName, tip plumbing.Hash) error {
	return createBuiltinRefBeforePublish(repo, common, name, tip, nil)
}

func createBuiltinRefBeforePublish(repo *git.Repository, common string, name plumbing.ReferenceName, tip plumbing.Hash, beforePublish func() error) error {
	if err := name.Validate(); err != nil {
		return err
	}
	file := filepath.Join(common, filepath.FromSlash(name.String()))
	if err := realMkdirAll(common, filepath.Dir(file)); err != nil {
		return err
	}
	lock := file + ".lock"
	if err := writeExclusive(lock, tip.String()+"\n"); err != nil {
		return err
	}
	owned := true
	defer func() {
		if owned {
			_ = os.Remove(lock)
		}
	}()
	if _, err := repo.Reference(name, false); !errors.Is(err, plumbing.ErrReferenceNotFound) {
		if err != nil {
			return err
		}
		return fmt.Errorf("ref %s already exists", name)
	}
	// Hold the ref lock before touching the tracking config, and publish
	// the branch only after its upstream configuration succeeds.
	if beforePublish != nil {
		if err := beforePublish(); err != nil {
			return err
		}
	}
	if err := os.Rename(lock, file); err != nil {
		return err
	}
	owned = false
	return nil
}

// realMkdirAll works below an already validated root without writing through
// a link to a different directory.
func realMkdirAll(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("directory %s is outside %s", dir, root)
	}
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		root = filepath.Join(root, part)
		if err := os.Mkdir(root, 0o755); err != nil && !os.IsExist(err) {
			return err
		}
		if fi, err := os.Lstat(root); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s is not a real directory", root)
		}
	}
	return nil
}

func trackBuiltinWorktreeBranch(common string, target BranchTarget) error {
	path := filepath.Join(common, "config")
	lock := path + ".lock"
	if err := writeExclusive(lock, ""); err != nil {
		return err
	}
	owned := true
	defer func() {
		if owned {
			_ = os.Remove(lock)
		}
	}()
	body, err := readSmallFile(path, configFileLimit)
	if err != nil {
		return err
	}
	cfg := gitconfig.NewConfig()
	if err := cfg.Unmarshal(body); err != nil {
		return err
	}
	merge := plumbing.NewBranchReferenceName(target.Branch)
	if existing := cfg.Branches[target.Branch]; existing != nil {
		if existing.Remote != target.Remote || existing.Merge != merge {
			return fmt.Errorf("branch %q already has different tracking configuration", target.Branch)
		}
		return nil
	}
	// Append just this section. Re-encoding the whole file changes syntax
	// and drops the user's comments, even in unrelated sections.
	section := gitformat.New()
	section.Section("branch").Subsection(target.Branch).SetOption("remote", target.Remote).SetOption("merge", merge.String())
	buf := bytes.NewBuffer(body)
	buf.WriteByte('\n')
	if err := gitformat.NewEncoder(buf).Encode(section); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(lock, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(lock, info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Rename(lock, path); err != nil {
		return err
	}
	owned = false
	return nil
}

func isManagedWorktree(main, path string) bool {
	root := WorktreesRoot(main)
	if real, err := filepath.EvalSymlinks(root); err != nil || real != root {
		return false
	}
	if path == root || resolveExisting(path) != path {
		return false
	}
	if fi, err := os.Lstat(path); (!os.IsNotExist(err) && err != nil) || (err == nil && !fi.IsDir()) {
		return false
	}
	return isInside(root, path)
}

func pruneBuiltinWorktrees(common string) error {
	for _, wt := range builtinWorktreeEntries(common) {
		if wt.Locked {
			continue
		}
		if _, err := os.Lstat(wt.Path); !os.IsNotExist(err) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(wt.admin, "locked")); !os.IsNotExist(err) {
			continue
		}
		if err := removeBuiltinWorktreePath(filepath.Join(common, "worktrees"), wt.admin); err != nil {
			return err
		}
	}
	return nil
}
