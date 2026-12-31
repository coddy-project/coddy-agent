package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestArchiveDestinationSavedNameBeforeFolder(t *testing.T) {
	home := t.TempDir()
	base := t.TempDir()
	project := t.TempDir()
	local := filepath.Join(base, "Orbit")
	if err := os.Mkdir(local, 0700); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Save(home, project, workspace.Group{Name: "Orbit"}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	m.cfgAt.Store(&config.Config{Paths: config.Paths{Home: home}})
	got, err := m.ArchiveImportDestination(context.Background(), base, "Orbit")
	if err != nil {
		t.Fatal(err)
	}
	if !SameWorkspacePath(got.CWD, project) || got.Group == nil {
		t.Fatalf("saved project: %+v", got)
	}
	got, err = m.ArchiveImportDestination(context.Background(), base, "./Orbit")
	if err != nil {
		t.Fatal(err)
	}
	if got.CWD != local || got.Group != nil {
		t.Fatalf("explicit folder: %+v", got)
	}
	other := t.TempDir()
	if err := workspace.Save(home, other, workspace.Group{Name: "Orbit"}); err != nil {
		t.Fatal(err)
	}
	_, err = m.ArchiveImportDestination(context.Background(), base, "Orbit")
	if err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Fatalf("duplicate error: %v", err)
	}
}

func TestArchiveDestinationLegacyAndMissing(t *testing.T) {
	home, base := t.TempDir(), t.TempDir()
	cwd := filepath.Join(base, "legacy")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	// An old definition has no private path hint.
	if err := workspace.Save(home, cwd, workspace.Group{Name: "legacy"}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "workspace-groups"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		p := filepath.Join(home, "workspace-groups", e.Name())
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal(data, &obj); err != nil {
			t.Fatal(err)
		}
		delete(obj, "_primaryPath")
		data, err = json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := &Manager{}
	m.cfgAt.Store(&config.Config{Paths: config.Paths{Home: home}})
	got, err := m.ArchiveImportDestination(context.Background(), base, "legacy")
	if err != nil || got.CWD != cwd || got.Group == nil {
		t.Fatalf("legacy = %+v, %v", got, err)
	}
	if _, err := m.ArchiveImportDestination(context.Background(), base, "missing"); err == nil {
		t.Fatal("missing destination accepted")
	}
	if _, err := m.RestoreSessionArchive(context.Background(), "invalid/session", "", strings.NewReader("")); err == nil {
		t.Fatal("empty destination accepted")
	}
}

func TestRestoreArchiveUsesLiveRootCWD(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	sourceID, _ := archiveSeed(t, src)
	var data bytes.Buffer
	if _, err := src.ExportSessionArchive(t.Context(), sourceID, &data); err != nil {
		t.Fatal(err)
	}
	rootID, _ := archiveSeed(t, dst)
	live := t.TempDir()
	target := filepath.Join(live, "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	dst.registerSession(rootID, &State{ID: rootID, CWD: live})
	result, err := dst.RestoreSessionArchive(t.Context(), rootID, "./target", bytes.NewReader(data.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if result.CWD != target || result.ID == rootID || result.ID == sourceID {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, err := dst.RestoreSessionArchive(t.Context(), "not_found", "./target", bytes.NewReader(data.Bytes())); err == nil {
		t.Fatal("unknown root accepted")
	}
}

func TestArchiveDestinationMissingBase(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing")
	if err := workspace.Save(home, project, workspace.Group{Name: "Orbit"}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	m.cfgAt.Store(&config.Config{Paths: config.Paths{Home: home}})
	got, err := m.ArchiveImportDestination(t.Context(), missing, "Orbit")
	if err != nil || !SameWorkspacePath(got.CWD, project) || got.Group == nil {
		t.Fatalf("saved project: %+v, %v", got, err)
	}
	got, err = m.ArchiveImportDestination(t.Context(), missing, project)
	if err != nil || got.CWD != project || got.Group != nil {
		t.Fatalf("absolute path: %+v, %v", got, err)
	}
	if got, err = m.ArchiveImportDestination(t.Context(), "", "Orbit"); err != nil || !SameWorkspacePath(got.CWD, project) {
		t.Fatalf("saved project with empty base: %+v, %v", got, err)
	}
	if got, err = m.ArchiveImportDestination(t.Context(), "", project); err != nil || got.CWD != project {
		t.Fatalf("absolute project with empty base: %+v, %v", got, err)
	}
	if _, err = m.ArchiveImportDestination(t.Context(), missing, "./missing"); err == nil {
		t.Fatal("missing relative folder accepted")
	}
	if _, err = m.ArchiveImportDestination(t.Context(), missing, ""); err == nil {
		t.Fatal("missing base accepted")
	}
}

func TestRestoreArchiveRejectsNonRootAndMissingStore(t *testing.T) {
	ctx := context.Background()
	m := archiveManager(t)
	project := t.TempDir()
	for _, id := range []string{"unknown", "sched_unknown"} {
		if _, err := m.RestoreSessionArchive(ctx, id, project, strings.NewReader("")); err == nil {
			t.Fatalf("unknown %q accepted", id)
		}
	}
	id, dir := archiveSeed(t, m)
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	meta["subagentRun"] = true
	data, err = json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RestoreSessionArchive(ctx, id, project, strings.NewReader("")); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("child error: %v", err)
	}
	m.store = nil
	if _, err := m.RestoreSessionArchive(ctx, "sched_unknown", project, strings.NewReader("")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nil store error: %v", err)
	}
}
