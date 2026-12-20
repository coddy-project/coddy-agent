package gitws

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func checkoutFixture(t *testing.T) (main, linked, common, admin string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main = filepath.Join(base, "main")
	linked = filepath.Join(base, "linked")
	common = filepath.Join(main, ".git")
	admin = filepath.Join(common, "worktrees", "linked")
	for _, dir := range []string{admin, filepath.Join(common, "objects"), filepath.Join(common, "refs"), linked} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(common, "HEAD"):     "ref: refs/heads/main\n",
		filepath.Join(admin, "HEAD"):      "ref: refs/heads/feature/linked\n",
		filepath.Join(admin, "commondir"): "../..\n",
		filepath.Join(admin, "gitdir"):    "../../../../linked/.git\n",
		filepath.Join(linked, ".git"):     "gitdir: ../main/.git/worktrees/linked\n",
	} {
		writeCheckoutMarker(t, path, body)
	}
	return main, linked, common, admin
}

func writeCheckoutMarker(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutHeadRelativeWorktreePointers(t *testing.T) {
	main, linked, common, admin := checkoutFixture(t)
	if root, branch := CheckoutHead(linked); root != main || branch != "feature/linked" {
		t.Fatalf("CheckoutHead = (%q, %q), want (%q, feature/linked)", root, branch, main)
	}
	writeCheckoutMarker(t, filepath.Join(admin, "gitdir"), filepath.Join(main, ".git")+"\n")
	if root, branch := CheckoutHead(linked); root != "" || branch != "" {
		t.Fatalf("mismatched backlink returned (%q, %q)", root, branch)
	}
	writeCheckoutMarker(t, filepath.Join(admin, "gitdir"), filepath.Join(linked, ".git")+"\n")
	writeCheckoutMarker(t, filepath.Join(admin, "commondir"), filepath.Dir(common)+"\n")
	if root, branch := CheckoutHead(linked); root != "" || branch != "" {
		t.Fatalf("mismatched commondir returned (%q, %q)", root, branch)
	}
	writeCheckoutMarker(t, filepath.Join(linked, ".git"), "gitdir: "+common+"\n")
	if root, branch := CheckoutHead(linked); root != "" || branch != "" {
		t.Fatalf("unregistered pointer returned (%q, %q)", root, branch)
	}
}

func TestCheckoutHeadOmitsUnavailableBranch(t *testing.T) {
	main, _, common, _ := checkoutFixture(t)
	for name, body := range map[string]string{
		"detached":       strings.Repeat("a", 40) + "\n",
		"non-local ref":  "ref: refs/remotes/origin/main\n",
		"invalid branch": "ref: refs/heads/../elsewhere\n",
		"over limit":     "ref: refs/heads/" + strings.Repeat("a", pointerFileLimit),
	} {
		t.Run(name, func(t *testing.T) {
			writeCheckoutMarker(t, filepath.Join(common, "HEAD"), body)
			if root, branch := CheckoutHead(main); root != main || branch != "" {
				t.Fatalf("CheckoutHead = (%q, %q), want main checkout and no branch", root, branch)
			}
		})
	}
	for _, cwd := range []string{t.TempDir(), filepath.Join(main, "missing")} {
		if root, branch := CheckoutHead(cwd); root != "" || branch != "" {
			t.Fatalf("CheckoutHead(%q) = (%q, %q), want neither", cwd, root, branch)
		}
	}
}

func TestCheckoutHeadRejectsSymlinkMetadata(t *testing.T) {
	main, linked, common, admin := checkoutFixture(t)
	for _, paths := range [][2]string{
		{filepath.Join(main, ".git"), common + "-real"},
		{filepath.Join(common, "HEAD"), filepath.Join(common, "HEAD-real")},
		{filepath.Join(linked, ".git"), filepath.Join(linked, ".git-real")},
		{admin, admin + "-real"},
	} {
		t.Run(filepath.Base(paths[0])+"-in-"+filepath.Base(filepath.Dir(paths[0])), func(t *testing.T) {
			if err := os.Rename(paths[0], paths[1]); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Rename(paths[1], paths[0]); err != nil {
					t.Error(err)
				}
			})
			if err := os.Symlink(paths[1], paths[0]); err != nil {
				t.Skipf("symlink: %v", err)
			}
			t.Cleanup(func() {
				if err := os.Remove(paths[0]); err != nil {
					t.Error(err)
				}
			})
			cwd := main
			if paths[0] == admin || filepath.Dir(paths[0]) == linked {
				cwd = linked
			}
			if _, branch := CheckoutHead(cwd); branch != "" {
				t.Fatalf("symlink metadata supplied branch %q", branch)
			}
		})
	}
}
