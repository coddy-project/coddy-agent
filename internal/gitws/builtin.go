package gitws

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/server"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

// This file is the built-in backend used when the git binary is not on PATH:
// the same answers, computed with go-git instead of child processes.

// openRepo opens the repository holding dir, following a `.git` file into a
// linked worktree and the commondir behind it the way git itself does.
func openRepo(dir string) (*git.Repository, error) {
	gitDir, commonDir, ok := gitDirs(dir)
	if !ok {
		return git.PlainOpen(dir)
	}
	if gitDir == commonDir {
		return git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true})
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, _, ok = nearestDotGit(root)
	if !ok {
		return nil, git.ErrRepositoryNotExists
	}
	// go-git v5.19.2's common-directory discovery leaves commondir open.
	// Reuse the paths gitDirs already read and closed, so Windows can remove
	// or replace the worktree immediately after a repository operation.
	fs := dotgit.NewRepositoryFilesystem(osfs.New(gitDir), osfs.New(commonDir))
	return git.Open(filesystem.NewStorage(fs, cache.NewObjectLRUDefault()), osfs.New(root))
}

// gitDirs resolves the git dir and the common dir governing dir without the
// git binary: it walks up to the first `.git`, reads a `.git` file's `gitdir:`
// pointer when it is one, and follows `<git dir>/commondir` to the storage
// shared by every linked worktree. The pointer files are read with
// readSmallFile, so a `.git` or a `commondir` that is a link, a FIFO, a device
// or oversized answers "not a repository" at once instead of holding the
// caller (the comparison runs this before any cancellable git call).
func gitDirs(dir string) (gitDir, commonDir string, ok bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", false
	}
	for d := abs; ; {
		entry := filepath.Join(d, ".git")
		// Stat, not Lstat: a .git that is a link to a directory is one, as
		// git reads it.
		fi, err := os.Stat(entry)
		switch {
		case err != nil:
			// Nothing here; keep walking up.
		case fi.IsDir():
			gitDir = entry
		default:
			body, err := readSmallFile(entry, pointerFileLimit)
			if err != nil {
				return "", "", false
			}
			target, found := strings.CutPrefix(strings.TrimSpace(string(body)), "gitdir:")
			if !found {
				return "", "", false
			}
			gitDir = strings.TrimSpace(target)
			if !filepath.IsAbs(gitDir) {
				gitDir = filepath.Join(d, gitDir)
			}
		}
		if gitDir != "" {
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", "", false
		}
		d = parent
	}
	commonDir = gitDir
	switch body, err := readSmallFile(filepath.Join(gitDir, "commondir"), pointerFileLimit); {
	case err == nil:
		commonDir = strings.TrimSpace(string(body))
		if !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(gitDir, commonDir)
		}
	case !errors.Is(err, fs.ErrNotExist):
		// A commondir that is there but cannot be read as a pointer file
		// is not a repository git would open; only its absence means a
		// git dir that is its own common dir.
		return "", "", false
	}
	return filepath.Clean(gitDir), filepath.Clean(commonDir), true
}

// headRefBranch reads a git dir's HEAD file and reports the branch it names,
// empty when HEAD is detached or unreadable.
func headRefBranch(gitDir string) string {
	body, err := readSmallFile(filepath.Join(gitDir, "HEAD"), pointerFileLimit)
	if err != nil {
		return ""
	}
	target, found := strings.CutPrefix(strings.TrimSpace(string(body)), "ref:")
	if !found {
		return ""
	}
	ref := strings.TrimSpace(target)
	if !strings.HasPrefix(ref, "refs/heads/") {
		return ""
	}
	return strings.TrimPrefix(ref, "refs/heads/")
}

// builtinWorktrees lists the checkouts of a repository by hand: the main one
// is the parent of a common dir named .git, the linked ones are the folders
// under <common>/worktrees, ordered by name the way ReadDir already returns
// them.
func builtinWorktrees(commonDir string) []Worktree {
	var list []Worktree
	if filepath.Base(commonDir) == ".git" {
		list = append(list, Worktree{
			Path:   filepath.Dir(commonDir),
			Branch: headRefBranch(commonDir),
			Main:   true,
		})
	}
	for _, entry := range builtinWorktreeEntries(commonDir) {
		list = append(list, entry.Worktree)
	}
	return list
}

type builtinWorktreeEntry struct {
	Worktree
	admin string
}

