package gitws

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestBranchToolsWithoutCLI(t *testing.T) {
	dir := initRepo(t)
	hideGitBinary(t)
	if err := CreateBranch(dir, "extra/topic"); err != nil {
		t.Fatal(err)
	}
	if err := CreateBranch(dir, "extra/topic"); err == nil {
		t.Fatal("replaced an existing branch")
	}
	branches, err := ListBranches(dir)
	if err != nil || !slices.Equal(branches, []string{"extra/topic", "feature/login", "main"}) {
		t.Fatalf("branches: %v, %v", branches, err)
	}
	if got := mustGit(t, dir, "branch", "--show-current"); got != "main" {
		t.Fatalf("branch changed to %s", got)
	}
}

func TestGitToolInitAndTag(t *testing.T) {
	for _, backend := range []string{"native", "builtin"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			if backend == "builtin" {
				hideGitBinary(t)
			}
			init := ToolRequest{Action: "init", Branch: "main"}
			if _, err := init.Run(t.Context(), dir); err != nil {
				t.Fatal(err)
			}
			if _, err := init.Run(t.Context(), dir); err == nil {
				t.Fatal("reinitialized repository")
			}
			mustGit(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=test", "commit", "--allow-empty", "-m", "test")
			tag := ToolRequest{Action: "tag_create", Revision: "v1.0"}
			if _, err := tag.Run(t.Context(), dir); err != nil {
				t.Fatal(err)
			}
			if _, err := tag.Run(t.Context(), dir); err == nil {
				t.Fatal("replaced an existing tag")
			}
			if mustGit(t, dir, "rev-parse", "refs/tags/v1.0") != mustGit(t, dir, "rev-parse", "HEAD") {
				t.Fatal("not a lightweight tag at HEAD")
			}
		})
	}
}

func TestGitToolCloneAndTag(t *testing.T) {
	src := initRepo(t)
	origin := mustGit(t, src, "remote", "get-url", "origin")
	hideGitBinary(t)
	t.Run("tag", func(t *testing.T) {
		if _, err := (ToolRequest{Action: "tag_create", Revision: "v2"}).Run(t.Context(), src); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("clone", func(t *testing.T) {
		dir := t.TempDir()
		clone := ToolRequest{Action: "clone", URL: origin, Branch: "main"}
		if _, err := clone.Run(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
		if mustGit(t, dir, "rev-parse", "HEAD") != mustGit(t, src, "rev-parse", "HEAD") {
			t.Fatal("wrong cloned HEAD")
		}
		if _, err := clone.Run(t.Context(), dir); err == nil {
			t.Fatal("cloned over existing checkout")
		}
	})
}

func TestGitToolFirstCommit(t *testing.T) {
	for _, backend := range []string{"native", "builtin"} {
		t.Run(backend, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			home := t.TempDir()
			writeFile(t, home, ".gitconfig", "[user]\nname = Test\nemail = test@example.com\n")
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
			dir := t.TempDir()
			if backend == "builtin" {
				hideGitBinary(t)
			}
			writeFile(t, dir, "hello.txt", "hello\n")
			for _, q := range []ToolRequest{{Action: "init"}, {Action: "status"}, {Action: "add", Paths: []string{"hello.txt"}}, {Action: "diff", Staged: true}, {Action: "commit", Message: "Start"}, {Action: "log"}, {Action: "show"}} {
				if _, err := q.Run(t.Context(), dir); err != nil {
					t.Fatalf("%s: %v", q.Action, err)
				}
			}
			if got := mustGit(t, dir, "show", "HEAD:hello.txt"); got != "hello" {
				t.Fatalf("file: %q", got)
			}
			if got := mustGit(t, dir, "status", "--porcelain"); got != "" {
				t.Fatalf("dirty after commit: %q", got)
			}
		})
	}
}
