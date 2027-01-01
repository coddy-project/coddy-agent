package session_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceGroupLinkedSelectionRequiresSavedRecord(t *testing.T) {
	l := newLifecycleManager(t)
	res, err := l.mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	folder := workspace.Folder{Name: "extra", Path: t.TempDir(), Access: "workspace"}
	forged := workspace.Group{ID: "missing-project", Revision: "client-revision", Name: "forged", Folders: []workspace.Folder{folder}}
	if err := l.mgr.ApplyWorkspaceGroup(t.Context(), st, forged); err == nil {
		t.Fatal("accepted a linked project absent from the server")
	}
	if got := st.WorkspaceGroup(); len(got.Folders) != 0 {
		t.Fatalf("failed selection changed group: %+v", got)
	}
	forged.Revision = ""
	if err := l.mgr.ApplyWorkspaceGroup(t.Context(), st, forged); err != nil {
		t.Fatalf("legacy plain group: %v", err)
	}
	if got := st.WorkspaceGroup(); got.ID == forged.ID {
		t.Fatalf("trusted raw client ID: %+v", got)
	}
}

func TestWorkspaceGroupLinkedSelectionUsesServerRecord(t *testing.T) {
	l := newLifecycleManager(t)
	home := filepath.Join(l.root, "home")
	serverFolder, clientFolder := t.TempDir(), t.TempDir()
	saved, err := workspace.SaveGuarded(home, l.root, workspace.Group{Name: "server", Folders: []workspace.Folder{{Name: "extra", Path: serverFolder, Access: "workspace"}}}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := l.mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	client := workspace.Group{ID: saved.ID, Revision: "stale", Name: "client", Folders: []workspace.Folder{{Name: "extra", Path: clientFolder, Access: "workspace"}}}
	if err := l.mgr.ApplyWorkspaceGroup(t.Context(), st, client); err != nil {
		t.Fatal(err)
	}
	if got := st.WorkspaceGroup(); got.Name != "server" || !session.SameWorkspacePath(got.Folders[0].Path, serverFolder) || got.Revision != saved.Revision {
		t.Fatalf("selection did not use latest saved group: %+v", got)
	}
}

func TestWorkspaceGroupNamedOnlySelection(t *testing.T) {
	l := newLifecycleManager(t)
	saved, err := workspace.SaveGuarded(filepath.Join(l.root, "home"), l.root, workspace.Group{Name: "named"}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := l.mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	if err := l.mgr.ApplyWorkspaceGroup(t.Context(), st, saved); err != nil {
		t.Fatal(err)
	}
	if got := st.WorkspaceGroup(); got.Name != "named" || got.ID != saved.ID {
		t.Fatalf("named-only project lost: %+v", got)
	}
}

func TestWorkspaceGroupRefreshAtTurnAdmission(t *testing.T) {
	l := newLifecycleManager(t)
	home := filepath.Join(l.root, "home")
	first, second := t.TempDir(), t.TempDir()
	g := workspace.Group{Name: "project", Folders: []workspace.Folder{{Name: "extra", Path: first, Access: "workspace"}}}
	saved, err := workspace.SaveGuarded(home, l.root, g, "", false)
	if err != nil {
		t.Fatal(err)
	}
	l.mgr.UseSavedWorkspaceGroup(true)
	res, err := l.mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	_, finish, err := l.mgr.BeginTurn(t.Context(), st.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	g.Folders[0].Path = second
	updated, err := workspace.SaveGuarded(home, l.root, g, saved.Revision, false)
	if err != nil {
		finish()
		t.Fatal(err)
	}
	if got := st.WorkspaceGroup().Folders[0].Path; !session.SameWorkspacePath(got, first) {
		finish()
		t.Fatalf("running turn changed group: %s", got)
	}
	finish()
	_, finish, err = l.mgr.BeginTurn(t.Context(), st.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	finish()
	if got := st.WorkspaceGroup().Folders[0].Path; !session.SameWorkspacePath(got, second) {
		t.Fatalf("next turn did not refresh: %s", got)
	}
	l.mgr.ForgetLiveSession(st.ID)
	if _, err := l.mgr.HandleSessionLoad(t.Context(), acp.SessionLoadParams{SessionID: st.ID, CWD: l.root}); err != nil {
		t.Fatal(err)
	}
	if got := l.mgr.SessionByID(st.ID).WorkspaceGroup().Folders[0].Path; !session.SameWorkspacePath(got, second) {
		t.Fatalf("refreshed group not persisted: %s", got)
	}
	g.Folders = nil
	if _, err := workspace.SaveGuarded(home, l.root, g, updated.Revision, false); err != nil {
		t.Fatal(err)
	}
	st = l.mgr.SessionByID(st.ID)
	_, finish, err = l.mgr.BeginTurn(t.Context(), st.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if got := st.WorkspaceGroup(); got.ID != saved.ID || len(got.Folders) != 0 || len(st.GetAdditionalDirectories()) != 0 {
		t.Fatalf("removing the final writable folder changed identity or retained access: %+v", got)
	}
}

func TestWorkspaceGroupRefreshFailsClosedWhenSavedFolderDisappears(t *testing.T) {
	l := newLifecycleManager(t)
	home := filepath.Join(l.root, "home")
	folder := filepath.Join(t.TempDir(), "folder")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	g := workspace.Group{Name: "project", Folders: []workspace.Folder{{Name: "extra", Path: folder, Access: "workspace"}}}
	if _, err := workspace.SaveGuarded(home, l.root, g, "", false); err != nil {
		t.Fatal(err)
	}
	l.mgr.UseSavedWorkspaceGroup(true)
	res, err := l.mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	_, finish, err := l.mgr.BeginTurn(t.Context(), st.ID, nil)
	if err == nil {
		finish()
		t.Fatal("turn accepted an invalid saved folder")
	}
	if got := st.WorkspaceGroup(); got.Name != "project" || len(got.Folders) != 1 {
		t.Fatalf("failed refresh replaced snapshot: %+v", got)
	}
}

func TestWorkspaceGroupLegacyChatFollowsRenameButNotReplacement(t *testing.T) {
	l := newLifecycleManager(t)
	home := filepath.Join(l.root, "home")
	g := workspace.Group{Name: "old", Folders: []workspace.Folder{{Name: "extra", Path: t.TempDir(), Access: "workspace"}}}
	if err := workspace.Save(home, l.root, g); err != nil {
		t.Fatal(err)
	}
	l.mgr.UseSavedWorkspaceGroup(true)
	res, err := l.mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: l.root})
	if err != nil {
		t.Fatal(err)
	}
	st := l.mgr.SessionByID(res.SessionID)
	current, err := workspace.LoadForEdit(home, l.root)
	if err != nil {
		t.Fatal(err)
	}
	g.Name = "renamed"
	g.Folders[0].Access = "read_only"
	saved, err := workspace.SaveGuarded(home, l.root, g, current.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		_, done, err := l.mgr.BeginTurn(t.Context(), st.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		if got := st.WorkspaceGroup(); got.ID != current.ID || got.Name != "renamed" || !st.ReadOnlyWorkspaceGroup() {
			t.Fatalf("unexpected project: %+v", got)
		}
	}
	check()
	g.Name = "other"
	g.Folders[0].Access = "workspace"
	if _, err := workspace.SaveGuarded(home, l.root, g, saved.Revision, true); err != nil {
		t.Fatal(err)
	}
	check()
	if err := workspace.Delete(home, l.root); err != nil {
		t.Fatal(err)
	}
	check()
}
