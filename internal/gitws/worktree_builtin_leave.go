package gitws

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage"
)

func builtinWorktreeOf(dir string) (LinkedWorktree, error) {
	_, top, common, err := worktreeRepository(dir)
	if err != nil {
		return LinkedWorktree{}, fmt.Errorf("%w: %v", ErrNotLinkedWorktree, err)
	}
	main := filepath.Dir(common)
	gitDir, _, _ := gitDirs(top)
	for _, entry := range builtinWorktreeEntries(common) {
		if gitDir == entry.admin && samePath(top, entry.Path) {
			return LinkedWorktree{Path: top, Branch: entry.Branch, MainCheckout: main, Managed: isManagedWorktree(main, top)}, nil
		}
	}
	return LinkedWorktree{}, fmt.Errorf("%w: %s is the main checkout", ErrNotLinkedWorktree, main)
}

func builtinInspectWorktree(wt LinkedWorktree) (WorktreeState, error) {
	var state WorktreeState
	actual, err := builtinWorktreeOf(wt.Path)
	if err != nil {
		return state, err
	}
	if !samePath(actual.Path, wt.Path) || !samePath(actual.MainCheckout, wt.MainCheckout) || actual.Branch != wt.Branch {
		return state, fmt.Errorf("the registration of worktree %s changed", wt.Path)
	}
	gitDir, _, _ := gitDirs(actual.Path)
	_, err = os.Lstat(filepath.Join(gitDir, "locked"))
	state.Locked = !os.IsNotExist(err)
	bw, err := openBuiltinWorktreeStatus(actual.Path)
	if err != nil {
		return state, err
	}
	state.Uncommitted = builtinWorktreeChanges(bw)
	head, err := builtinCommitOf(bw.repo, plumbing.HEAD)
	if err != nil {
		return state, err
	}
	loose, err := builtinUniqueCommits(bw.repo, head, "", false, true)
	if err != nil {
		return state, err
	}
	if len(loose) > 0 {
		state.LooseCommit = loose[0].String()
	}
	unpushed, err := builtinUniqueCommits(bw.repo, head, "", true, false)
	if err != nil {
		return state, err
	}
	state.Unpushed = len(unpushed)
	return state, scanBuiltinWorktreeSafety(bw, &state)
}

func builtinWorktreeChanges(bw *builtinWorkspace) int {
	// Git's normal untracked status groups a wholly untracked folder into a
	// single entry. Tracked ancestors prevent that grouping.
	idx, err := bw.repo.Storer.Index()
	tracked := map[string]bool{}
	if err == nil {
		for _, entry := range idx.Entries {
			for p := slashDir(entry.Name); p != "" && !tracked[p]; p = slashDir(p) {
				tracked[p] = true
			}
		}
	}
	untracked := map[string]bool{}
	n := 0
	for path, s := range bw.status {
		if s.Worktree == git.Untracked && s.Staging == git.Untracked {
			for p := slashDir(path); p != "" && !tracked[p]; p = slashDir(p) {
				path = p
			}
			untracked[path] = true
		} else if s.Worktree != git.Unmodified || s.Staging != git.Unmodified {
			n++
		}
	}
	return n + len(untracked)
}

func scanBuiltinWorktreeSafety(bw *builtinWorkspace, state *WorktreeState) error {
	idx, err := bw.repo.Storer.Index()
	if err != nil {
		return err
	}
	submodules := map[string]bool{}
	for _, entry := range idx.Entries {
		// Status skips these entries. An absent sparse-checkout file is
		// already held by the index, but a present one may have local edits.
		if entry.SkipWorktree {
			if _, err := bw.wt.Filesystem.Lstat(entry.Name); !os.IsNotExist(err) {
				return fmt.Errorf("cannot check worktree safety: skip-worktree path %q is present or inaccessible", entry.Name)
			}
		}
		if entry.Mode == filemode.Submodule {
			submodules[entry.Name] = true
		}
	}
	if gitDir, _, ok := gitDirs(bw.root); ok {
		// An initialized submodule can have objects in the administrative
		// directory even if its working tree or .git file was deleted.
		if _, err := os.Lstat(filepath.Join(gitDir, "modules")); !os.IsNotExist(err) {
			state.Submodules = true
		}
	}
	return filepath.WalkDir(bw.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == bw.root || !entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(bw.root, path)
		if err != nil {
			return err
		}
		if entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			if submodules[filepath.ToSlash(rel)] {
				state.Submodules = true
			} else {
				state.Nested = append(state.Nested, filepath.ToSlash(rel))
			}
			return filepath.SkipDir
		} else if !os.IsNotExist(err) {
			return err
		}
		return nil
	})
}

