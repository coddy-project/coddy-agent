package gitws

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinWorktreeRemoteBranch(t *testing.T) {
	dir := initRepo(t)
	mustGit(t, dir, "checkout", "-b", "feature/published")
	writeFile(t, dir, "src/file", "new\n")
	mustGit(t, dir, "add", "src/file")
	mustGit(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-m", "published")
	mustGit(t, dir, "push", "origin", "feature/published")
	mustGit(t, dir, "checkout", "main")
	mustGit(t, dir, "branch", "-D", "feature/published")
	mustGit(t, dir, "update-ref", "-d", "refs/remotes/origin/feature/published")
	origin, err := filepath.Rel(dir, filepath.FromSlash(mustGit(t, dir, "remote", "get-url", "origin")))
	if err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "remote", "set-url", "origin", filepath.ToSlash(origin))
	configFile := filepath.Join(dir, ".git", "config")
	writeFile(t, dir, ".git/config", "# keep this comment\n"+readFile(t, dir, ".git/config"))
	hideGitBinary(t)
	if err := os.WriteFile(configFile+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureWorktree(dir, "origin/feature/published"); err == nil {
		t.Fatal("created a tracking worktree while the config was locked")
	}
	if err := os.Remove(configFile + ".lock"); err != nil {
		t.Fatal(err)
	}
	if refExists(dir, "refs/heads/feature/published") {
		t.Error("failed creation left a local branch without its upstream")
	}
	configBefore := readFile(t, dir, ".git/config")
	const refLock = ".git/refs/heads/feature/published.lock"
	writeFile(t, dir, refLock, "held by another writer\n")
	if _, _, err := EnsureWorktree(dir, "origin/feature/published"); err == nil {
		t.Fatal("created a tracking worktree while its ref was locked")
	}
	if got := readFile(t, dir, ".git/config"); got != configBefore {
		t.Error("failed creation left tracking configuration without a local branch")
	}
	if got := readFile(t, dir, refLock); got != "held by another writer\n" {
		t.Fatalf("failed creation modified another writer's lock: %q", got)
	}
	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(refLock))); err != nil {
		t.Fatal(err)
	}
	path, created, err := EnsureWorktree(dir, "origin/feature/published")
	if err != nil || !created {
		t.Fatalf("open remote worktree = %q, %t, %v", path, created, err)
	}
	if got := readFile(t, path, "src/file"); got != "new\n" {
		t.Fatalf("checkout file = %q", got)
	}
	if got := mustGit(t, path, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/feature/published" {
		t.Fatalf("upstream = %q", got)
	}
	if got := readFile(t, dir, ".git/config"); !strings.HasPrefix(got, "# keep this comment\n") {
		t.Error("config update rewrote unrelated content")
	}
	if got := mustGit(t, path, "status", "--porcelain"); got != "" {
		t.Fatalf("checkout is not clean: %s", got)
	}
	if got := FolderIn(filepath.Join(path, "src"), path); got != filepath.Join(path, "src") {
		t.Fatalf("FolderIn = %s", got)
	}
	wt, err := WorktreeOf(path)
	if err != nil {
		t.Fatal(err)
	}
	if removal, err := RemoveWorktree(wt, false); err != nil || !removal.BranchDeleted {
		t.Fatalf("remove remote-tracking worktree = %+v, %v", removal, err)
	}
	if _, created, err := EnsureWorktree(dir, "origin/feature/published"); err != nil || !created {
		t.Fatalf("reopen remote-tracking worktree = %t, %v", created, err)
	}
}

func TestBuiltinWorktreeReusesUnheldLockFile(t *testing.T) {
	common := t.TempDir()
	writeFile(t, common, "coddy-worktrees.lock", "")
	unlock, err := lockBuiltinWorktrees(common)
	if err != nil {
		t.Fatalf("lock with no holder: %v", err)
	}
	defer unlock()
	if release, err := lockBuiltinWorktrees(common); err == nil {
		release()
		t.Fatal("second holder acquired the lock")
	}
}

