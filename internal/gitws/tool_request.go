package gitws

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ToolRequest deliberately has no cwd, config, arbitrary argv or force
// option. The session, not the model, selects the checkout.
type ToolRequest struct {
	Action   string   `json:"action"`
	URL      string   `json:"url"`
	Paths    []string `json:"paths"`
	Branch   string   `json:"branch"`
	Message  string   `json:"message"`
	Revision string   `json:"revision"`
	Staged   bool     `json:"staged"`
	Limit    int      `json:"limit"`
	Offset   int      `json:"offset"`
}

func (q ToolRequest) validate() error {
	if q.Branch != "" && q.Action != "branch_create" && q.Action != "switch" && q.Action != "merge" && q.Action != "clone" && q.Action != "init" && !q.remoteAction() ||
		q.URL != "" && q.Action != "clone" && !q.remoteAction() ||
		q.Message != "" && q.Action != "commit" || q.Revision != "" && q.Action != "show" && q.Action != "tag_create" ||
		q.Staged && q.Action != "diff" || (q.Limit != 0 || q.Offset != 0) && q.Action != "log" ||
		q.Paths != nil && q.Action != "diff" && q.Action != "add" && q.Action != "unstage" {
		return fmt.Errorf("unexpected argument for Git action %q", q.Action)
	}
	switch q.Action {
	case "status", "diff", "branches", "refs", "tags", "remotes", "worktrees":
	case "log":
		if q.Limit < 0 || q.Limit > 100 || q.Offset < 0 || q.Offset > 100000 {
			return fmt.Errorf("invalid Git log page")
		}
	case "show":
		if q.Revision != "" && q.Revision != "HEAD" && !isCommitID(q.Revision) {
			return fmt.Errorf("show requires HEAD or a full commit ID")
		}
	case "tag_create":
		if q.Revision == "" || strings.HasPrefix(q.Revision, "-") || plumbing.NewTagReferenceName(q.Revision).Validate() != nil {
			return errors.New("tag_create requires a valid tag name")
		}
	case "init", "clone":
		if q.Branch != "" {
			return validateWorktreeBranch(q.Branch)
		}
	case "branch_create", "switch", "merge", "fetch", "pull", "push":
		return validateWorktreeBranch(q.Branch)
	case "commit":
		if strings.TrimSpace(q.Message) == "" || len(q.Message) > 16384 || strings.ContainsRune(q.Message, 0) {
			return fmt.Errorf("commit requires a non-empty message of at most 16384 bytes")
		}
	case "add", "unstage":
		if len(q.Paths) == 0 {
			return fmt.Errorf("%s requires explicit files", q.Action)
		}
	default:
		return fmt.Errorf("unknown Git action %q", q.Action)
	}
	if len(q.Paths) > 100 {
		return fmt.Errorf("at most 100 files per call")
	}
	return nil
}

func toolFilePath(dir, name string) error {
	if !fs.ValidPath(name) || !filepath.IsLocal(name) || !safeRelative(strings.ToLower(name)) || strings.ContainsAny(name, "\\:\x00\r\n") {
		return fmt.Errorf("expected a literal workspace-relative file: %q", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		dir = filepath.Join(dir, part)
		fi, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil // a tracked deletion is still a valid file argument
		}
		if err != nil {
			return err
		}
		if fi.IsDir() {
			if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("refusing nested repository in %q", name)
			}
		} else if !fi.Mode().IsRegular() {
			return fmt.Errorf("refusing link or special file in %q", name)
		}
	}
	if fi, err := os.Lstat(dir); err != nil || fi.IsDir() {
		return fmt.Errorf("expected a file: %q", name)
	}
	return nil
}

