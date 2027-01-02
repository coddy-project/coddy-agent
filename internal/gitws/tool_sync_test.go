package gitws

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
)

func TestGitToolSync(t *testing.T) {
	for _, backend := range []string{"native", "builtin"} {
		t.Run(backend, func(t *testing.T) {
			dir := initRepo(t)
			origin := mustGit(t, dir, "remote", "get-url", "origin")
			other := filepath.Join(t.TempDir(), "other")
			mustGit(t, dir, "clone", origin, other)
			// Cloning does not copy initRepo's local line-ending policy.
			mustGit(t, other, "config", "core.autocrlf", "false")
			commit := func(dir, file string) string {
				t.Helper()
				writeFile(t, dir, file, file+"\n")
				mustGit(t, dir, "add", file)
				mustGit(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-m", file)
				return mustGit(t, dir, "rev-parse", "HEAD")
			}
			if backend == "builtin" {
				hideGitBinary(t)
			}
			run := func(dir, action, branch, url string, ok bool) {
				t.Helper()
				q := ToolRequest{Action: action, Branch: branch, URL: url}
				if _, err := q.Run(t.Context(), dir); (err == nil) != ok {
					t.Fatalf("%s: expected success=%v, got %v", action, ok, err)
				}
			}
			mustGit(t, dir, "checkout", "-b", "topic")
			tip := commit(dir, "topic.txt")
			run(dir, "push", "topic", origin+".other", false)
			run(dir, "push", "topic", origin, true)
			run(other, "fetch", "topic", origin, true)
			if got := mustGit(t, other, "rev-parse", "origin/topic"); got != tip {
				t.Fatalf("fetched %s, want %s", got, tip)
			}
			mustGit(t, other, "checkout", "-b", "topic", "origin/topic")
			newTip := commit(dir, "second.txt")
			run(dir, "push", "topic", origin, true)
			writeFile(t, other, "local.txt", "keep me")
			run(other, "pull", "topic", origin, false)
			if err := os.Remove(filepath.Join(other, "local.txt")); err != nil {
				t.Fatal(err)
			}
			run(other, "pull", "topic", origin, true)
			if got := mustGit(t, other, "rev-parse", "HEAD"); got != newTip {
				t.Fatalf("pull left HEAD at %s", got)
			}
			mustGit(t, other, "checkout", "main")
			run(other, "merge", "topic", "", true)
			if got, err := os.ReadFile(filepath.Join(other, "second.txt")); err != nil || string(got) != "second.txt\n" {
				t.Fatalf("fast-forward: %q, %v", got, err)
			}
			if got := mustGit(t, other, "status", "--porcelain"); got != "" {
				t.Fatalf("dirty after merge: %s", got)
			}
			mustGit(t, other, "checkout", "topic")
			local := commit(other, "other.txt")
			remote := commit(dir, "remote.txt")
			run(dir, "push", "topic", origin, true)
			run(other, "pull", "topic", origin, false)
			run(other, "push", "topic", origin, false)
			if mustGit(t, other, "rev-parse", "HEAD") != local || mustGit(t, origin, "rev-parse", "topic") != remote {
				t.Fatal("divergence overwrote a commit")
			}
		})
	}
}

func TestGitToolTransferPolicy(t *testing.T) {
	for _, bad := range []string{"https://user:token@example.org/x", "https://example.org/a?auth=token", "ssh://git:token@example.org/a", "git@host:x", "ext::command", "http://example.org/a", "file:///tmp/x", "https://example.org/\nother"} {
		if err := (ToolRequest{Action: "clone", URL: bad}).checkURL(); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, backend := range []string{"native", "builtin"} {
		t.Run(backend, func(t *testing.T) {
			dir := initRepo(t)
			origin := mustGit(t, dir, "remote", "get-url", "origin")
			if backend == "builtin" {
				hideGitBinary(t)
			}
			push := ToolRequest{Action: "push", Branch: "main", URL: origin}
			mustGit(t, dir, "config", "remote.origin.pushurl", origin)
			if _, err := push.Run(t.Context(), dir); err == nil {
				t.Fatal("ignored pushurl")
			}
			mustGit(t, dir, "config", "--unset", "remote.origin.pushurl")
			writeFile(t, dir, ".git/hooks/pre-push", "exit 1\n")
			if _, err := push.Run(t.Context(), dir); err == nil {
				t.Fatal("ignored pre-push")
			}
			mustGit(t, dir, "config", "tag.gpgSign", "true")
			if _, err := (ToolRequest{Action: "tag_create", Revision: "v1"}).Run(t.Context(), dir); err == nil {
				t.Fatal("ignored mandatory signing")
			}
			writeFile(t, dir, ".gitattributes", "note filter=fixture\n")
			writeFile(t, dir, "note", "must not enter the index\n")
			mustGit(t, dir, "config", "filter.fixture.required", "true")
			if _, err := (ToolRequest{Action: "add", Paths: []string{"note"}}).Run(t.Context(), dir); err == nil {
				t.Fatal("staged raw data without the required filter")
			}
			if got := mustGit(t, dir, "ls-files", "--", "note"); got != "" {
				t.Fatalf("staged: %q", got)
			}
		})
	}
}

func TestGitToolTransferDoesNotRetryFailingGit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX executable fixture")
	}
	dir := initRepo(t)
	origin := mustGit(t, dir, "remote", "get-url", "origin")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho native-refused >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	for _, action := range []string{"clone", "fetch", "push", "pull"} {
		t.Run(action, func(t *testing.T) {
			target := dir
			if action == "clone" {
				target = t.TempDir()
			}
			q := ToolRequest{Action: action, URL: origin, Branch: "main"}
			if _, err := q.Run(t.Context(), target); err == nil || !strings.Contains(err.Error(), "native-refused") {
				t.Fatalf("want native error, got %v", err)
			}
		})
	}
}