func builtinUniqueCommits(repo *git.Repository, head plumbing.Hash, branch string, onlyRemotes, once bool) ([]plumbing.Hash, error) {
	refs, err := repo.References()
	if err != nil {
		return nil, err
	}
	var other []plumbing.Hash
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		name := ref.Name()
		if !name.IsRemote() && (onlyRemotes || (!name.IsTag() && (!name.IsBranch() || name.Short() == branch))) {
			return nil
		}
		if ref.Type() == plumbing.SymbolicReference {
			// Alias refs such as origin/HEAD do not hold additional commits.
			return nil
		}
		hash := ref.Hash()
		if name.IsTag() {
			for depth := 0; ; depth++ {
				obj, err := repo.Object(plumbing.AnyObject, hash)
				if err != nil {
					return err
				}
				if tag, ok := obj.(*object.Tag); ok {
					if depth == 32 {
						return fmt.Errorf("tag %s exceeds 32 annotated tags", name)
					}
					hash = tag.Target
					continue
				}
				if obj.Type() != plumbing.CommitObject {
					return nil
				}
				break
			}
		}
		other = append(other, hash)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, hash := range other {
		if hash == head {
			return nil, nil
		}
	}
	return builtinCommitDifference(repo, []plumbing.Hash{head}, other, once)
}

func builtinCommitDifference(repo *git.Repository, heads, negative []plumbing.Hash, once bool) ([]plumbing.Hash, error) {
	if len(heads) == 1 {
		for _, n := range negative {
			if heads[0] == n {
				return nil, nil
			}
		}
	}
	shallow, err := repo.Storer.Shallow()
	if err != nil {
		return nil, err
	}
	boundary := map[plumbing.Hash]bool{}
	for _, hash := range shallow {
		boundary[hash] = true
	}
	known := map[plumbing.Hash]bool{}
	visit := func(queue []plumbing.Hash, collect bool) ([]plumbing.Hash, error) {
		var exclusive []plumbing.Hash
		for len(queue) > 0 {
			hash := queue[0]
			queue = queue[1:]
			if known[hash] {
				continue
			}
			known[hash] = true
			commit, err := repo.CommitObject(hash)
			if err != nil {
				return nil, err
			}
			if collect {
				exclusive = append(exclusive, hash)
				if once {
					return exclusive, nil
				}
			}
			if !boundary[hash] {
				queue = append(queue, commit.ParentHashes...)
			}
		}
		return exclusive, nil
	}
	if _, err := visit(negative, false); err != nil {
		return nil, err
	}
	return visit(heads, true)
}

// A detached HEAD and an in-memory copy of the index let go-git write the
// stash-shaped objects without touching the actual branch or checkout index.
// Only the resulting objects and snapshot ref are persisted in shared storage.
type snapshotIndex struct {
	storage.Storer
	idx  *index.Index
	head *plumbing.Reference
}

func (s *snapshotIndex) Index() (*index.Index, error) { return s.idx, nil }
func (s *snapshotIndex) SetIndex(idx *index.Index) error {
	s.idx = idx
	return nil
}
func (s *snapshotIndex) Reference(name plumbing.ReferenceName) (*plumbing.Reference, error) {
	if name == plumbing.HEAD {
		return s.head, nil
	}
	return s.Storer.Reference(name)
}
func (s *snapshotIndex) SetReference(ref *plumbing.Reference) error {
	if ref.Name() != plumbing.HEAD {
		return fmt.Errorf("unexpected snapshot ref update: %s", ref.Name())
	}
	s.head = ref
	return nil
}

