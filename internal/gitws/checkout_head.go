package gitws

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/go-git/go-git/v5/plumbing"
)

// CheckoutHead returns the main checkout path (when known) and the local branch
// named by HEAD, including an unborn branch. It does not resolve the ref, load
// repository config or run git. Only a .git directory or a registered linked
// worktree can supply HEAD, not a standalone gitdir pointer.
func CheckoutHead(dir string) (repoRoot, branch string) {
	if !filepath.IsAbs(dir) || len(dir) > pointerFileLimit {
		return "", ""
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", ""
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", ""
	}
	for depth := 0; depth < 128; depth++ {
		if filepath.Base(dir) == ".git" {
			break
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return checkoutHeadAt(dir)
		} else if !errors.Is(err, os.ErrNotExist) {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", ""
}

func checkoutHeadAt(dir string) (repoRoot, branch string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", ""
	}
	defer func() { _ = root.Close() }()
	if common := openCheckoutDir(root, ".git"); common != nil {
		defer func() { _ = common.Close() }()
		if !checkoutStorage(common) {
			return "", ""
		}
		return dir, checkoutBranch(common)
	}
	target, ok := strings.CutPrefix(checkoutPointer(root, ".git"), "gitdir:")
	if !ok || strings.TrimSpace(target) == "" {
		return "", ""
	}
	return linkedCheckoutHead(dir, checkoutPointerPath(dir, strings.TrimSpace(target)))
}

func linkedCheckoutHead(dir, adminPath string) (repoRoot, branch string) {
	worktreesPath := filepath.Dir(adminPath)
	if filepath.Base(worktreesPath) != "worktrees" {
		return "", ""
	}
	commonPath := filepath.Dir(worktreesPath)
	if real, err := filepath.EvalSymlinks(commonPath); err != nil || real != commonPath {
		return "", ""
	}
	common, err := os.OpenRoot(commonPath)
	if err != nil {
		return "", ""
	}
	defer func() { _ = common.Close() }()
	if !checkoutStorage(common) {
		return "", ""
	}
	worktrees := openCheckoutDir(common, "worktrees")
	if worktrees == nil {
		return "", ""
	}
	defer func() { _ = worktrees.Close() }()
	admin := openCheckoutDir(worktrees, filepath.Base(adminPath))
	if admin == nil {
		return "", ""
	}
	defer func() { _ = admin.Close() }()
	if checkoutPointerPath(adminPath, checkoutPointer(admin, "commondir")) != commonPath ||
		checkoutPointerPath(adminPath, checkoutPointer(admin, "gitdir")) != filepath.Join(dir, ".git") {
		return "", ""
	}
	if filepath.Base(commonPath) == ".git" {
		repoRoot = filepath.Dir(commonPath)
	}
	return repoRoot, checkoutBranch(admin)
}

func checkoutStorage(root *os.Root) bool {
	for _, name := range []string{"objects", "refs"} {
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// OpenRoot confines later lookups. Lstat and SameFile also reject a symlink
// or a directory swapped out between the look and the open.
func openCheckoutDir(root *os.Root, name string) *os.Root {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil
	}
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(info, opened) {
		_ = dir.Close()
		return nil
	}
	return dir
}

func checkoutPointer(root *os.Root, name string) string {
	f, err := OpenRegularIn(root, name)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, pointerFileLimit+1))
	if err != nil || len(body) > pointerFileLimit {
		return ""
	}
	return strings.TrimSpace(string(body))
}

func checkoutPointerPath(dir, target string) string {
	if target == "" || strings.ContainsAny(target, "\x00\r\n") {
		return ""
	}
	if !filepath.IsAbs(target) {
		return filepath.Join(dir, target)
	}
	return filepath.Clean(target)
}

func checkoutBranch(root *os.Root) string {
	target, ok := strings.CutPrefix(checkoutPointer(root, "HEAD"), "ref:")
	if !ok {
		return ""
	}
	ref := strings.TrimSpace(target)
	name := plumbing.ReferenceName(ref)
	if !utf8.ValidString(ref) || !name.IsBranch() || name.Validate() != nil {
		return ""
	}
	return name.Short()
}