func TestBuiltinWorktreeLifecycle(t *testing.T) {
	dir := commitRepo(t, map[string]string{"tracked": "clean\n", ".gitignore": "settings.local\n", ".worktreeinclude": "settings.local\n"})
	dir = normPath(t, dir)
	writeFile(t, dir, "settings.local", "copied\n")
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(dir, "feature/test")
	if err != nil || !opened.Created || len(opened.Included) != 1 || opened.IncludeErr != nil {
		t.Fatalf("open local worktree = %+v, %v", opened, err)
	}
	wt, err := WorktreeOf(opened.Path)
	if err != nil || !wt.Managed || wt.MainCheckout != dir || wt.Branch != "feature/test" {
		t.Fatalf("WorktreeOf = %+v, %v", wt, err)
	}
	mustGit(t, dir, "worktree", "lock", wt.Path)
	if _, _, list, err := ListWorktreeStatus(wt.Path); err != nil || len(list) != 2 || !list[1].Locked || list[1].Uncommitted != 0 || list[1].Head == "" {
		t.Fatalf("ListWorktreeStatus = %+v, %v", list, err)
	}
	if _, err := RemoveWorktree(wt, true); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("remove locked worktree = %v", err)
	}
	mustGit(t, dir, "worktree", "unlock", wt.Path)
	writeFile(t, wt.Path, "tracked", "staged\n")
	mustGit(t, wt.Path, "add", "tracked")
	writeFile(t, wt.Path, "tracked", "unstaged\n")
	writeFile(t, wt.Path, "untracked", "keep me\n")
	if _, err := RemoveWorktree(wt, false); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("remove dirty worktree = %v", err)
	}
	removal, err := RemoveWorktree(wt, true)
	if err != nil || removal.Snapshot == "" || !removal.BranchDeleted {
		t.Fatalf("discard with snapshot = %+v, %v", removal, err)
	}
	mustNotExist(t, filepath.Dir(wt.Path), filepath.Base(wt.Path))
	if list := mustGit(t, dir, "worktree", "list", "--porcelain"); strings.Contains(list, "branch refs/heads/feature/test") {
		t.Fatalf("Git still lists the removed worktree:\n%s", list)
	}
	if got := readFile(t, dir, "tracked"); got != "clean\n" {
		t.Fatalf("main checkout changed: %q", got)
	}
	if got := mustGit(t, dir, "show", removal.Snapshot+":tracked"); got != "unstaged" {
		t.Fatalf("snapshot working tree = %q", got)
	}
	if got := mustGit(t, dir, "show", removal.Snapshot+"^2:tracked"); got != "staged" {
		t.Fatalf("snapshot index = %q", got)
	}
	if got := mustGit(t, dir, "show", removal.Snapshot+":untracked"); got != "keep me" {
		t.Fatalf("snapshot untracked = %q", got)
	}
}

func TestBuiltinWorktreeKeepsModifiedSkipWorktreeFile(t *testing.T) {
	dir := commitRepo(t, map[string]string{"tracked": "clean\n"})
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(dir, "feature/skip-worktree")
	if err != nil {
		t.Fatal(err)
	}
	mustGit(t, opened.Path, "update-index", "--skip-worktree", "tracked")
	writeFile(t, opened.Path, "tracked", "local edit\n")
	wt, err := WorktreeOf(opened.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, discard := range []bool{false, true} {
		if _, err := RemoveWorktree(wt, discard); err == nil || !strings.Contains(err.Error(), "skip-worktree path") {
			t.Errorf("remove worktree with a modified skip-worktree file (discard=%t): %v", discard, err)
		}
	}
	if got := readFile(t, wt.Path, "tracked"); got != "local edit\n" {
		t.Fatalf("worktree file = %q", got)
	}
}

func TestBuiltinWorktreeRestoresChangedForcedFile(t *testing.T) {
	dir := commitRepo(t, map[string]string{"tracked": "clean\n"})
	writeFile(t, dir, ".git/info/exclude", "ignored\n")
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(dir, "feature/forced")
	if err != nil {
		t.Fatal(err)
	}
	wt, err := WorktreeOf(opened.Path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, wt.Path, "ignored", "staged\n")
	mustGit(t, wt.Path, "add", "-f", "ignored")
	writeFile(t, wt.Path, "ignored", "unstaged\n")
	removal, err := RemoveWorktree(wt, true)
	if err != nil || removal.Snapshot == "" {
		t.Fatalf("discard with snapshot = %+v, %v", removal, err)
	}
	back := filepath.Join(t.TempDir(), "back")
	mustGit(t, dir, "worktree", "add", "--detach", back, removal.Snapshot+"^1")
	mustGit(t, back, "stash", "apply", "--index", removal.Snapshot)
	if got := mustGit(t, back, "show", ":ignored"); got != "staged" {
		t.Fatalf("restored index = %q", got)
	}
	if got := readFile(t, back, "ignored"); got != "unstaged\n" {
		t.Fatalf("restored working tree = %q", got)
	}
}

func TestBuiltinWorktreeRestoresFileReplacedWithDirectory(t *testing.T) {
	dir := commitRepo(t, map[string]string{"tracked": "clean\n"})
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(dir, "feature/file-to-directory")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(opened.Path, "tracked")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, opened.Path, "tracked/file", "new\n")
	wt, err := WorktreeOf(opened.Path)
	if err != nil {
		t.Fatal(err)
	}
	removal, err := RemoveWorktree(wt, true)
	if err != nil || removal.Snapshot == "" {
		t.Fatalf("discard with snapshot = %+v, %v", removal, err)
	}
	if got := mustGit(t, dir, "ls-tree", "--name-only", removal.Snapshot); got != "tracked" {
		t.Fatalf("snapshot root must contain exactly one tracked entry, got %q", got)
	}
	back := filepath.Join(t.TempDir(), "back")
	mustGit(t, dir, "worktree", "add", "--detach", back, removal.Snapshot+"^1")
	mustGit(t, back, "stash", "apply", "--index", removal.Snapshot)
	if got := readFile(t, back, "tracked/file"); got != "new\n" {
		t.Fatalf("restored file = %q", got)
	}
}