func builtinSnapshotWorktree(wt LinkedWorktree, common string, now time.Time) (string, error) {
	bw, err := openBuiltinWorktreeStatus(wt.Path)
	if err != nil {
		return "", err
	}
	idx, err := bw.repo.Storer.Index()
	if err != nil {
		return "", err
	}
	for _, entry := range idx.Entries {
		if entry.Stage != 0 {
			return "", fmt.Errorf("cannot save a snapshot with unmerged paths")
		}
	}
	head, err := builtinCommitOf(bw.repo, plumbing.HEAD)
	if err != nil {
		return "", err
	}
	s := &snapshotIndex{Storer: bw.repo.Storer, idx: idx, head: plumbing.NewHashReference(plumbing.HEAD, head)}
	// Missing indexes are represented by a zero-version, empty index. Match
	// read-tree HEAD in that case, without changing the worktree on disk.
	if idx.Version == 0 {
		return "", fmt.Errorf("cannot save a snapshot without an index")
	}
	repo, err := git.Open(s, bw.wt.Filesystem)
	if err != nil {
		return "", err
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return "", err
	}
	worktree.Excludes = bw.wt.Excludes
	sigs := &object.Signature{Name: "Coddy", Email: "coddy@localhost", When: now}
	commitOptions := func(parents ...plumbing.Hash) *git.CommitOptions {
		return &git.CommitOptions{Author: sigs, Committer: sigs, AllowEmptyCommits: true, Parents: parents}
	}
	indexTip, err := worktree.Commit("index on "+branchOrHead(wt.Branch), commitOptions(head))
	if err != nil {
		return "", err
	}
	s.head = plumbing.NewHashReference(plumbing.HEAD, head)
	// Remove deletions before staging replacements. Add interprets a former
	// file now occupied by a directory as a request to add its children, and
	// cannot stat a deleted child when an ancestor is now a file.
	s.idx.Entries = slices.DeleteFunc(s.idx.Entries, func(entry *index.Entry) bool {
		status := bw.status[entry.Name]
		return status != nil && status.Worktree == git.Deleted
	})
	// Status already excludes untracked, ignored paths. Add each change
	// explicitly: go-git's Add(All) also skips tracked paths matching Excludes.
	for path, status := range bw.status {
		if status.Worktree == git.Unmodified || status.Worktree == git.Deleted {
			continue
		}
		// Reading a socket, FIFO or device can block or lose data.
		fi, err := bw.wt.Filesystem.Lstat(path)
		if err != nil || (!fi.Mode().IsRegular() && fi.Mode()&os.ModeSymlink == 0) {
			return "", fmt.Errorf("cannot save a snapshot of %s: unsupported or inaccessible file", path)
		}
		if err := worktree.AddWithOptions(&git.AddOptions{Path: path, SkipStatus: true}); err != nil {
			return "", fmt.Errorf("add %s to snapshot: %w", path, err)
		}
	}
	tip, err := worktree.Commit("Uncommitted work saved by Coddy before removing "+branchOrHead(wt.Branch), commitOptions(head, indexTip))
	if err != nil {
		return "", err
	}
	name := BranchDirName(wt.Branch)
	if name == "" {
		name = filepath.Base(wt.Path)
	}
	ref := SnapshotRefPrefix + name + "-" + now.UTC().Format("20060102T150405Z") + "-" + tip.String()[:12]
	return ref, createBuiltinRef(bw.repo, common, plumbing.ReferenceName(ref), tip)
}

func builtinRemoveWorktree(wt LinkedWorktree, discard bool) (Removal, error) {
	return builtinRemoveWorktreeWithCheckpoint(wt, discard, nil)
}

