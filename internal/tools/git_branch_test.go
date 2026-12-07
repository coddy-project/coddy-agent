package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws/gitwstest"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestGitBranchTools(t *testing.T) {
	dir := t.TempDir()
	gitwstest.Git(t, dir, "init")
	gitwstest.Git(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
	env := &tools.Env{CWD: dir}
	r := tools.NewRegistry()
	before, err := r.Execute(context.Background(), "git_branch_list", `{}`, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Execute(context.Background(), "git_branch_create", `{"branch":"feature/test"}`, env); err != nil {
		t.Fatal(err)
	}
	after, err := r.Execute(context.Background(), "git_branch_list", `{}`, env)
	if err != nil || !strings.Contains(after, "feature/test") || strings.Contains(before, "feature/test") {
		t.Fatalf("before=%s after=%s err=%v", before, after, err)
	}
	if _, err = r.Execute(context.Background(), "git_branch_create", `{"branch":"feature/test"}`, env); err == nil {
		t.Fatal("existing branch was overwritten")
	}
	if _, err = r.Execute(context.Background(), "git_branch_create", `{"branch":"-D"}`, env); err == nil {
		t.Fatal("option accepted as branch")
	}
	if env.CWD != dir || env.WorkspaceChanged {
		t.Fatal("workspace changed")
	}
}
