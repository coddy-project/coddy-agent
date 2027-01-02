package gitws

import (
	"context"
	"fmt"
	"strings"
)

// ListBranches lists local branch names without changing the repository.
func ListBranches(dir string) ([]string, error) {
	var out string
	var err error
	if GitAvailable() {
		out, err = runGit(dir, "for-each-ref", "--format=%(refname:strip=2)", "refs/heads/")
	} else {
		out, err = (ToolRequest{Action: "branches"}).Run(context.Background(), dir)
	}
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
	if !GitAvailable() {
		_, err := (ToolRequest{Action: "branch_create", Branch: branch}).Run(context.Background(), dir)
		return err
	}
	if _, err := runGit(dir, "check-ref-format", "refs/heads/"+branch); err != nil {
		return err
	}
	_, err := runGit(dir, "branch", "--no-track", "--", branch, "HEAD")
	return err
}