func TestGitToolPreservesIndexAndHead(t *testing.T) {
	for _, backend := range []string{"native", "builtin"} {
		t.Run(backend, func(t *testing.T) {
			dir := initRepo(t)
			mustGit(t, dir, "config", "user.name", "test")
			mustGit(t, dir, "config", "user.email", "test@example.com")
			if backend == "builtin" {
				hideGitBinary(t)
			}
			if err := os.Mkdir(filepath.Join(dir, "folder"), 0700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, dir, "folder/child", "old\n")
			mustGit(t, dir, "add", "folder/child")
			mustGit(t, dir, "commit", "-m", "newer")
			t.Run("ancestor", func(t *testing.T) {
				prev := mustGit(t, dir, "rev-parse", "HEAD")
				got, err := (ToolRequest{Action: "merge", Branch: "feature/login"}).Run(t.Context(), dir)
				if err != nil || got != prev || mustGit(t, dir, "rev-parse", "HEAD") != prev {
					t.Fatalf("should already be up to date at %s, got %q (%v)", prev, got, err)
				}
			})
			t.Run("literal", func(t *testing.T) {
				mustGit(t, dir, "rm", "folder/child")
				writeFile(t, dir, "folder", "new\n")
				before := mustGit(t, dir, "ls-files", "-s")
				if _, err := (ToolRequest{Action: "unstage", Paths: []string{"folder"}}).Run(t.Context(), dir); err == nil {
					t.Error("accepted directory in HEAD as a single file")
				}
				if got := mustGit(t, dir, "ls-files", "-s"); got != before {
					t.Errorf("index changed from %q to %q", before, got)
				}
			})
			t.Run("filter", func(t *testing.T) {
				mustGit(t, dir, "config", "filter.cleanup.clean", "cat")
				writeFile(t, dir, ".gitattributes", "secret filter=cleanup\n")
				writeFile(t, dir, "secret", "never stage raw\n")
				if _, err := (ToolRequest{Action: "add", Paths: []string{"secret"}}).Run(t.Context(), dir); err == nil {
					t.Error("accepted bytes without applying the configured filter")
				}
			})
		})
	}
}

func TestGitToolDiffLimit(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "large", strings.Repeat("non-binary text\n", 60000))
	mustGit(t, dir, "add", "large")
	out, err := (ToolRequest{Action: "diff", Staged: true}).Run(t.Context(), dir)
	if err != nil || len(out) > 260<<10 || !strings.Contains(out, "truncated") {
		t.Fatalf("unbounded diff: %d bytes, %v", len(out), err)
	}
}

func TestGitToolNoHTTPSRedirect(t *testing.T) {
	var followed atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/other/") {
			followed.Store(true)
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/other/info/refs?service=git-upload-pack", http.StatusFound)
	}))
	defer srv.Close()
	repo, err := git.PlainInit(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	url := srv.URL + "/repo"
	rem := git.NewRemote(repo.Storer, &gitconfig.RemoteConfig{Name: "origin", URLs: []string{url}})
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	err = rem.FetchContext(t.Context(), &git.FetchOptions{Auth: toolAuth(url), CABundle: ca, RefSpecs: []gitconfig.RefSpec{"refs/heads/main:refs/remotes/origin/main"}})
	if followed.Load() || err == nil || !strings.Contains(err.Error(), "redirects disabled") {
		t.Fatalf("followed=%v: %v", followed.Load(), err)
	}
}

func TestGitToolCloneWithAndWithoutCLI(t *testing.T) {
	for _, backend := range []string{"native", "builtin"} {
		t.Run(backend, func(t *testing.T) {
			dir := initRepo(t)
			url := mustGit(t, dir, "remote", "get-url", "origin")
			dest := t.TempDir()
			if backend == "builtin" {
				hideGitBinary(t)
			}
			q := ToolRequest{Action: "clone", URL: url, Branch: "missing"}
			if _, err := q.Run(t.Context(), dest); err == nil {
				t.Fatal("cloned a missing branch")
			}
			if files, err := os.ReadDir(dest); err != nil || len(files) != 0 {
				t.Fatalf("clone left %v %v", files, err)
			}
			q.Branch = "main"
			if _, err := q.Run(t.Context(), dest); err != nil {
				t.Fatal(err)
			}
			if got := mustGit(t, dest, "remote", "get-url", "origin"); got != url {
				t.Fatalf("origin %q", got)
			}
		})
	}
}

func TestGitToolCloneRollback(t *testing.T) {
	dir := t.TempDir()
	stage, err := os.MkdirTemp(dir, ".coddy-clone-")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".git", "a", "file"} {
		writeFile(t, stage, name, "clone\n")
	}
	err = publishToolClone(dir, stage, func(from, to string) error {
		if filepath.Base(to) == "file" {
			writeFile(t, dir, "new-user-file", "keep")
			return os.ErrPermission
		}
		return os.Rename(from, to)
	})
	if err == nil {
		t.Fatal("publish succeeded")
	}
	if _, err := os.Lstat(filepath.Join(dir, "a")); !os.IsNotExist(err) {
		t.Errorf("left a partial file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Errorf("left a partial repository: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "new-user-file")); err != nil || string(got) != "keep" {
		t.Fatalf("lost changes: %q, %v", got, err)
	}
}