func builtinWorktreeEntries(common string) []builtinWorktreeEntry {
	root := filepath.Join(common, "worktrees")
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var worktrees []builtinWorktreeEntry
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		admin := filepath.Join(root, entry.Name())
		storedCommon, ok := worktreePointer(admin, "commondir")
		if !ok || storedCommon != common {
			continue
		}
		dotGit, ok := worktreePointer(admin, "gitdir")
		if !ok || filepath.Base(dotGit) != ".git" {
			continue
		}
		_, err := os.Lstat(filepath.Join(admin, "locked"))
		worktrees = append(worktrees, builtinWorktreeEntry{Worktree: Worktree{
			Path: filepath.Dir(dotGit), Branch: headRefBranch(admin), Locked: !os.IsNotExist(err),
		}, admin: admin})
	}
	return worktrees
}

func worktreePointer(admin, name string) (string, bool) {
	body, err := readSmallFile(filepath.Join(admin, name), pointerFileLimit)
	if err != nil {
		return "", false
	}
	path := strings.TrimSpace(string(body))
	if path == "" || strings.ContainsAny(path, "\n\r\x00") {
		return "", false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(admin, path)
	}
	return filepath.Clean(path), true
}

// builtinBaseBranch reads origin/HEAD without contacting the remote, like the
// git path's `symbolic-ref` call.
func builtinBaseBranch(repo *git.Repository) string {
	ref, err := repo.Reference(plumbing.NewRemoteHEADReferenceName("origin"), false)
	if err != nil || ref.Type() != plumbing.SymbolicReference {
		return ""
	}
	branch, _ := strings.CutPrefix(ref.Target().String(), "refs/remotes/origin/")
	return branch
}

// builtinDescribe is Describe without the git binary: the worktree root comes
// from go-git, the worktree list from the filesystem layout gitDirs found.
func builtinDescribe(info Info) Info {
	repo, err := openRepo(info.Path)
	if err != nil {
		return info
	}
	// A bare repository has no working copy, and `git rev-parse
	// --show-toplevel` refuses it: neither is it a workspace here.
	wt, err := repo.Worktree()
	if err != nil || wt == nil {
		return info
	}
	info.IsGitRepo = true
	toplevel := wt.Filesystem.Root()
	if head, err := repo.Head(); err == nil && head.Name().IsBranch() {
		info.Branch = head.Name().Short()
	}
	if iter, err := repo.Branches(); err == nil {
		_ = iter.ForEach(func(ref *plumbing.Reference) error {
			info.Branches = append(info.Branches, ref.Name().Short())
			return nil
		})
		sort.Strings(info.Branches)
	}
	if _, common, ok := gitDirs(info.Path); ok {
		info.Worktrees = builtinWorktrees(common)
	}
	info.BaseBranch = builtinBaseBranch(repo)
	if len(info.Worktrees) > 0 {
		info.RepoRoot = info.Worktrees[0].Path
		info.IsWorktree = !samePath(toplevel, info.RepoRoot)
	} else {
		info.RepoRoot = toplevel
	}
	return info
}

// builtinMainCheckoutRoot identifies the main checkout through the common dir
// the way `git rev-parse --git-common-dir` does.
func builtinMainCheckoutRoot(dir string) string {
	_, common, ok := gitDirs(dir)
	if !ok || filepath.Base(common) != ".git" {
		return ""
	}
	return filepath.Dir(common)
}

// builtinCheckout switches branches in place. Unlike `git checkout` it refuses
// whenever tracked files carry uncommitted changes, so nothing a checkout would
// discard is ever at risk; untracked files do not count.
func builtinCheckout(dir, branch string) error {
	repo, err := openRepo(dir)
	if err != nil {
		return err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return err
	}
	if err := refuseUncommitted(wt); err != nil {
		return err
	}
	return wt.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName(branch),
	})
}

// fileTransportOnce installs go-git's in-process server for the file
// protocol. The stock file transport runs git-upload-pack, which is the very
// binary this backend replaces, so local paths and file:// URLs need the
// in-process one.
var fileTransportOnce sync.Once

func installFileTransport() {
	fileTransportOnce.Do(func() {
		client.InstallProtocol("file", knownHavesTransport{server.NewClient(fileLoader{})})
	})
}

// knownHavesTransport fixes one gap of go-git's in-process server: it walks
// every commit the client says it has, and a commit only the client has - a
// local commit not pushed yet - ends the fetch with "object not found".
// git-upload-pack ignores such a have; this wrapper drops it before the
// server sees it.
type knownHavesTransport struct {
	transport.Transport
}