// Run executes one operation. A failed native operation is never retried
// against the other backend: it may have already changed the index or HEAD.
func (q ToolRequest) Run(ctx context.Context, dir string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := q.validate(); err != nil {
		return "", err
	}
	if dir == "" {
		return "", ErrNotRepository
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		if os.Getenv(key) != "" {
			return "", fmt.Errorf("repository override %s is not supported", key)
		}
	}
	if q.Action == "init" || q.Action == "clone" {
		return q.startRepository(ctx, dir)
	}
	repo, root, common, err := worktreeRepository(dir)
	if err != nil {
		return "", err
	}
	if (q.Action == "switch" || q.Action == "commit" || q.Action == "merge" || q.remoteAction()) && root != dir {
		return "", fmt.Errorf("%s needs a session at the checkout root", q.Action)
	}
	if len(q.Paths) != 0 {
		if err := q.checkFiles(repo, root, dir); err != nil {
			return "", err
		}
	}
	if q.writes() {
		if err := checkToolWrite(repo, root, common, q.Action); err != nil {
			return "", err
		}
	}
	switch q.Action {
	case "merge":
		return q.fastForward(ctx, repo, root, common, plumbing.NewBranchReferenceName(q.Branch))
	case "push", "pull", "fetch":
		ref, err := q.syncBranch(ctx, repo, root)
		if err != nil || q.Action != "pull" {
			return ref, err
		}
		return q.fastForward(ctx, repo, root, common, plumbing.ReferenceName(ref))
	case "log":
		if q.Limit == 0 {
			q.Limit = 20
		}
		page, err := History(ctx, dir, q.Offset, q.Limit)
		if err != nil {
			return "", err
		}
		return toolJSON(page)
	case "worktrees":
		if GitAvailable() {
			return toolJSON(listWorktrees(dir))
		}
		return toolJSON(builtinWorktrees(common))
	case "remotes":
		return toolJSON(listRemotes(dir))
	case "show":
		if q.Revision == "" {
			q.Revision = "HEAD"
		}
	}
	if GitAvailable() {
		return q.native(ctx, dir)
	}
	return q.builtin(ctx, dir, repo, root, common)
}

func (q ToolRequest) writes() bool {
	return q.remoteAction() || q.Action == "tag_create" || q.Action == "merge" || q.Action == "commit" || q.Action == "switch" || q.Action == "add" || q.Action == "unstage" || q.Action == "branch_create"
}

// A literal pathspec still selects former children when a directory has
// become a regular file. Check both snapshots before changing the index.
func (q ToolRequest) checkFiles(repo *git.Repository, root, dir string) error {
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	var tree *object.Tree
	if head, err := repo.Head(); err == nil {
		commit, err := repo.CommitObject(head.Hash())
		if err != nil {
			return err
		}
		tree, err = commit.Tree()
		if err != nil {
			return err
		}
	} else if !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return err
	}
	prefix, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	for _, name := range q.Paths {
		if err := toolFilePath(dir, name); err != nil {
			return err
		}
		path := filepath.ToSlash(filepath.Join(prefix, name))
		tracked := false
		if tree != nil {
			e, err := tree.FindEntry(path)
			if err == nil {
				if e.Mode == filemode.Dir || e.Mode == filemode.Submodule {
					return fmt.Errorf("not a file in HEAD: %q", name)
				}
				tracked = true
			} else if !errors.Is(err, object.ErrEntryNotFound) && !errors.Is(err, object.ErrDirectoryNotFound) {
				return err
			}
		}
		for _, e := range idx.Entries {
			if strings.HasPrefix(e.Name, path+"/") || strings.HasPrefix(path, e.Name+"/") || e.Name == path && (e.Mode == filemode.Dir || e.Mode == filemode.Submodule) {
				return fmt.Errorf("path crosses an indexed file or directory: %q", name)
			}
			if e.Name == path {
				tracked = true
			}
		}
		if _, err := os.Lstat(filepath.Join(dir, name)); !tracked && errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("not a tracked file: %q", name)
		}
	}
	return nil
}

func toolJSON(v any) (string, error) {
	out, err := json.Marshal(v)
	return string(out), err
}

