package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestProjectCopyArchivedChatBlocksDeletion(t *testing.T) {
	m := archiveManager(t)
	parent := filepath.Join(CanonicalWorkspacePath(m.Cfg().Paths.Home), projectCopies, rand.Text())
	main, extra := filepath.Join(parent, "main"), filepath.Join(parent, "folder-1")
	for _, p := range []string{main, extra} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	g := archiveProject(t, m, main, workspace.Folder{Name: "extra", Path: extra, Access: "read_only"})
	if err := markProjectCopy(parent, g); err != nil {
		t.Fatal(err)
	}
	p, err := m.PreviewProjectCopy(context.Background(), g.ID)
	if err != nil || p.Chats != 0 {
		t.Fatalf("empty copy: %+v %v", p, err)
	}
	projectChat(t, m, extra, nil, true, "archived")
	p, err = m.PreviewProjectCopy(context.Background(), g.ID)
	if err != nil || p.Chats != 1 {
		t.Fatalf("referenced copy: %+v %v", p, err)
	}
	projectChat(t, m, main, nil, false, "live history")
	first, err := m.PreviewProjectCopy(context.Background(), g.ID)
	if err != nil || first.Chats != 2 {
		t.Fatalf("initial revision: %+v %v", first, err)
	}
	for range 24 {
		next, err := m.PreviewProjectCopy(context.Background(), g.ID)
		if err != nil || next.Revision != first.Revision {
			t.Fatalf("unstable revision: %+v %v", next, err)
		}
	}
}

func TestProjectCopyRejectsReplacedFolder(t *testing.T) {
	m := archiveManager(t)
	parent := filepath.Join(CanonicalWorkspacePath(m.Cfg().Paths.Home), projectCopies, rand.Text())
	main := filepath.Join(parent, "main")
	if err := os.MkdirAll(main, 0700); err != nil {
		t.Fatal(err)
	}
	g := archiveProject(t, m, main)
	if err := markProjectCopy(parent, g); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(main); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PreviewProjectCopy(context.Background(), g.ID); !errors.Is(err, ErrProjectCopyUnmanaged) {
		t.Fatalf("root file accepted: %v", err)
	}
}

func TestProjectCopyForgetPreservesFilesAndChat(t *testing.T) {
	m := archiveManager(t)
	home := m.Cfg().Paths.Home
	parent := filepath.Join(CanonicalWorkspacePath(home), projectCopies, rand.Text())
	main := filepath.Join(parent, "main")
	if err := os.MkdirAll(main, 0700); err != nil {
		t.Fatal(err)
	}
	g := archiveProject(t, m, main)
	if err := markProjectCopy(parent, g); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(main, "note.txt")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	id := projectChat(t, m, main, &g, true, "keep this chat")
	ctx := context.Background()
	if err := m.ForgetProjectCopy(ctx, g.ID, "stale"); err == nil {
		t.Fatal("stale revision succeeded")
	}
	p, err := m.PreviewProjectCopy(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(parent, projectCopyOwner)); err != nil {
		t.Fatal(err)
	}
	if err := m.ForgetProjectCopy(ctx, g.ID, p.Revision); !errors.Is(err, ErrProjectCopyUnmanaged) {
		t.Fatalf("missing owner accepted: %v", err)
	}
	if _, _, err := workspace.LookupProject(home, g.ID, ""); err != nil {
		t.Fatalf("entry removed without ownership: %v", err)
	}
	if err := markProjectCopy(parent, g); err != nil {
		t.Fatal(err)
	}
	if err := m.ForgetProjectCopy(ctx, g.ID, p.Revision); err != nil {
		t.Fatal(err)
	}
	if _, _, err := workspace.LookupProject(home, g.ID, ""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("entry still present: %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatalf("file changed: %q %v", data, err)
	}
	if meta, err := warmReadMeta(ctx, m.store.SessionPath(id)); err != nil || meta.ID != id {
		t.Fatalf("chat changed: %+v %v", meta, err)
	}
	if _, err := os.Stat(filepath.Join(parent, projectCopyOwner)); err != nil {
		t.Fatal(err)
	}
}

func projectCopyFixture(t testing.TB) (*Manager, string, workspace.Group) {
	t.Helper()
	m := archiveManager(t)
	main := filepath.Join(CanonicalWorkspacePath(m.Cfg().Paths.Home), projectCopies, rand.Text(), "main")
	if err := os.MkdirAll(main, 0700); err != nil {
		t.Fatal(err)
	}
	g := archiveProject(t, m, main)
	if err := markProjectCopy(filepath.Dir(main), g); err != nil {
		t.Fatal(err)
	}
	return m, main, g
}

func TestProjectCopyCountsKnownReferences(t *testing.T) {
	m, main, g := projectCopyFixture(t)
	legacy, err := workspace.SaveGuarded(m.Cfg().Paths.Home, t.TempDir(), workspace.Group{Name: "legacy"}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.Cfg().Paths.Home, "workspace-groups")
	records, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	changed := false
	for _, p := range records {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var record map[string]any
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		if record["id"] != legacy.ID {
			continue
		}
		delete(record, "_primaryPath")
		delete(record, "id")
		delete(record, "revision")
		data, err = json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		changed = true
	}
	if !changed {
		t.Fatal("legacy fixture not found")
	}
	projectChat(t, m, "", nil, true, "unknown path")
	projectChat(t, m, "relative", nil, true, "unknown path")
	projectChat(t, m, main, nil, true, "known path")
	archiveProject(t, m, t.TempDir(), workspace.Folder{Name: "shared", Path: main, Access: "read_only"})
	p, err := m.PreviewProjectCopy(context.Background(), g.ID)
	if err != nil || p.Shared != 1 || p.Chats != 1 {
		t.Fatalf("preview: %+v %v", p, err)
	}
}

func TestProjectCopyPreviewCancelled(t *testing.T) {
	m, _, _ := projectCopyFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.PreviewProjectCopy(ctx, "missing"); !errors.Is(err, context.Canceled) {
		t.Fatalf("preview did not honor cancellation: %v", err)
	}
}

func BenchmarkProjectCopyPreview80(b *testing.B) {
	m, _, g := projectCopyFixture(b)
	base := b.TempDir()
	for i := range 79 {
		path := filepath.Join(base, fmt.Sprint(i))
		if err := os.Mkdir(path, 0700); err != nil {
			b.Fatal(err)
		}
		archiveProject(b, m, path)
	}
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := m.PreviewProjectCopy(ctx, g.ID); err != nil {
			b.Fatal(err)
		}
	}
}
