package gitws

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
)

func (q ToolRequest) remoteAction() bool {
	return q.Action == "fetch" || q.Action == "pull" || q.Action == "push"
}

// The approved destination must match the one configured in this checkout.
// Never follow a pushurl, configured refspec, transport helper or URL rewrite.
func (q ToolRequest) checkedOrigin(repo *git.Repository) error {
	cfg, err := repo.Config()
	if err != nil {
		return errors.New("cannot verify origin")
	}
	origin := cfg.Raw.Section("remote").Subsection("origin")
	urls := origin.OptionAll("url")
	if len(urls) != 1 || urls[0] != q.URL || origin.HasOption("pushurl") || origin.HasOption("mirror") {
		return errors.New("supply the exact, single origin URL without a push override")
	}
	return q.checkURL()
}

func (q ToolRequest) checkURL() error {
	if q.URL == "" || strings.ContainsAny(q.URL, "\x00\r\n?#") {
		return errors.New("invalid origin URL")
	}
	if filepath.IsAbs(q.URL) && !strings.HasPrefix(filepath.ToSlash(q.URL), "//") {
		if !isBare(q.URL) {
			return errors.New("a local origin must be a bare repository")
		}
		if q.Action == "push" {
			if err := checkBuiltinWritePolicy(q.URL, q.URL, "push"); err != nil {
				return err
			}
			for _, hook := range []string{"pre-receive", "update", "post-receive", "post-update", "reference-transaction"} {
				if _, err := os.Lstat(filepath.Join(q.URL, "hooks", hook)); !errors.Is(err, os.ErrNotExist) {
					return errors.New("local origin requires its receive hooks")
				}
			}
		}
		return nil
	}
	u, err := url.Parse(q.URL)
	if err == nil && u.Hostname() != "" && u.Path != "" && !strings.HasPrefix(u.Hostname(), "-") {
		if u.Scheme == "https" && u.User == nil || u.Scheme == "ssh" && u.User.String() == "git" {
			return nil
		}
	}

	return errors.New("use a credential-free HTTPS URL, ssh://git@host/path, or an absolute bare repository path")
}

