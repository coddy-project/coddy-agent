package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws/gitwstest"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestGitToolBoundaries(t *testing.T) {
	r := tools.NewRegistry()
	for _, backend := range []string{"git", "go-git"} {
		t.Run(backend, func(t *testing.T) {
			main, dir := gitwstest.ProjectWithWorktree(t)
			gitwstest.Git(t, dir, "remote", "add", "origin", "https://private:secret@example.com/repo")
			gitwstest.Git(t, dir, "tag", "v1")
			gitwstest.Git(t, dir, "branch", "topic")
			if err := os.WriteFile(filepath.Join(dir, "ignore.me"), []byte("hello"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignore.me\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if backend == "go-git" {
				t.Setenv("PATH", t.TempDir())
			}
			env := &tools.Env{CWD: dir}
			for input, want := range map[string]string{
				`{"action":"remotes"}`:                "origin",
				`{"action":"branches"}`:               "feature/login",
				`{"action":"worktrees"}`:              "feature/login",
				`{"action":"tags"}`:                   "v1",
				`{"action":"refs"}`:                   "refs/tags/v1",
				`{"action":"show","revision":"HEAD"}`: "init",
			} {
				out, err := r.Execute(t.Context(), "git_tool", input, env)
				if err != nil || !strings.Contains(out, want) || strings.Contains(out, "secret") {
					t.Errorf("%s: %q, %v", input, out, err)
				}
			}
			for _, input := range []string{
				`{}`, `{"action":"push"}`, `{"action":"reset"}`, `{"action":"clean"}`, `{"action":"add"}`,
				`{"action":"status","args":["--help"]}`, `{"action":"status","cwd":"/"}`, `{"action":"status"} {}`,
				`{"action":"add","paths":["."]}`, `{"action":"add","paths":["../secret"]}`, `{"action":"add","paths":[".git/config"]}`,
				`{"action":"add","paths":[":(top)*"]}`, `{"action":"add","paths":["ignore.me"]}`,
				`{"action":"add","paths":[".gitignore","missing"]}`, `{"action":"unstage","paths":["/etc/passwd"]}`,
				`{"action":"branch_create","branch":"topic"}`, `{"action":"branch_create","branch":"-D"}`,
				`{"action":"switch","branch":"topic"}`, `{"action":"switch","branch":"--orphan"}`,
				`{"action":"show","revision":"--output=oops"}`, `{"action":"show","revision":"HEAD:.gitignore"}`,
				`{"action":"commit","message":" "}`, `{"action":"log","limit":-1}`,
			} {
				if out, err := r.Execute(t.Context(), "git_tool", input, env); err == nil {
					t.Errorf("accepted %s: %s", input, out)
				}
			}
			if out, err := r.Execute(t.Context(), "git_tool", `{"action":"diff","staged":true}`, env); err != nil || out != "" {
				t.Fatalf("failed add modified index: %q %v", out, err)
			}
			if err := os.Remove(filepath.Join(dir, ".gitignore")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(dir, "ignore.me")); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Execute(t.Context(), "git_tool", `{"action":"switch","branch":"main"}`, env); err == nil {
				t.Fatal("switched to a branch occupied by another checkout", main)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := r.Execute(ctx, "git_tool", `{"action":"branch_create","branch":"cancelled"}`, env); err == nil {
				t.Fatal("ignored cancellation")
			}
			env.Confined = true
			if _, err := r.Execute(t.Context(), "git_tool", `{"action":"log"}`, env); err == nil {
				t.Fatal("confined turn accessed repository history")
			}
		})
	}
}

func TestGitToolRejectsSymlinks(t *testing.T) {
	dir := gitwstest.Repository(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	for _, input := range []string{`{"action":"add","paths":["link"]}`, `{"action":"diff","paths":["link/secret"]}`} {
		if _, err := tools.NewRegistry().Execute(t.Context(), "git_tool", input, &tools.Env{CWD: dir}); err == nil {
			t.Fatal("accepted symlink in", input)
		}
	}
}