func checkToolWrite(repo *git.Repository, root, common, action string) error {
	admin, _, ok := gitDirs(root)
	if !ok {
		return ErrNotRepository
	}
	for _, marker := range []string{"index.lock", "MERGE_HEAD", "REBASE_HEAD", "rebase-apply", "rebase-merge", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer"} {
		if _, err := os.Lstat(filepath.Join(admin, marker)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("refusing Git write while %s exists", marker)
		}
	}
	// Never run arbitrary repository scripts or silently bypass a gate.
	if !GitAvailable() || action == "push" || action == "pull" || action == "fetch" {
		if err := checkBuiltinWritePolicy(common, admin, action); err != nil {
			return err
		}
	}
	hooks := []string{"post-index-change"}
	switch action {
	case "commit":
		head, err := repo.Reference(plumbing.HEAD, false)
		if err != nil || !head.Target().IsBranch() || head.Target().Validate() != nil {
			return fmt.Errorf("commit requires a local branch")
		}
		hooks = append(hooks, "pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "reference-transaction")
	case "push":
		hooks = []string{"pre-push", "reference-transaction"}
	case "pull", "merge":
		hooks = append(hooks, "post-merge", "reference-transaction")
	case "branch_create", "tag_create", "fetch":
		hooks = []string{"reference-transaction"}
	case "switch":
		hooks = append(hooks, "post-checkout", "reference-transaction")
	}
	for _, name := range hooks {
		if _, err := os.Lstat(filepath.Join(common, "hooks", name)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s requires the repository's %s hook", action, name)
		}
	}
	return nil
}

// The native path asks git for its effective configuration. go-git doesn't
// evaluate includes or command-scope overrides, so fail closed on those.
func checkBuiltinWritePolicy(common, admin, action string) error {
	if os.Getenv("GIT_CONFIG_PARAMETERS") != "" || os.Getenv("GIT_CONFIG_COUNT") != "" {
		return fmt.Errorf("cannot verify command-scope Git commit policy")
	}
	files := gitConfigFiles()
	if global := os.Getenv("GIT_CONFIG_GLOBAL"); global != "" {
		files = []string{files[0], global}
	}
	if system := os.Getenv("GIT_CONFIG_SYSTEM"); system != "" {
		files[0] = system
	}
	if gitBool(os.Getenv("GIT_CONFIG_NOSYSTEM")) && os.Getenv("GIT_CONFIG_NOSYSTEM") != "" {
		files = files[1:]
	}
	for _, path := range append(files, filepath.Join(common, "config"), filepath.Join(admin, "config.worktree")) {
		if path == os.DevNull || path == "/dev/null" {
			continue
		}
		data, err := readSmallFile(path, configFileLimit)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		cfg := config.New()
		if err != nil || config.NewDecoder(bytes.NewReader(data)).Decode(cfg) != nil || cfg.HasSection("include") || cfg.HasSection("includeIf") {
			return fmt.Errorf("cannot verify Git commit policy in %s", path)
		}
		// go-git has no clean/smudge driver. Never stage unfiltered bytes
		// or replace the working files when a driver is mandatory.
		if !GitAvailable() && (action == "add" || action == "switch" || action == "merge" || action == "pull") {
			for _, filter := range cfg.Section("filter").Subsections {
				if filter.HasOption("required") && gitBool(filter.Option("required")) {
					return errors.New("operation requires a configured Git filter")
				}
			}
		}
		if action == "tag_create" && gitBool(cfg.Section("tag").Option("gpgSign")) && cfg.Section("tag").HasOption("gpgSign") {
			return errors.New("tag requires the configured signing workflow")
		}
		commit := cfg.Section("commit")
		if cfg.Section("core").HasOption("hooksPath") || action == "commit" && commit.HasOption("gpgSign") && gitBool(commit.Option("gpgSign")) {
			return fmt.Errorf("%s requires the configured Git hooks or signing workflow", action)
		}
	}
	return nil
}