func (t knownHavesTransport) NewUploadPackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	session, err := t.Transport.NewUploadPackSession(ep, auth)
	if err != nil {
		return nil, err
	}
	sto, err := fileLoader{}.Load(ep)
	if err != nil {
		return nil, err
	}
	return knownHavesSession{UploadPackSession: session, storer: sto}, nil
}

type knownHavesSession struct {
	transport.UploadPackSession
	storer storer.Storer
}

func (s knownHavesSession) UploadPack(ctx context.Context, req *packp.UploadPackRequest) (*packp.UploadPackResponse, error) {
	known := req.Haves[:0:0]
	for _, h := range req.Haves {
		if s.storer.HasEncodedObject(h) == nil {
			known = append(known, h)
		}
	}
	req.Haves = known
	return s.UploadPackSession.UploadPack(ctx, req)
}

// fileLoader serves repositories to the in-process file transport. The
// package's own filesystem loader hands the worktree root to a storage that
// expects the .git dir itself, so a non-bare checkout advertises no refs
// through it; opening the repository directly serves both kinds.
type fileLoader struct{}

func (fileLoader) Load(ep *transport.Endpoint) (storer.Storer, error) {
	// A file URL that names a host other than localhost (and, on Windows, a
	// drive letter) is a UNC path. Folding it onto the current drive would
	// open a repository the URL never named, so it is refused outright.
	if ep.Host != "" && !strings.EqualFold(ep.Host, "localhost") && !windowsDriveHost(ep.Host) {
		return nil, fmt.Errorf("file URL names the host %q: only a local path is supported", ep.Host)
	}
	path := ep.Path
	if windowsDriveHost(ep.Host) {
		// go-git parses file://C:/repo as Host C and Path /repo, which
		// otherwise opens /repo on the process's current drive. Standard
		// file:///C:/repo URLs instead carry /C:/repo in Path.
		path = ep.Host + ":" + path
	} else if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	repo, err := git.PlainOpen(path)
	if err != nil {
		return nil, transport.ErrRepositoryNotFound
	}
	return repo.Storer, nil
}

// windowsDriveHost reports whether the host part of a file URL is a single
// Windows drive letter, the file://C:/repo spelling.
func windowsDriveHost(host string) bool {
	return runtime.GOOS == "windows" && len(host) == 1 &&
		((host[0] >= 'A' && host[0] <= 'Z') || (host[0] >= 'a' && host[0] <= 'z'))
}

// builtinClone is Clone without the git binary: a shallow clone, with the ref
// tried as a branch first and as a tag when no such branch exists.
//
// Like git, it refuses a destination that already holds something, and a
// failed attempt only clears what it wrote itself: an empty folder that was
// there before stays, and nothing else is ever removed.
func builtinClone(url, ref, dest string) error {
	preexisting := false
	if entries, err := os.ReadDir(dest); err == nil {
		if len(entries) > 0 {
			return fmt.Errorf("destination path %s already exists and is not an empty directory", dest)
		}
		preexisting = true
	} else if _, statErr := os.Lstat(dest); statErr == nil {
		return fmt.Errorf("destination path %s already exists and is not a directory", dest)
	}
	cleanup := func() {
		if !preexisting {
			_ = os.RemoveAll(dest)
			return
		}
		entries, _ := os.ReadDir(dest)
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dest, e.Name()))
		}
	}
	installFileTransport()
	opts := git.CloneOptions{URL: url, Depth: 1}
	// The in-process file transport does not speak the shallow capability, so
	// a local path or file:// URL is cloned in full.
	if ep, err := transport.NewEndpoint(url); err == nil && ep.Protocol == "file" {
		opts.Depth = 0
	}
	if ref == "" {
		_, err := git.PlainClone(dest, false, &opts)
		if err != nil {
			cleanup()
			return err
		}
		return nil
	}
	var lastErr error
	for _, name := range []plumbing.ReferenceName{
		plumbing.NewBranchReferenceName(ref),
		plumbing.NewTagReferenceName(ref),
	} {
		attempt := opts
		attempt.ReferenceName = name
		attempt.SingleBranch = true
		if _, err := git.PlainClone(dest, false, &attempt); err != nil {
			// A failed clone leaves a partial directory behind; the next
			// attempt needs it gone, and so does the caller on a failure.
			cleanup()
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

// builtinPull fast-forwards through go-git; already-up-to-date is success.
func builtinPull(dir string) error {
	installFileTransport()
	repo, err := openRepo(dir)
	if err != nil {
		return err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return err
	}
	if err := wt.Pull(&git.PullOptions{RemoteName: "origin"}); err != nil &&
		!errors.Is(err, git.NoErrAlreadyUpToDate) {
		return err
	}
	return nil
}
