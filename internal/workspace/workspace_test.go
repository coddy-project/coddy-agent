package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestValidationEdges(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "primary")
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	for _, p := range []string{primary, a, b} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	base := Group{Name: "team", Folders: []Folder{{Name: "a", Path: a}, {Name: "b", Path: b, DependsOn: []string{"a"}}}}
	valid, err := Validate(primary, base)
	if err != nil {
		t.Fatal(err)
	}
	if valid.Folders[0].Access != "instructions" || valid.Folders[0].Instructions != "on_demand" {
		t.Fatal(valid)
	}
	if base.Folders[0].Access != "" {
		t.Fatal("mutated input")
	}
	cases := map[string]Group{
		"reserved":           {Folders: []Folder{{Name: "main", Path: a}}},
		"duplicate name":     {Folders: []Folder{{Name: "a", Path: a}, {Name: "A", Path: b}}},
		"duplicate path":     {Folders: []Folder{{Name: "a", Path: a}, {Name: "b", Path: a}}},
		"primary overlap":    {Folders: []Folder{{Name: "a", Path: primary}}},
		"missing":            {Folders: []Folder{{Name: "a", Path: filepath.Join(root, "missing")}}},
		"unknown dependency": {DependsOn: []string{"missing"}},
		"cycle":              {DependsOn: []string{"a"}, Folders: []Folder{{Name: "a", Path: a, DependsOn: []string{"main"}}}},
		"bad access":         {Folders: []Folder{{Name: "a", Path: a, Access: "write"}}},
		"bad instructions":   {Folders: []Folder{{Name: "a", Path: a, Instructions: "yes"}}},
		"branch read only":   {Folders: []Folder{{Name: "a", Path: a, Branch: "feature", Access: "read_only"}}},
	}
	for name, g := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Validate(primary, g); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(a, link); err == nil {
		if _, err := Validate(primary, Group{Folders: []Folder{{Name: "a", Path: a}, {Name: "link", Path: link}}}); err == nil {
			t.Fatal("symlink duplicate accepted")
		}
	}
}

func TestSaveLoadDelete(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "primary")
	other := filepath.Join(root, "other")
	for _, p := range []string{primary, other} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	home := filepath.Join(root, "home")
	g := Group{Name: "test", Folders: []Folder{{Name: "other", Path: "../other"}}}
	if err := Save(home, primary, g); err != nil {
		t.Fatal(err)
	}
	got, err := Load(home, primary)
	want, validateErr := Validate(primary, g)
	if validateErr != nil {
		t.Fatal(validateErr)
	}
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("load %#v: %v", got, err)
	}
	if err := Delete(home, primary); err != nil {
		t.Fatal(err)
	}
	got, err = Load(home, primary)
	if err != nil || !reflect.DeepEqual(got, Group{}) {
		t.Fatalf("deleted %#v: %v", got, err)
	}
}

func gitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
}

