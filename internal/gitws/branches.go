package gitws

import (
	"fmt"
	"strings"
)

// ListBranches lists local branch names without changing the repository.
func ListBranches(dir string) ([]string, error) {
	out, err := runGit(dir, "for-each-ref", "--format=%(refname:strip=2)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return []string{}, nil
	}
	return strings.Split(out, "\n"), nil
}

// CreateBranch creates a local branch at HEAD without switching the checkout.
func CreateBranch(dir, branch string) error {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	if _, err := runGit(dir, "check-ref-format", "refs/heads/"+branch); err != nil {
		return err
	}
	_, err := runGit(dir, "branch", "--no-track", "--", branch, "HEAD")
	return err
}