func builtinRemoveWorktreeWithCheckpoint(wt LinkedWorktree, discard bool, checkpoint func(isolatedCheckout string)) (Removal, error) {
	var removal Removal
	actual, err := builtinWorktreeOf(wt.Path)
	if err != nil {
		return removal, err
	}
	if !actual.Managed || !samePath(actual.MainCheckout, wt.MainCheckout) || actual.Branch != wt.Branch {
		return removal, fmt.Errorf("refusing to remove unregistered or unmanaged worktree %s", wt.Path)
	}
	gitDir, common, ok := gitDirs(actual.Path)
	if !ok {
		return removal, ErrNotLinkedWorktree
	}
	unlock, err := lockBuiltinWorktrees(common)
	if err != nil {
		return removal, err
	}
	defer unlock()
	checkout, err := captureBuiltinRemovalPath(WorktreesRoot(actual.MainCheckout), actual.Path)
	if err != nil {
		return removal, err
	}
	defer func() { _ = checkout.root.Close() }()
	admin, err := captureBuiltinRemovalPath(filepath.Join(common, "worktrees"), gitDir)
	if err != nil {
		return removal, err
	}
	defer func() { _ = admin.root.Close() }()
	registered, err := builtinWorktreeOf(actual.Path)
	registeredAdmin, registeredCommon, ok := gitDirs(actual.Path)
	if err != nil || registered != actual || !ok || registeredAdmin != gitDir || registeredCommon != common {
		return removal, fmt.Errorf("the registration of worktree %s changed", actual.Path)
	}
	repo, err := openRepo(actual.MainCheckout)
	if err != nil {
		return removal, err
	}
	var expectedTip plumbing.Hash
	checkTip := func() error { return nil }
	if wt.Branch != "" {
		name := plumbing.NewBranchReferenceName(wt.Branch)
		tip, err := builtinCommitOf(repo, name)
		if err != nil {
			return removal, err
		}
		expectedTip = tip
		checkTip = func() error {
			current, err := builtinCommitOf(repo, name)
			if err != nil || current != tip {
				return fmt.Errorf("branch %s changed during removal", wt.Branch)
			}
			return nil
		}
	}
	if err := CheckRemovable(wt, discard); err != nil {
		return removal, err
	}
	st, err := builtinInspectWorktree(wt)
	if err != nil {
		return removal, err
	}
	if st.Uncommitted > 0 {
		if !discard {
			return removal, fmt.Errorf("the worktree %s has uncommitted changes", wt.Path)
		}
		ref, err := builtinSnapshotWorktree(wt, common, time.Now())
		if err != nil {
			return removal, fmt.Errorf("save the uncommitted work of %s before removing it: %w", wt.Path, err)
		}
		removal.Snapshot = ref
	}
	if checkpoint != nil {
		checkpoint("")
	}
	verify := func() error {
		return errors.Join(checkout.verify(), admin.verify(), checkTip())
	}
	if err := verify(); err != nil {
		return removal, err
	}
	if err := checkout.isolate(); err != nil {
		return removal, err
	}
	if err := checkout.verify(); err != nil {
		return removal, err
	}
	if err := admin.verify(); err != nil {
		return removal, fmt.Errorf("checkout saved at %s: %w", checkout.path(), err)
	}
	if err := admin.isolate(); err != nil {
		return removal, fmt.Errorf("checkout saved at %s: %w", checkout.path(), err)
	}
	if checkpoint != nil {
		checkpoint(checkout.path())
	}
	if err := verify(); err != nil {
		return removal, fmt.Errorf("checkout and registration saved at %s and %s: %w", checkout.path(), admin.path(), err)
	}
	if err := checkout.remove(); err != nil {
		return removal, fmt.Errorf("registration saved at %s: %w", admin.path(), err)
	}
	if err := admin.remove(); err != nil {
		return removal, err
	}
	if wt.Branch != "" {
		removal.BranchDeleted, removal.BranchKept = builtinDeleteHeldBranch(actual.MainCheckout, common, wt.Branch, expectedTip)
	}
	return removal, nil
}

// removeBuiltinWorktreePath is used for creation rollback and stale metadata.
func removeBuiltinWorktreePath(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("refusing to remove %s outside %s", path, root)
	}
	if real, err := filepath.EvalSymlinks(root); err != nil || real != root {
		return fmt.Errorf("refusing to remove %s through linked or missing root %s", path, root)
	}
	storage, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = storage.Close() }()
	if !realFolders(storage, rel) {
		return fmt.Errorf("refusing to remove linked path %s", path)
	}
	return storage.RemoveAll(rel)
}