func TestSaveSharesCanonicalFolderWithLinkedWorktree(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "primary")
	other := filepath.Join(root, "other")
	linked := filepath.Join(root, "linked")
	home := filepath.Join(root, "home")
	for _, p := range []string{primary, other} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	gitTest(t, primary, "init", "-b", "trunk")
	gitTest(t, primary, "config", "user.name", "Test")
	gitTest(t, primary, "config", "user.email", "test@example.com")
	gitTest(t, primary, "commit", "--allow-empty", "-m", "initial")
	gitTest(t, primary, "worktree", "add", "-b", "feature", linked)
	if err := Save(home, primary, Group{Folders: []Folder{{Name: "other", Path: "../other"}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(home, linked)
	if err != nil {
		t.Fatal(err)
	}
	other, err = filepath.EvalSymlinks(other)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Folders) != 1 || loaded.Folders[0].Path != other {
		t.Fatalf("loaded folder: %#v", loaded.Folders)
	}
	resolved, err := Resolve(linked, loaded)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Folders[0].Path != other {
		t.Fatalf("resolved %q", resolved.Folders[0].Path)
	}
}

func TestResolveRejectsWorktreeSubfolderSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "primary")
	repo := filepath.Join(root, "repo")
	outside := filepath.Join(root, "outside")
	linked := filepath.Join(root, "linked")
	for _, p := range []string{primary, repo, outside, filepath.Join(repo, "sub")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	gitTest(t, repo, "init", "-b", "trunk")
	gitTest(t, repo, "config", "user.name", "Test")
	gitTest(t, repo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(repo, "sub", "file"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "add", "sub/file")
	gitTest(t, repo, "commit", "-m", "initial")
	gitTest(t, repo, "worktree", "add", "-b", "feature", linked)
	if err := os.RemoveAll(filepath.Join(linked, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(linked, "sub")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	_, err := Resolve(primary, Group{Folders: []Folder{{Name: "sub", Path: filepath.Join(repo, "sub"), Branch: "feature", Access: "workspace"}}})
	if err == nil {
		t.Fatal("accepted symlink outside worktree")
	}
}

func TestWorkspaceMCPSelection(t *testing.T) {
	main, other := t.TempDir(), t.TempDir()
	f := Folder{Name: "api", Path: other, MCPTools: []string{"db__list"}}
	if _, err := Validate(main, Group{Folders: []Folder{f}}); err == nil {
		t.Fatal("instruction source may not select MCP tools")
	}
	f.Access = "workspace"
	for _, name := range []string{"bad", "__list", "db__", "db__*", "db__list__all", " db__list"} {
		f.MCPTools = []string{name}
		if _, err := Validate(main, Group{Folders: []Folder{f}}); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestLoadRejectsSavedFolderSwappedForSymlink(t *testing.T) {
	root := t.TempDir()
	primary, other, replacement, home := filepath.Join(root, "primary"), filepath.Join(root, "other"), filepath.Join(root, "replacement"), filepath.Join(root, "home")
	for _, p := range []string{primary, other, replacement} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := Save(home, primary, Group{Folders: []Folder{{Name: "other", Path: other, Access: "workspace"}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(replacement, other); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := Load(home, primary); err == nil {
		t.Fatal("loaded folder redirected to a different target")
	}
}

func TestResolveReportsCreatedWorktreeAfterLaterFailure(t *testing.T) {
	root := t.TempDir()
	primary, repo, later := filepath.Join(root, "primary"), filepath.Join(root, "repo"), filepath.Join(root, "later")
	for _, p := range []string{primary, repo, later} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{repo, later} {
		gitTest(t, p, "init", "-b", "trunk")
		gitTest(t, p, "config", "user.name", "Test")
		gitTest(t, p, "config", "user.email", "test@example.com")
		gitTest(t, p, "commit", "--allow-empty", "-m", "initial")
	}
	gitTest(t, repo, "branch", "feature")
	gitTest(t, repo, "remote", "add", "origin", repo)
	gitTest(t, later, "remote", "add", "origin", t.TempDir())
	_, err := Resolve(primary, Group{Folders: []Folder{{Name: "first", Path: repo, Branch: "feature", Access: "workspace"}, {Name: "later", Path: later, Branch: "feature", Access: "workspace"}}})
	path := filepath.Join(repo, ".coddy", "worktrees", "feature")
	path, canonicalErr := filepath.EvalSymlinks(path)
	if canonicalErr != nil {
		t.Fatal(canonicalErr)
	}
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("expected recovery path %q in error: %v", path, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("worktree must be preserved: %v", err)
	}
	gitTest(t, repo, "show-ref", "--verify", "refs/heads/feature")
	if err := os.WriteFile(filepath.Join(path, "changed"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, ".gitignore"), []byte("ignored\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "ignored"), []byte("keep ignored"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(primary, Group{Folders: []Folder{{Name: "first", Path: repo, Branch: "feature", Access: "workspace"}, {Name: "later", Path: later, Branch: "feature", Access: "workspace"}}})
	if err == nil || strings.Contains(err.Error(), "newly created worktrees") {
		t.Fatalf("reused worktree reported as created: %v", err)
	}
	for _, name := range []string{"changed", "ignored"} {
		if _, err := os.Stat(filepath.Join(path, name)); err != nil {
			t.Fatalf("reused worktree file %s lost: %v", name, err)
		}
	}
}
