package agent

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws/gitwstest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheWorktreeContextFollowsSessionWorkspace(t *testing.T) {
	main, worktree := gitwstest.ProjectWithWorktree(t)
	state := &session.State{CWD: main}
	a := &Agent{state: state}
	if got := a.gitWorkspaceSection(); strings.Contains(got, "Keep implementation work in this worktree") {
		t.Fatalf("main checkout has worktree instruction: %s", got)
	}
	state.SetCWD(worktree)
	if got := a.gitWorkspaceSection(); !strings.Contains(got, "Keep implementation work in this worktree") {
		t.Fatalf("linked worktree lacks instruction: %s", got)
	}
	state.SetCWD(main)
	if got := a.gitWorkspaceSection(); strings.Contains(got, "Keep implementation work in this worktree") {
		t.Fatalf("instruction remains after leaving worktree: %s", got)
	}
}

func TestPromptCacheWebUIWorktreeGuidanceWithoutGit(t *testing.T) {
	main, linked := gitwstest.ProjectWithWorktree(t)
	a := identityAgent(t, main)
	st := sessionStatePtr(a.state)
	st.SetSurfaceWorktree(true)
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		cwd  string
		want bool
	}{{main, false}, {linked, true}, {t.TempDir(), false}} {
		st.SetCWD(tc.cwd)
		sys := a.buildSystemPromptParts("agent", nil, nil)
		runtime := a.buildTurnRuntimeContext(sys)
		if strings.Contains(sys.Content, webUIWorktreePrompt) != tc.want ||
			strings.Contains(runtime.instructions, webUIWorktreePrompt) != tc.want ||
			strings.Contains(sys.DynamicSystem, webUIWorktreePrompt) {
			t.Errorf("unexpected worktree guidance for %q (want %t in legacy system and dynamic runtime)", tc.cwd, tc.want)
		}
	}
}