func TestBuiltinWorktreeSnapshotSwapsFileAndDirectory(t *testing.T) {
	dir := commitRepo(t, map[string]string{
		"tracked-dir/nested/old": "base directory\n",
		"tracked-file":           "base file\n",
	})
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(dir, "feature/swap-paths")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, opened.Path, "tracked-dir/nested/old", "staged directory\n")
	writeFile(t, opened.Path, "tracked-file", "staged file\n")
	mustGit(t, opened.Path, "add", "--", "tracked-dir", "tracked-file")
	if err := os.RemoveAll(filepath.Join(opened.Path, "tracked-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(opened.Path, "tracked-file")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, opened.Path, "tracked-dir", "unstaged file\n")
	writeFile(t, opened.Path, "tracked-file/nested/new", "unstaged directory\n")
	wt, err := WorktreeOf(opened.Path)
	if err != nil {
		t.Fatal(err)
	}
	removal, err := RemoveWorktree(wt, true)
	if err != nil || removal.Snapshot == "" {
		t.Fatalf("discard with snapshot = %+v, %v", removal, err)
	}
	mustGit(t, dir, "fsck", "--strict", "--no-dangling", removal.Snapshot)
	// Each deleted path sorts before the replacement in one direction and
	// after it in the other. Both trees must retain exactly their own paths.
	stagedPaths := "tracked-dir/nested/old\ntracked-file"
	worktreePaths := "tracked-dir\ntracked-file/nested/new"
	for _, tree := range []struct{ ref, paths string }{
		{removal.Snapshot + "^2", stagedPaths},
		{removal.Snapshot, worktreePaths},
	} {
		if got := mustGit(t, dir, "ls-tree", "-r", "--name-only", tree.ref); got != tree.paths {
			t.Fatalf("tree %s paths = %q, want %q", tree.ref, got, tree.paths)
		}
	}
	back := filepath.Join(t.TempDir(), "back")
	mustGit(t, dir, "worktree", "add", "--detach", back, removal.Snapshot+"^1")
	mustGit(t, back, "stash", "apply", "--index", removal.Snapshot)
	if got := mustGit(t, back, "ls-files"); got != stagedPaths {
		t.Fatalf("restored index paths = %q, want %q", got, stagedPaths)
	}
	for name, want := range map[string]string{
		"tracked-dir/nested/old": "staged directory",
		"tracked-file":           "staged file",
	} {
		if got := mustGit(t, back, "show", ":"+name); got != want {
			t.Errorf("restored index path %s = %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{
		"tracked-dir":             "unstaged file\n",
		"tracked-file/nested/new": "unstaged directory\n",
	} {
		if got := readFile(t, back, name); got != want {
			t.Errorf("restored path %s = %q, want %q", name, got, want)
		}
	}
}

func TestBuiltinWorktreePrunesOnlyMissingUnlockedWorktrees(t *testing.T) {
	dir := initRepo(t)
	path := filepath.Join(WorktreesRoot(dir), "feature-login")
	mustGit(t, dir, "worktree", "add", "--lock", path, "feature/login")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	hideGitBinary(t)
	if _, err := EnsureLocalWorktree(dir, "feature/login"); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("reopen missing locked worktree = %v", err)
	}
	mustGit(t, dir, "worktree", "unlock", path)
	if opened, err := EnsureLocalWorktree(dir, "feature/login"); err != nil || !opened.Created {
		t.Fatalf("reopen missing unlocked worktree = %+v, %v", opened, err)
	}
}

func TestBuiltinWorktreeRetainsBranchWithOwnCommits(t *testing.T) {
	dir := initRepo(t)
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(dir, "feature/own-commits")
	if err != nil {
		t.Fatal(err)
	}
	mustGit(t, opened.Path, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "only here")
	tip := mustGit(t, opened.Path, "rev-parse", "HEAD")
	wt, err := WorktreeOf(opened.Path)
	if err != nil {
		t.Fatal(err)
	}
	if own, err := OwnWork(wt); err != nil || !strings.Contains(own, "no other branch") {
		t.Fatalf("OwnWork = %q, %v", own, err)
	}
	removed, err := RemoveWorktree(wt, false)
	if err != nil || removed.BranchDeleted || !strings.Contains(removed.BranchKept, "no other branch") {
		t.Fatalf("RemoveWorktree = %+v, %v", removed, err)
	}
	if got, err := BranchTip(dir, wt.Branch); err != nil || got != tip {
		t.Fatalf("branch changed: %q, %v; want %q", got, err, tip)
	}
}

func TestBuiltinWorktreeRejectsCopiedPointer(t *testing.T) {
	dir := initRepo(t)
	path := filepath.Join(WorktreesRoot(dir), "feature-login")
	mustGit(t, dir, "worktree", "add", path, "feature/login")
	other := t.TempDir()
	writeFile(t, other, ".git", readFile(t, path, ".git"))
	hideGitBinary(t)
	if wt, err := WorktreeOf(other); err == nil {
		t.Fatalf("copied pointer was recognized as worktree: %+v", wt)
	}
	if opened, err := EnsureLocalWorktree(other, "feature/forged"); err == nil || opened.Path != "" {
		t.Fatalf("created worktree through copied pointer: %+v, %v", opened, err)
	}
	mustNotExist(t, WorktreesRoot(dir), "feature-forged")
}

func TestBuiltinWorktreeStartsFromLinkedHead(t *testing.T) {
	dir := initRepo(t)
	first := filepath.Join(t.TempDir(), "existing")
	mustGit(t, dir, "worktree", "add", first, "feature/login")
	mustGit(t, first, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "start here")
	tip := mustGit(t, first, "rev-parse", "HEAD")
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(first, "feature/stacked")
	if err != nil || !opened.Created || !samePath(filepath.Dir(opened.Path), WorktreesRoot(dir)) {
		t.Fatalf("create from linked HEAD = %+v, %v", opened, err)
	}
	if got, err := HeadOf(opened.Path); err != nil || got != tip {
		t.Fatalf("new linked HEAD = %q, %v, want %q", got, err, tip)
	}
}

func TestBuiltinWorktreeDoesNotClobberDestination(t *testing.T) {
	dir := initRepo(t)
	path := filepath.Join(WorktreesRoot(dir), "feature-collision")
	writeFile(t, path, "keep", "local bytes\n")
	hideGitBinary(t)
	if opened, err := EnsureLocalWorktree(dir, "feature/collision"); err == nil || opened.Path != "" {
		t.Fatalf("open collision = %+v, %v", opened, err)
	}
	if got := readFile(t, path, "keep"); got != "local bytes\n" {
		t.Fatalf("colliding file changed: %q", got)
	}
	if refExists(dir, "refs/heads/feature/collision") {
		t.Fatal("created a branch despite failed checkout")
	}
}

func TestBuiltinWorktreeRejectsSymlinkedManagedRoot(t *testing.T) {
	dir := commitRepo(t, map[string]string{"tracked": "clean\n"})
	target := filepath.Join(dir, "other")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(WorktreesRoot(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, WorktreesRoot(dir)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	hideGitBinary(t)
	if _, err := EnsureLocalWorktree(dir, "feature/unsafe-root"); err == nil {
		t.Fatal("created a managed worktree through a symlink")
	}
	if refExists(dir, "refs/heads/feature/unsafe-root") {
		t.Fatal("refusing the unsafe path left a branch")
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("symlink target changed: %v, %v", entries, err)
	}
}

func TestBuiltinWorktreeDefaultUsesFreshOrigin(t *testing.T) {
	dir := initRepo(t)
	origin := mustGit(t, dir, "remote", "get-url", "origin")
	publisher := filepath.Join(t.TempDir(), "publisher")
	mustGit(t, dir, "clone", origin, publisher)
	writeFile(t, publisher, "published", "fresh\n")
	mustGit(t, publisher, "add", "published")
	mustGit(t, publisher, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-m", "fresh default")
	mustGit(t, publisher, "push", "origin", "main")
	writeFile(t, dir, "dirty-local", "keep\n")
	hideGitBinary(t)
	got, created, err := EnsureWorktree(dir, "feature/fresh")
	if err != nil || !created {
		t.Fatalf("EnsureWorktree = %q, %t, %v", got, created, err)
	}
	if body := readFile(t, got, "published"); body != "fresh\n" {
		t.Fatalf("worktree did not start at refreshed origin: %q", body)
	}
	if body := readFile(t, dir, "dirty-local"); body != "keep\n" {
		t.Fatalf("main working copy changed: %q", body)
	}
	mustNotExist(t, dir, "published")
}

func TestBuiltinWorktreeRefusesLateChanges(t *testing.T) {
	for _, change := range []string{"file", "checkout", "registration", "commit", "isolated-file"} {
		t.Run(change, func(t *testing.T) {
			dir := commitRepo(t, map[string]string{"tracked": "clean\n"})
			hideGitBinary(t)
			opened, err := EnsureLocalWorktree(dir, "feature/late")
			if err != nil {
				t.Fatal(err)
			}
			wt, err := WorktreeOf(opened.Path)
			if err != nil {
				t.Fatal(err)
			}
			admin, _, _ := gitDirs(wt.Path)
			writeFile(t, wt.Path, "tracked", "snapshot\n")
			where, file := wt.Path, "tracked"
			removal, err := builtinRemoveWorktreeWithCheckpoint(wt, true, func(isolated string) {
				if change == "isolated-file" {
					if isolated != "" {
						where = isolated
						writeFile(t, where, file, "late\n")
					}
					return
				}
				if isolated != "" {
					return
				}
				switch change {
				case "checkout", "registration":
					if change == "registration" {
						where = admin
					}
					if err := os.Rename(where, where+"-original"); err != nil {
						t.Fatal(err)
					}
					file = "sentinel"
				case "commit":
					mustGit(t, wt.Path, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "late commit")
				}
				writeFile(t, where, file, "late\n")
			})
			if err == nil || removal.Snapshot == "" {
				t.Fatalf("late %s: removal = %+v, %v", change, removal, err)
			}
			if got := readFile(t, where, file); got != "late\n" {
				t.Fatal(got)
			}
			if got := mustGit(t, dir, "show", removal.Snapshot+":tracked"); got != "snapshot" {
				t.Fatal(got)
			}
		})
	}
}

func TestBuiltinWorktreeBoundsTagChain(t *testing.T) {
	dir := commitRepo(t, map[string]string{"tracked": "clean\n"})
	hideGitBinary(t)
	opened, err := EnsureLocalWorktree(dir, "feature/tags")
	if err != nil {
		t.Fatal(err)
	}
	wt, err := WorktreeOf(opened.Path)
	if err != nil {
		t.Fatal(err)
	}
	target := "HEAD"
	for i := 1; i <= 33; i++ {
		tag := fmt.Sprintf("tag-%02d", i)
		mustGit(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "tag", "-am", tag, tag, target)
		target = tag
		if i >= 32 {
			_, err := InspectWorktree(wt)
			if (err != nil) != (i == 33) {
				t.Fatalf("tag depth %d: %v", i, err)
			}
		}
	}
}

func TestBuiltinWorktreeReusesOfflineWithStaleDefault(t *testing.T) {
	dir := initRepo(t)
	mustGit(t, dir, "branch", "old-default")
	mustGit(t, dir, "update-ref", "refs/remotes/origin/old-default", "HEAD")
	mustGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/old-default")
	mustGit(t, dir, "branch", "--track", "feature/tracks-default", "origin/old-default")
	mustGit(t, dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "unavailable"))
	hideGitBinary(t)
	for _, name := range []string{"feature/offline", "old-default", "feature/tracks-default"} {
		opened, err := EnsureLocalWorktree(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		path, created, err := EnsureWorktree(dir, name)
		if name == "feature/offline" {
			if err != nil || created || path != opened.Path {
				t.Fatalf("offline reuse: %q, %t, %v", path, created, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "default branch") {
			t.Fatalf("locally known default %s: %q, %t, %v", name, path, created, err)
		}
	}
}