// Transfer just the selected branch, never origin's configured refspecs.
func (q ToolRequest) syncBranch(ctx context.Context, repo *git.Repository, root string) (string, error) {
	if err := q.checkedOrigin(repo); err != nil {
		return "", err
	}
	branch := plumbing.NewBranchReferenceName(q.Branch)
	if q.Action != "fetch" {
		head, err := repo.Head()
		if err != nil || head.Name() != branch {
			return "", errors.New("pull and push require the current local branch")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tracking := plumbing.NewRemoteReferenceName("origin", q.Branch)
	if GitAvailable() {
		_, err := q.native(ctx, root)
		return tracking.String(), err
	}
	installFileTransport()
	spec := gitconfig.RefSpec(branch.String() + ":" + tracking.String())
	remote := git.NewRemote(repo.Storer, &gitconfig.RemoteConfig{Name: "origin", URLs: []string{q.URL}, Fetch: []gitconfig.RefSpec{spec}})
	var err error
	if q.Action == "push" {
		err = remote.PushContext(ctx, &git.PushOptions{Auth: toolAuth(q.URL), RemoteName: "origin", RefSpecs: []gitconfig.RefSpec{gitconfig.RefSpec(branch.String() + ":" + branch.String())}})
	} else {
		err = remote.FetchContext(ctx, &git.FetchOptions{Auth: toolAuth(q.URL), RemoteName: "origin", RefSpecs: []gitconfig.RefSpec{spec}, Tags: git.NoTags})
	}
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%s origin/%s: %s", q.Action, q.Branch, redactURLCredentials(err.Error()))
	}
	return tracking.String(), nil
}

func (q ToolRequest) fastForward(ctx context.Context, repo *git.Repository, root, common string, source plumbing.ReferenceName) (string, error) {
	unlock, err := lockBuiltinWorktrees(common)
	if err != nil {
		return "", err
	}
	defer unlock()
	head, err := repo.Head()
	if err != nil || !head.Name().IsBranch() || q.Action == "pull" && head.Name() != plumbing.NewBranchReferenceName(q.Branch) {
		return "", errors.New("fast-forward requires the selected local branch")
	}
	tip, err := builtinCommitOf(repo, source)
	if err != nil {
		return "", err
	}
	if head.Hash() == tip {
		return tip.String(), nil
	}
	if GitAvailable() {
		q.Revision = tip.String()
		return q.native(ctx, root)
	}
	current, err := repo.CommitObject(head.Hash())
	if err != nil {
		return "", err
	}
	target, err := repo.CommitObject(tip)
	if err != nil {
		return "", err
	}
	ff, err := current.IsAncestor(target)
	if err != nil {
		return "", err
	}
	if !ff {
		included, err := target.IsAncestor(current)
		if err != nil {
			return "", err
		}
		if included {
			return head.Hash().String(), nil
		}
		return "", git.ErrNonFastForwardUpdate
	}
	bw, err := openBuiltinWorkspace(root)
	if err != nil {
		return "", err
	}
	if !bw.status.IsClean() {
		return "", errors.New("fast-forward requires a clean checkout")
	}
	if err := bw.checkToolCheckout(ctx, tip); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := bw.wt.Reset(&git.ResetOptions{Mode: git.MergeReset, Commit: tip}); err != nil {
		return "", err
	}
	return tip.String(), nil
}

func (q ToolRequest) startRepository(ctx context.Context, dir string) (string, error) {
	if _, _, ok := nearestDotGit(dir); ok || isBare(dir) {
		return "", errors.New("refusing to initialize inside an existing repository")
	}
	if q.Action == "init" {
		if q.Branch == "" {
			q.Branch = "main"
		}
		if GitAvailable() {
			return q.native(ctx, dir)
		}
		_, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName(q.Branch)}})
		return q.Branch, err
	}
	if err := q.checkURL(); err != nil {
		return "", err
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		return "", errors.New("clone requires an empty session folder")
	}
	// Both clone implementations clean their destination on failure. Give
	// them a private directory, not the session folder other calls can use.
	stage, err := os.MkdirTemp(dir, ".coddy-clone-")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if GitAvailable() {
		if _, err := q.native(ctx, stage); err != nil {
			return "", err
		}
	} else if err := q.cloneBuiltin(ctx, stage); err != nil {
		return "", err
	}
	if err := publishToolClone(dir, stage, os.Rename); err != nil {
		// A file already visible in the session might have been edited.
		// Never delete a partially published checkout on a failed rollback.
		cleanup = false
		return "", fmt.Errorf("%w; clone files retained at %s", err, stage)
	}
	return "cloned into the session folder", nil
}

func publishToolClone(dir, stage string, move func(string, string) error) (err error) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(stage) {
		return errors.New("session folder changed during clone")
	}
	files, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	// Publish .git last, so an incomplete checkout cannot be used as a repository.
	var moved []os.FileInfo
	defer func() {
		if err == nil {
			return
		}
		for i := len(moved) - 1; i >= 0; i-- {
			old := moved[i]
			dest := filepath.Join(dir, old.Name())
			src := filepath.Join(stage, old.Name())
			info, statErr := os.Lstat(dest)
			if statErr != nil || !os.SameFile(info, old) {
				err = errors.Join(err, fmt.Errorf("cannot roll back changed path %s", dest))
				continue
			}
			if _, e := os.Lstat(src); !errors.Is(e, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("rollback path occupied: %s", src))
				continue
			}
			err = errors.Join(err, os.Rename(dest, src))
		}
	}()
	for i, file := range files {
		if file.Name() == ".git" {
			copy(files[i:], files[i+1:])
			files[len(files)-1] = file
			break
		}
	}
	for _, file := range files {
		dest := filepath.Join(dir, file.Name())
		if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
			return errors.New("session folder changed during clone")
		}
		fi, err := file.Info()
		if err != nil {
			return err
		}
		if err := move(filepath.Join(stage, file.Name()), dest); err != nil {
			return err
		}
		moved = append(moved, fi)
	}
	return nil
}

func (q ToolRequest) cloneBuiltin(ctx context.Context, dir string) error {
	installFileTransport()
	opts := &git.CloneOptions{URL: q.URL, Auth: toolAuth(q.URL)}
	if q.Branch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(q.Branch)
	}
	_, err := git.PlainCloneContext(ctx, dir, false, opts)
	if err != nil {
		return fmt.Errorf("clone: %s", redactURLCredentials(err.Error()))
	}
	return nil
}