type builtinRemovalPath struct {
	root       *os.Root
	rel        string
	quarantine string
	identity   fs.FileInfo
	digest     [sha256.Size]byte
}

func captureBuiltinRemovalPath(parent, path string) (*builtinRemovalPath, error) {
	rel, err := filepath.Rel(parent, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("refusing to remove %s outside %s", path, parent)
	}
	if real, err := filepath.EvalSymlinks(parent); err != nil || real != parent {
		return nil, fmt.Errorf("refusing to remove %s through linked or missing root %s", path, parent)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	p := &builtinRemovalPath{root: root, rel: rel}
	p.identity, p.digest, err = p.measure()
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return p, nil
}

func (p *builtinRemovalPath) path() string { return filepath.Join(p.root.Name(), p.rel) }

func (p *builtinRemovalPath) measure() (fs.FileInfo, [sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	if !realFolders(p.root, p.rel) {
		return nil, digest, fmt.Errorf("refusing to remove linked path %s", p.path())
	}
	info, err := p.root.Lstat(p.rel)
	if err != nil {
		return nil, digest, err
	}
	if !info.IsDir() {
		return nil, digest, fmt.Errorf("%s is not a directory", p.path())
	}
	h := sha256.New()
	err = fs.WalkDir(p.root.FS(), filepath.ToSlash(p.rel), func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(p.rel, filepath.FromSlash(name))
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(h, "%q %d\n", rel, fi.Mode()); err != nil {
			return err
		}
		switch {
		case fi.IsDir():
		case fi.Mode()&os.ModeSymlink != 0:
			target, err := p.root.Readlink(name)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(h, "%q\n", target); err != nil {
				return err
			}
		case fi.Mode().IsRegular():
			f, err := p.root.Open(name)
			if err != nil {
				return err
			}
			current, err := f.Stat()
			if err != nil || !os.SameFile(fi, current) || !current.Mode().IsRegular() {
				_ = f.Close()
				return fmt.Errorf("file changed during removal: %s", name)
			}
			content := sha256.New()
			if _, err := io.Copy(content, f); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			h.Write(content.Sum(nil))
		default:
			return fmt.Errorf("cannot verify unsupported file %s", name)
		}
		return nil
	})
	copy(digest[:], h.Sum(nil))
	return info, digest, err
}

func (p *builtinRemovalPath) verify() error {
	info, digest, err := p.measure()
	if err != nil {
		return fmt.Errorf("verify %s before removal: %w", p.path(), err)
	}
	if !os.SameFile(p.identity, info) || p.digest != digest {
		return fmt.Errorf("%s changed during removal; not deleted", p.path())
	}
	return nil
}

// Move out of the known path before deleting. Never move a quarantined path
// back over a path another writer may now own. Open handles and processes
// with the same privileges can still write after the last verification.
func (p *builtinRemovalPath) isolate() error {
	dir, err := os.MkdirTemp(p.root.Name(), ".coddy-removal-")
	if err != nil {
		return err
	}
	p.quarantine = filepath.Base(dir)
	dest := filepath.Join(p.quarantine, "saved")
	if err := p.root.Rename(p.rel, dest); err != nil {
		_ = p.root.Remove(p.quarantine)
		return err
	}
	p.rel = dest
	return nil
}

func (p *builtinRemovalPath) remove() error {
	if err := p.verify(); err != nil {
		return err
	}
	if err := p.root.RemoveAll(p.rel); err != nil {
		return fmt.Errorf("remove %s: %w", p.path(), err)
	}
	return p.root.Remove(p.quarantine)
}

func builtinDeleteHeldBranch(dir, common, branch string, expectedTip plumbing.Hash) (bool, string) {
	kept := func(reason error) (bool, string) { return false, fmt.Sprintf("branch %s stays: %v", branch, reason) }
	for _, wt := range builtinWorktrees(common) {
		if wt.Branch == branch {
			return kept(fmt.Errorf("checked out in %s", wt.Path))
		}
	}
	repo, err := openRepo(dir)
	if err != nil {
		return kept(err)
	}
	name := plumbing.NewBranchReferenceName(branch)
	if err := name.Validate(); err != nil {
		return kept(err)
	}
	path := filepath.Join(common, filepath.FromSlash(name.String()))
	if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
		return kept(fmt.Errorf("ref is not a standalone loose ref"))
	}
	tip, err := builtinCommitOf(repo, name)
	if err != nil {
		return kept(err)
	}
	if tip != expectedTip {
		return kept(fmt.Errorf("ref changed during removal"))
	}
	commits, err := builtinUniqueCommits(repo, tip, branch, false, false)
	if err != nil {
		return kept(err)
	}
	if len(commits) > 0 {
		return kept(fmt.Errorf("%d commit(s) no other branch, remote branch or tag holds", len(commits)))
	}
	lock := path + ".lock"
	if err := writeExclusive(lock, ""); err != nil {
		return kept(err)
	}
	defer func() { _ = os.Remove(lock) }()
	// Removing a loose ref over a packed ref would revive the packed tip.
	// Keep the branch rather than rewriting the repository's packed refs.
	packed, err := readSmallFile(filepath.Join(common, "packed-refs"), 16<<20)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return kept(err)
	}
	for line := range strings.SplitSeq(string(packed), "\n") {
		if _, ref, ok := strings.Cut(strings.TrimSpace(line), " "); ok && ref == name.String() {
			return kept(fmt.Errorf("ref is also packed"))
		}
	}
	body, err := readSmallFile(path, pointerFileLimit)
	if err != nil || strings.TrimSpace(string(body)) != tip.String() {
		return kept(fmt.Errorf("ref changed or is not direct"))
	}
	if err := os.Remove(path); err != nil {
		return kept(err)
	}
	return true, ""
}

