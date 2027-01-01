package session_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
	"github.com/cucumber/godog"
)

func TestWorkspaceGroupSessionFeature(t *testing.T) {
	l := newLifecycleManager(t)
	home := filepath.Join(l.root, "home")
	repo, docs, editor := t.TempDir(), t.TempDir(), t.TempDir()
	var id string
	ctx := t.Context()
	suite := godog.TestSuite{Name: "group-session", Options: &godog.Options{TestingT: t, Paths: []string{"../../features/workspace_group_session.feature"}, Format: "progress"}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a saved project named Catalog with no additional folders$`, func() error {
			return workspace.Save(home, l.root, workspace.Group{Name: "Catalog", Description: "Products"})
		})
		sc.Step(`^the operator starts a session with just the saved project$`, func() error {
			l.mgr.UseSavedWorkspaceGroup(true)
			res, err := l.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: l.root})
			if err != nil {
				return err
			}
			id = res.SessionID
			return nil
		})
		sc.Step(`^the session keeps Catalog without additional access$`, func() error {
			st := l.mgr.SessionByID(id)
			g := st.WorkspaceGroup()
			if g.ID != workspace.Identity(l.root, "Catalog") || g.Name != "Catalog" || g.Description != "Products" || len(g.Folders) != 0 || len(st.GetAdditionalDirectories()) != 0 {
				return fmt.Errorf("unexpected project or roots: %+v, %q", g, st.GetAdditionalDirectories())
			}
			return nil
		})
		sc.Step(`^a saved workspace group with instructions and a writable repository$`, func() error {
			return workspace.Save(home, l.root, workspace.Group{Name: "suite", Folders: []workspace.Folder{{Name: "api", Path: repo, Access: "workspace", DependsOn: []string{"docs"}}, {Name: "docs", Path: docs, Instructions: "startup"}}})
		})
		sc.Step(`^the operator starts a session with the saved group and an editor root$`, func() error {
			l.mgr.UseSavedWorkspaceGroup(true)
			res, err := l.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: l.root, AdditionalDirectories: []string{editor}})
			if err != nil {
				return err
			}
			id = res.SessionID
			st := l.mgr.SessionByID(id)
			if roots := st.GetAdditionalDirectories(); len(roots) != 2 || roots[0] != editor || !session.SameWorkspacePath(roots[1], repo) {
				return fmt.Errorf("combined roots: %q", roots)
			}
			return nil
		})
		sc.Step(`^the saved group is forgotten and the client reopens without editor roots$`, func() error {
			if err := workspace.Delete(home, l.root); err != nil {
				return err
			}
			l.mgr.ForgetLiveSession(id)
			_, err := l.mgr.HandleSessionLoad(ctx, acp.SessionLoadParams{SessionID: id, CWD: l.root})
			return err
		})
		sc.Step(`^the original group remains and only its writable repository grants access$`, func() error {
			st := l.mgr.SessionByID(id)
			g := st.WorkspaceGroup()
			if g.Name != "suite" || len(g.Folders) != 2 || len(st.AdditionalDirectoriesForPersist()) != 0 {
				return fmt.Errorf("bad restored group: %+v", g)
			}
			g.Folders[0].DependsOn[0] = "changed"
			if st.WorkspaceGroup().Folders[0].DependsOn[0] != "docs" {
				return errors.New("shared group state")
			}
			roots := st.GetAdditionalDirectories()
			if len(roots) != 1 || !session.SameWorkspacePath(roots[0], repo) {
				return fmt.Errorf("unexpected roots %q", roots)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("group scenario failed")
	}
}

func TestWorkspaceGroupReadOnlyAndLock(t *testing.T) {
	l := newLifecycleManager(t)
	ctx := t.Context()
	res, err := l.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	g := workspace.Group{Folders: []workspace.Folder{{Name: "docs", Path: t.TempDir(), Access: "read_only"}}}
	unlock, err := l.mgr.AcquireComposerTurnLock(st.ID, st)
	if err != nil {
		t.Fatal(err)
	}
	err = l.mgr.ApplyWorkspaceGroup(ctx, st, g)
	unlock()
	if !errors.Is(err, session.ErrSessionTurnBusy) {
		t.Fatalf("locked: %v", err)
	}
	if err = l.mgr.ApplyWorkspaceGroup(ctx, st, g); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*session.TurnRestriction{nil, {AllowedTools: []string{"read", "write"}, AskAlways: true}} {
		st.SetTurnRestriction(r)
		got := st.GetTurnRestriction()
		if got == nil || !got.ConfineToWorkspace || !got.Allows("read") || got.Allows("write") || got.Allows("spawn_agent") || got.Allows("run_command") || got.Allows("mcp_foo") || r != nil && (!got.AskAlways || got.Allows("glob")) {
			t.Fatalf("unsafe restriction: %+v", got)
		}
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "hello"})
	if err = l.mgr.ApplyWorkspaceGroup(ctx, st, workspace.Group{}); !errors.Is(err, session.ErrSessionTurnBusy) {
		t.Fatalf("after prompt: %v", err)
	}
}

func TestWorkspaceGroupIdentity(t *testing.T) {
	l := newLifecycleManager(t)
	ctx := t.Context()
	res, err := l.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	extra := filepath.Join(t.TempDir(), "checkout")
	if err = os.Mkdir(extra, 0700); err != nil {
		t.Fatal(err)
	}
	g := workspace.Group{Folders: []workspace.Folder{{Name: "api", Path: extra, Access: "workspace"}}}
	if err = l.mgr.ApplyWorkspaceGroup(ctx, st, g); err != nil {
		t.Fatal(err)
	}
	if ids := l.mgr.SessionsInWorkspace(extra, "another"); len(ids) != 1 || ids[0] != st.ID {
		t.Errorf("extra checkout not protected: %v", ids)
	}
	if err = os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(t.TempDir(), extra); err == nil && len(st.GetAdditionalDirectories()) != 0 {
		t.Error("group authorized a replacement link")
	}
	if err = l.mgr.SetSessionWorkspace(ctx, st, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if len(st.WorkspaceGroup().Folders) != 0 {
		t.Error("unrelated project inherited group")
	}
}
