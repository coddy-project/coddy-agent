package session

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceGroupHistorySnapshots(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "primary")
	fixtures := []struct {
		id           string
		group        any
		archived     bool
		name, idWant string
	}{
		{"sess_archived", map[string]any{"name": "Old name", "id": "frozen-id", "folders": []any{map[string]any{"path": "/extra"}}}, true, "Old name", "frozen-id"},
		{"sess_unnamed", map[string]any{"folders": []any{map[string]any{"path": "/extra"}}}, false, "primary", workspace.Identity(cwd, "primary")},
		{"sess_empty", map[string]any{"name": "not a group"}, false, "", ""},
		{"sess_catalog", map[string]any{"name": "Catalog", "id": "cat"}, false, "Catalog", "cat"},
		{"sess_site", map[string]any{"name": "Site", "id": "site", "folders": []any{}}, false, "Site", "site"},
		{"sess_plain", nil, false, "", ""},
	}
	for _, f := range fixtures {
		meta := map[string]any{"version": 1, "id": f.id, "cwd": cwd, "archived": f.archived, "pinned": true, "workspaceGroup": f.group}
		writeBundle(t, filepath.Join(root, f.id), meta, 1)
	}
	rows, err := (&FileStore{Root: root}).ListSnapshotsWith(ListOptions{Archived: ArchiveAll, IncludeEmpty: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(fixtures) {
		t.Fatalf("rows: %+v", rows)
	}
	for _, f := range fixtures {
		found := false
		for _, row := range rows {
			if row.SessionID == f.id {
				found = true
				if row.WorkspaceGroupName != f.name || row.WorkspaceGroupID != f.idWant {
					t.Errorf("%s: name=%q id=%q", f.id, row.WorkspaceGroupName, row.WorkspaceGroupID)
				}
				break
			}
		}
		if !found {
			t.Errorf("missing %s", f.id)
		}
	}
}

func TestWorkspaceGroupNameFrozenAcrossWorktreeSwitch(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "primary")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
	other := filepath.Join(root, "different-name")
	git("worktree", "add", "-b", "test-branch", other)
	extra := t.TempDir()
	for _, saved := range []bool{false, true} {
		t.Run(map[bool]string{false: "apply", true: "saved"}[saved], func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Paths.Home = t.TempDir()
			store := &FileStore{Root: t.TempDir()}
			mgr := NewManager(cfg, nil, nil, slog.New(slog.DiscardHandler), repo, store)
			group := workspace.Group{Folders: []workspace.Folder{{Name: "extra", Path: extra, Access: "workspace"}}}
			if saved {
				if err := workspace.Save(cfg.Paths.Home, repo, group); err != nil {
					t.Fatal(err)
				}
				mgr.UseSavedWorkspaceGroup(true)
			}
			res, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: repo})
			if err != nil {
				t.Fatal(err)
			}
			st := mgr.SessionByID(res.SessionID)
			if !saved {
				if err := mgr.ApplyWorkspaceGroup(t.Context(), st, group); err != nil {
					t.Fatal(err)
				}
			}
			wantID := workspace.Identity(repo, "primary")
			if err := mgr.SetSessionWorkspace(t.Context(), st, other); err != nil {
				t.Fatal(err)
			}
			if err := store.Save(st); err != nil {
				t.Fatal(err)
			}
			rows, err := store.ListSnapshotsWith(ListOptions{Archived: ArchiveAll, IncludeEmpty: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].WorkspaceGroupName != "primary" || rows[0].WorkspaceGroupID != wantID {
				t.Fatalf("history: %+v", rows)
			}
			mgr.ForgetLiveSession(st.ID)
			if _, err := mgr.HandleSessionLoad(t.Context(), acp.SessionLoadParams{SessionID: st.ID, CWD: other}); err != nil {
				t.Fatal(err)
			}
			got := mgr.SessionByID(st.ID).WorkspaceGroup()
			if got.Name != "primary" || got.ID != wantID {
				t.Fatalf("loaded group: %+v", got)
			}
		})
	}
}