func builtinListWorktreeStatus(dir string) (main, base string, list []WorktreeStatus, err error) {
	repo, _, common, err := worktreeRepository(dir)
	if err != nil {
		return "", "", nil, err
	}
	main, base = filepath.Dir(common), builtinBaseBranch(repo)
	var baseTip plumbing.Hash
	if base != "" {
		baseTip, _ = builtinCommitOf(repo, plumbing.NewRemoteReferenceName("origin", base))
	}
	for _, wt := range builtinWorktrees(common) {
		status := WorktreeStatus{Path: wt.Path, Branch: wt.Branch, Main: wt.Main, Locked: wt.Locked}
		if !wt.Main {
			status.Managed = isManagedWorktree(main, wt.Path)
		}
		checkout, _, registeredCommon, openErr := worktreeRepository(wt.Path)
		if openErr != nil || registeredCommon != common {
			status.Missing = true
			list = append(list, status)
			continue
		}
		if bw, openErr := openBuiltinWorktreeStatus(wt.Path); openErr == nil {
			status.Uncommitted = builtinWorktreeChanges(bw)
		}
		if tip, openErr := builtinCommitOf(checkout, plumbing.HEAD); openErr == nil {
			commit, err := repo.CommitObject(tip)
			if err == nil {
				status.Head = tip.String()[:7]
				status.Subject, _, _ = strings.Cut(strings.TrimSpace(commit.Message), "\n")
				status.CommittedAt = commit.Committer.When.Format(time.RFC3339)
			}
			if unpushed, err := builtinUniqueCommits(repo, tip, "", true, false); err == nil {
				status.Unpushed = len(unpushed)
			}
			if !baseTip.IsZero() {
				if ahead, err := builtinCommitDifference(repo, []plumbing.Hash{tip}, []plumbing.Hash{baseTip}, false); err == nil {
					status.Ahead = len(ahead)
				}
				if behind, err := builtinCommitDifference(repo, []plumbing.Hash{baseTip}, []plumbing.Hash{tip}, false); err == nil {
					status.Behind = len(behind)
				}
			}
		}
		list = append(list, status)
	}
	return main, base, list, nil
}

func openBuiltinWorktreeStatus(dir string) (*builtinWorkspace, error) {
	repo, err := openRepo(dir)
	if err != nil {
		return nil, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	wt.Excludes = builtinExcludePatterns(dir)
	status, err := wt.Status()
	if err != nil {
		return nil, err
	}
	return &builtinWorkspace{repo: repo, wt: wt, root: wt.Filesystem.Root(), status: status}, nil
}
