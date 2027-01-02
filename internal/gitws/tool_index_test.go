package gitws

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws/gitwstest"
)

func TestGitToolIndex(t *testing.T) {
	for _, backend := range []string{"git", "go-git"} {
		t.Run(backend, func(t *testing.T) {
			_, dir := gitwstest.ProjectWithWorktree(t)
			gitwstest.Git(t, dir, "config", "user.name", "Test")
			gitwstest.Git(t, dir, "config", "user.email", "test@example.org")
			if backend == "go-git" {
				t.Setenv("PATH", t.TempDir())
			}
			write := func(name, text string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			run := func(q ToolRequest) string {
				t.Helper()
				out, err := q.Run(t.Context(), dir)
				if err != nil {
					t.Fatalf("%s: %v", q.Action, err)
				}
				return out
			}
			write("a", "base")
			run(ToolRequest{Action: "add", Paths: []string{"a"}})
			run(ToolRequest{Action: "commit", Message: "First file"})
			write("a", "index")
			write("b", "other")
			run(ToolRequest{Action: "add", Paths: []string{"a", "b"}})
			write("a", "disk")
			if s := run(ToolRequest{Action: "diff", Paths: []string{"a"}}); !strings.Contains(s, "-index") || !strings.Contains(s, "+disk") {
				t.Fatalf("unstaged diff: %q", s)
			}
			if s := run(ToolRequest{Action: "diff", Staged: true, Paths: []string{"a"}}); !strings.Contains(s, "-base") || !strings.Contains(s, "+index") || strings.Contains(s, "other") {
				t.Fatalf("staged diff: %q", s)
			}
			run(ToolRequest{Action: "unstage", Paths: []string{"a"}})
			if s := run(ToolRequest{Action: "diff", Staged: true}); !strings.Contains(s, "+other") || strings.Contains(s, "-base") {
				t.Fatalf("unstage touched the wrong file: %q", s)
			}
			if s := run(ToolRequest{Action: "diff"}); !strings.Contains(s, "-base") || !strings.Contains(s, "+disk") {
				t.Fatalf("unstage lost changes: %q", s)
			}
		})
	}
}

func TestGitToolBuiltinFilterScope(t *testing.T) {
	for _, action := range []string{"add", "switch", "merge"} {
		for _, filtered := range []bool{false, true} {
			name := "note.txt"
			if filtered {
				name = "asset.bin"
			}
			t.Run(action+"/"+name, func(t *testing.T) {
				dir := initRepo(t)
				base := mustGit(t, dir, "rev-parse", "HEAD")
				q := ToolRequest{Action: action, Branch: "topic"}
				if action == "add" {
					q.Branch, q.Paths = "", []string{"src/" + name}
				} else {
					mustGit(t, dir, "checkout", "-b", "topic")
				}
				writeFile(t, dir, "src/.gitattributes", "*.bin filter=lfs\n* -text\n")
				writeFile(t, dir, "src/"+name, "data\n")
				if action != "add" {
					mustGit(t, dir, "add", "src")
					mustGit(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-m", "topic")
					mustGit(t, dir, "checkout", "main")
				}
				system := t.TempDir()
				writeFile(t, system, "gitconfig", "[filter \"lfs\"]\n required = true\n")
				t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
				t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(system, "gitconfig"))
				hideGitBinary(t)
				_, err := q.Run(t.Context(), dir)
				if !filtered {
					if err != nil {
						t.Fatal(err)
					}
					if got := mustGit(t, dir, "show", ":src/"+name); got != "data" {
						t.Fatalf("index contains %q", got)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "filter") {
					t.Fatalf("expected filter refusal, got %v", err)
				}
				if mustGit(t, dir, "rev-parse", "HEAD") != base || mustGit(t, dir, "ls-files") != "" {
					t.Fatal("filter refusal changed HEAD or the index")
				}
			})
		}
	}
}

func TestGitToolBuiltinFilterFromIndex(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, ".gitattributes", "*.bin filter=fixture\n")
	mustGit(t, dir, "add", ".gitattributes")
	if err := os.Remove(filepath.Join(dir, ".gitattributes")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "asset.bin", "data")
	hideGitBinary(t)
	for _, paths := range [][]string{{"asset.bin"}, {".gitattributes", "asset.bin"}, {"asset.bin", ".gitattributes"}} {
		if _, err := (ToolRequest{Action: "add", Paths: paths}).Run(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "filter") {
			t.Fatalf("%v ignored the filter in the index: %v", paths, err)
		}
		if got := mustGit(t, dir, "ls-files"); got != ".gitattributes" {
			t.Fatalf("refusal changed the index: %q", got)
		}
	}
}

func TestGitToolBuiltinGlobalFilter(t *testing.T) {
	dir := initRepo(t)
	xdg := t.TempDir()
	writeFile(t, xdg, "git/attributes", "*.bin filter=fixture\n")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	writeFile(t, dir, "plain.bin", "data")
	writeFile(t, dir, "asset.bin", "data")
	writeFile(t, dir, ".gitattributes", "plain.bin -filter\n")
	hideGitBinary(t)
	if _, err := (ToolRequest{Action: "add", Paths: []string{"plain.bin"}}).Run(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := (ToolRequest{Action: "add", Paths: []string{"asset.bin"}}).Run(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "filter") {
		t.Fatalf("ignored global filter: %v", err)
	}
}

func TestGitToolDoesNotRunHelpers(t *testing.T) {
	dir := gitwstest.Repository(t)
	gitwstest.Git(t, dir, "config", "filter.probe.clean", "echo unsafe > helper-ran; cat")
	gitwstest.Git(t, dir, "config", "core.fsmonitor", "./monitor")
	for name, text := range map[string]string{
		"monitor":               "#!/bin/sh\necho unsafe > helper-ran\n",
		".gitattributes":        "note filter=probe\n",
		"note":                  "hello\n",
		".git/hooks/pre-commit": "#!/bin/sh\necho unsafe > helper-ran\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []ToolRequest{{Action: "status"}, {Action: "add", Paths: []string{".gitattributes"}}, {Action: "diff", Staged: true}} {
		if _, err := op.Run(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (ToolRequest{Action: "add", Paths: []string{"note"}}).Run(t.Context(), dir); err == nil {
		t.Fatal("allowed a file with a configured filter")
	}
	if _, err := (ToolRequest{Action: "commit", Message: "Commit"}).Run(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "hook") {
		t.Fatalf("did not reject configured hook: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "helper-ran")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an external helper ran")
	}
}

func TestGitToolCommitPolicy(t *testing.T) {
	for _, backend := range []string{"git", "go-git"} {
		t.Run(backend, func(t *testing.T) {
			dir := gitwstest.Repository(t)
			gitwstest.Git(t, dir, "config", "user.name", "Test")
			gitwstest.Git(t, dir, "config", "user.email", "test@example.org")
			if err := os.WriteFile(filepath.Join(dir, "note"), []byte("text"), 0600); err != nil {
				t.Fatal(err)
			}
			gitwstest.Git(t, dir, "add", "note")
			if backend == "go-git" {
				t.Setenv("PATH", t.TempDir())
			}
			global := filepath.Join(t.TempDir(), "global")
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			repo, err := openRepo(dir)
			if err != nil {
				t.Fatal(err)
			}
			before, err := repo.Head()
			if err != nil {
				t.Fatal(err)
			}
			for _, policy := range []string{"[commit]\n gpgSign = true\n", "[core]\n hooksPath = custom-hooks\n"} {
				if err := os.WriteFile(global, []byte(policy), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := (ToolRequest{Action: "commit", Message: "No bypass"}).Run(t.Context(), dir); err == nil {
					t.Errorf("ignored policy %s", policy)
				}
				after, err := repo.Head()
				if err != nil || after.Hash() != before.Hash() {
					t.Fatal("refused commit moved HEAD")
				}
			}
		})
	}
}

func TestGitToolRefusesDirectoryAndRefHook(t *testing.T) {
	for _, backend := range []string{"git", "go-git"} {
		t.Run(backend, func(t *testing.T) {
			dir := gitwstest.Repository(t)
			folder := filepath.Join(dir, "folder")
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, "a"), []byte("text"), 0600); err != nil {
				t.Fatal(err)
			}
			gitwstest.Git(t, dir, "add", "folder/a")
			if err := os.RemoveAll(folder); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "reference-transaction"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if backend == "go-git" {
				t.Setenv("PATH", t.TempDir())
			}
			for _, q := range []ToolRequest{{Action: "add", Paths: []string{"folder"}}, {Action: "unstage", Paths: []string{"folder"}}, {Action: "branch_create", Branch: "topic"}} {
				if _, err := q.Run(t.Context(), dir); err == nil {
					t.Errorf("accepted %s", q.Action)
				}
			}
		})
	}
}
