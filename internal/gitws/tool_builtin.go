package gitws

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func (q ToolRequest) builtin(ctx context.Context, dir string, repo *git.Repository, root, common string) (string, error) {
	switch q.Action {
	case "branches", "tags", "refs":
		refs, err := repo.References()
		if err != nil {
			return "", err
		}
		var names []string
		err = refs.ForEach(func(ref *plumbing.Reference) error {
			n := ref.Name()
			switch {
			case q.Action == "branches" && n.IsBranch(), q.Action == "tags" && n.IsTag():
				names = append(names, n.Short())
			case q.Action == "refs" && (n.IsBranch() || n.IsTag() || n.IsRemote()):
				resolved, err := repo.Reference(n, true)
				if err != nil {
					return err
				}
				names = append(names, resolved.Hash().String()+" "+n.String())
			}
			return ctx.Err()
		})
		sort.Strings(names)
		return strings.Join(names, "\n"), err
	case "show":
		return q.builtinShow(ctx, repo)
	case "branch_create", "tag_create":
		tip, err := builtinCommitOf(repo, plumbing.HEAD)
		if err != nil {
			return "", err
		}
		if q.Action == "tag_create" {
			return q.Revision, createBuiltinRef(repo, common, plumbing.NewTagReferenceName(q.Revision), tip)
		}
		return q.Branch, createBuiltinRef(repo, common, plumbing.NewBranchReferenceName(q.Branch), tip)
	case "commit":
		wt, err := repo.Worktree()
		if err != nil {
			return "", err
		}
		h, err := wt.Commit(strings.TrimRight(q.Message, "\n")+"\n", &git.CommitOptions{})
		if err != nil {
			return "", err
		}
		return h.String(), nil
	}
	bw, err := openBuiltinWorkspace(dir)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch q.Action {
	case "switch":
		return q.Branch, bw.switchForTool(ctx, common, q.Branch)
	case "status":
		var lines []string
		for name, s := range bw.status {
			if rel, ok := bw.under(name); ok {
				lines = append(lines, fmt.Sprintf("%c%c %s", s.Staging, s.Worktree, rel))
			}
		}
		sort.Strings(lines)
		admin, _, _ := gitDirs(root)
		branch := headRefBranch(admin)
		if branch == "" {
			branch = "HEAD (detached)"
		}
		return strings.Join(append([]string{"## " + branch}, lines...), "\n"), nil
	case "diff":
		return bw.toolDiff(ctx, q)
	case "add", "unstage":
		if err := bw.toolIndex(ctx, q); err != nil {
			return "", err
		}
		return toolJSON(q.Paths)
	default:
		return "", fmt.Errorf("unknown Git action %q", q.Action)
	}
}

func (q ToolRequest) builtinShow(ctx context.Context, repo *git.Repository) (string, error) {
	var h plumbing.Hash
	if q.Revision == "HEAD" {
		head, err := repo.Head()
		if err != nil {
			return "", err
		}
		h = head.Hash()
	} else if len(q.Revision) != 40 {
		return "", fmt.Errorf("go-git requires a SHA-1 commit ID")
	} else {
		h = plumbing.NewHash(q.Revision)
	}
	c, err := repo.CommitObject(h)
	if err != nil {
		return "", err
	}
	var before *object.Tree
	if c.NumParents() > 0 {
		parent, err := c.Parent(0)
		if err != nil {
			return "", err
		}
		before, err = parent.Tree()
		if err != nil {
			return "", err
		}
	}
	after, err := c.Tree()
	if err != nil {
		return "", err
	}
	changes, err := object.DiffTreeContext(ctx, before, after)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "commit %s\nAuthor: %s\nDate: %s\n\n%s\n", h, c.Author.String(), c.Author.When, c.Message)
	for _, ch := range changes {
		switch {
		case ch.From.Name == "":
			fmt.Fprintf(&out, "A\t%s\n", ch.To.Name)
		case ch.To.Name == "":
			fmt.Fprintf(&out, "D\t%s\n", ch.From.Name)
		default:
			fmt.Fprintf(&out, "M\t%s\n", ch.To.Name)
		}
	}
	return out.String(), nil
}

func (bw *builtinWorkspace) switchForTool(ctx context.Context, common, branch string) error {
	if !bw.status.IsClean() {
		return fmt.Errorf("switch requires a clean checkout")
	}
	unlock, err := lockBuiltinWorktrees(common)
	if err != nil {
		return err
	}
	defer unlock()
	for _, wt := range builtinWorktrees(common) {
		if wt.Branch == branch && !samePath(wt.Path, bw.root) {
			return fmt.Errorf("branch %q already checked out in another worktree", branch)
		}
	}
	name := plumbing.NewBranchReferenceName(branch)
	tip, err := builtinCommitOf(bw.repo, name)
	if err != nil {
		return err
	}
	if err := bw.checkToolCheckout(ctx, tip); err != nil {
		return err
	}
	return bw.wt.Checkout(&git.CheckoutOptions{Branch: name})
}

func (bw *builtinWorkspace) checkToolCheckout(ctx context.Context, tip plumbing.Hash) error {
	c, err := bw.repo.CommitObject(tip)
	if err != nil {
		return err
	}
	tree, err := c.Tree()
	if err != nil {
		return err
	}
	// Status omits ignored files. go-git may overwrite one when the target
	// branch tracks it, even when CheckoutOptions.Force is false.
	changes, err := object.DiffTreeContext(ctx, bw.head, tree)
	if err != nil {
		return err
	}
	filters := toolFilters{workspace: bw, target: tree}
	for _, change := range changes {
		path := change.To.Name
		if path == "" {
			path = change.From.Name
		}
		if err := toolFilePath(bw.root, path); err != nil {
			return err
		}
		if change.To.Name != "" {
			if err := filters.check(path); err != nil {
				return err
			}
		}
		if change.From.Name == "" {
			if _, err := os.Lstat(filepath.Join(bw.root, filepath.FromSlash(path))); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("checkout would overwrite %q", path)
			}
		}
	}
	return nil
}
