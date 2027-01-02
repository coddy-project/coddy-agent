package session

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestProjectArchiveUnpagedAndNarrowSnapshot(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	main, shared, docs := t.TempDir(), t.TempDir(), t.TempDir()
	g := archiveProject(t, src, main, workspace.Folder{Name: "shared", Path: shared, Access: "workspace"}, workspace.Folder{Name: "docs", Path: docs, Access: "instructions"})
	archivePut(t, docs, "AGENTS.md", []byte("instructions"))
	archivePut(t, docs, "private.bin", []byte("do not disclose"))
	old := g
	old.Folders = []workspace.Folder{{Name: "old shared", Path: g.Folders[0].Path, Access: "read_only"}, {Name: "removed", Path: t.TempDir(), Access: "workspace"}}
	for i := range 105 {
		projectChat(t, src, main, &old, i%2 == 0, "saved")
	}
	wire, info := projectZip(t, src, g.ID, ProjectExportOptions{})
	if info.Chats != 105 || info.Archived != 53 || len(info.Warnings) == 0 {
		t.Fatalf("incomplete inventory: %+v", info)
	}
	got, err := dst.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{})
	if err != nil || len(got.SessionIDs) != 105 {
		t.Fatalf("restore: %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(got.Group.Folders[1].Path, "private.bin")); !os.IsNotExist(err) {
		t.Fatal("instructions access leaked files")
	}
	meta, err := dst.store.ReadMeta(got.SessionIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	group := meta.WorkspaceGroup
	if group == nil || group.Revision != got.Group.Revision || len(group.Folders) != 1 || group.Folders[0].Access != "read_only" || group.Folders[0].Name != "old shared" || group.Folders[0].Path != got.Group.Folders[0].Path {
		t.Fatalf("widened or stale snapshot: %+v", group)
	}
}

func TestProjectArchiveUntrustedAndBusyRoots(t *testing.T) {
	m := archiveManager(t)
	p := t.TempDir()
	g := archiveProject(t, m, p)
	id := projectChat(t, m, p, &g, false, "text")
	archivePut(t, m.store.SessionPath(id), "background/bg_1/meta.json", []byte(`{"id":"bg_1","status":"running"}`))
	info, err := m.ExportProjectArchive(t.Context(), g.ID, ProjectExportOptions{}, nil)
	if err != nil || !strings.Contains(strings.Join(info.Blocked, ""), id) {
		t.Fatalf("missing busy chat: %+v %v", info, err)
	}
	secret := filepath.Join(t.TempDir(), ".ssh")
	archivePut(t, secret, "personal", []byte("secret"))
	g = archiveProject(t, m, secret)
	info, err = m.ExportProjectArchive(t.Context(), g.ID, ProjectExportOptions{Source: true}, nil)
	if err == nil && len(info.Blocked) == 0 {
		t.Fatal("selected private directory treated as a source root")
	}
}

func TestProjectArchiveHashAndRollback(t *testing.T) {
	m := archiveManager(t)
	primary := t.TempDir()
	g := archiveProject(t, m, primary)
	archivePut(t, primary, "main.txt", []byte("before"))
	projectChat(t, m, primary, &g, false, "transcript")
	wire, _ := projectZip(t, m, g.ID, ProjectExportOptions{})
	z, err := zip.NewReader(bytes.NewReader(wire), int64(len(wire)))
	if err != nil {
		t.Fatal(err)
	}
	var tampered bytes.Buffer
	w := zip.NewWriter(&tampered)
	for _, file := range z.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if string(data) == "before" {
			data = []byte("after!")
		}
		entry, err := w.Create(file.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	dst := archiveManager(t)
	if _, err := dst.ImportProjectArchive(t.Context(), &tampered, ProjectImportOptions{}); !errors.Is(err, ErrArchiveInvalid) {
		t.Fatalf("tamper accepted: %v", err)
	}
	assertNoProjects(t, dst)
	if entries, err := os.ReadDir(filepath.Join(dst.Cfg().Paths.Home, projectCopies)); err != nil || len(entries) != 0 {
		t.Fatalf("partial sources %+v %v", entries, err)
	}
}

func TestProjectArchiveSourceManifest(t *testing.T) {
	m := archiveManager(t)
	p := t.TempDir()
	g := archiveProject(t, m, p)
	archivePut(t, p, "manifest.json", []byte(`{"name":"Web app","icons":[]}`))
	wire, _ := projectZip(t, m, g.ID, ProjectExportOptions{Source: true})
	copy, err := m.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{})
	if err != nil || copy.Kind != "source" {
		t.Fatalf("plain manifest: %+v %v", copy, err)
	}
	if _, err := os.Stat(filepath.Join(copy.CWD, "manifest.json")); err != nil {
		t.Fatal(err)
	}
}

func TestProjectArchiveSourceSymlink(t *testing.T) {
	m := archiveManager(t)
	p := t.TempDir()
	g := archiveProject(t, m, p)
	archivePut(t, p, "main.txt", []byte("text"))
	if err := os.Symlink(t.TempDir(), filepath.Join(p, "outside")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	wire, _ := projectZip(t, m, g.ID, ProjectExportOptions{Source: true})
	copy, err := m.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(copy.CWD, "outside")); !os.IsNotExist(err) {
		t.Fatal("link copied")
	}
}

func TestProjectArchiveEmptySourceSelection(t *testing.T) {
	m := archiveManager(t)
	root := t.TempDir()
	g := archiveProject(t, m, root)
	archivePut(t, root, ".env", []byte("excluded"))
	opts := ProjectExportOptions{Source: true, Dotfiles: true}
	info, err := m.ExportProjectArchive(t.Context(), g.ID, opts, nil)
	if err != nil || len(info.Blocked) == 0 || info.Review != "" || len(info.Sensitive) != 1 {
		t.Fatalf("empty source selection offered for download: %+v %v", info, err)
	}
	projectZip(t, m, g.ID, ProjectExportOptions{})
	if err := os.Mkdir(filepath.Join(root, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	wire, _ := projectZip(t, m, g.ID, opts)
	copy, err := m.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(copy.CWD, "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("empty directory not restored: %v", err)
	}
}

func TestProjectArchiveCredentialFiles(t *testing.T) {
	m := archiveManager(t)
	root := t.TempDir()
	g := archiveProject(t, m, root)
	archivePut(t, root, "main.txt", []byte("source"))
	for _, name := range []string{".yarnrc.yml", "sub/.gitcookies"} {
		archivePut(t, root, name, []byte("private-credential"))
	}
	for _, source := range []bool{false, true} {
		wire, info := projectZip(t, m, g.ID, ProjectExportOptions{Source: source, Dotfiles: source})
		if len(info.Sensitive) != 2 || info.Files != 1 {
			t.Errorf("source=%v: hidden credentials not excluded: %+v", source, info)
		}
		z, err := zip.NewReader(bytes.NewReader(wire), int64(len(wire)))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range z.File {
			r, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(r)
			_ = r.Close()
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("private-credential")) {
				t.Errorf("source=%v: leaked credentials in %s", source, file.Name)
			}
		}
	}
}

func TestProjectArchiveHistoricalPathSpelling(t *testing.T) {
	root := t.TempDir()
	x := projectExport{}
	x.info.Roots = []ProjectArchiveRoot{{Path: t.TempDir()}, {Path: root}}
	g := x.portableGroup(workspace.Group{Folders: []workspace.Folder{{Name: "docs", Path: root + string(os.PathSeparator)}}})
	if len(g.Folders) != 1 || g.Folders[0].Path != "folder-1" {
		t.Fatalf("lost historical mapping: %+v", g)
	}
}

// Cancel at the first check after a staged chat moves into History, before
// the project definition is written. Earlier cancellation misses rollback.
type cancelOnPublishedChat struct {
	context.Context
	root   string
	cancel context.CancelFunc
}

func (c cancelOnPublishedChat) Err() error {
	if dirs, err := os.ReadDir(c.root); err == nil {
		for _, d := range dirs {
			if d.IsDir() && strings.HasPrefix(d.Name(), "sess_") {
				c.cancel()
				break
			}
		}
	}
	return c.Context.Err()
}

func TestProjectArchiveLateRollback(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	root := t.TempDir()
	g := archiveProject(t, src, root)
	archivePut(t, root, "app", []byte("contents"))
	projectChat(t, src, root, &g, false, "chat")
	wire, _ := projectZip(t, src, g.ID, ProjectExportOptions{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := dst.ImportProjectArchive(cancelOnPublishedChat{ctx, dst.store.Root, cancel}, bytes.NewReader(wire), ProjectImportOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("late cancellation: %v", err)
	}
	assertNoProjects(t, dst)
	if entries, err := os.ReadDir(filepath.Join(dst.Cfg().Paths.Home, projectCopies)); err != nil || len(entries) != 0 {
		t.Fatalf("restored source or marker left behind: %v %v", entries, err)
	}
}

func TestProjectArchiveGitSourceComment(t *testing.T) {
	var wire bytes.Buffer
	w := zip.NewWriter(&wire)
	if err := w.SetComment(strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	file, err := w.Create("src/main.go")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte("package main")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m := archiveManager(t)
	info, err := m.ImportProjectArchive(t.Context(), bytes.NewReader(wire.Bytes()), ProjectImportOptions{Preview: true})
	if err != nil || info.Kind != "source" || info.Files != 1 {
		t.Fatalf("git source archive: %+v %v", info, err)
	}
	for _, invalid := range [][]byte{wire.Bytes()[:wire.Len()-1], append(bytes.Clone(wire.Bytes()), 0)} {
		if _, err := m.ImportProjectArchive(t.Context(), bytes.NewReader(invalid), ProjectImportOptions{}); !errors.Is(err, ErrArchiveInvalid) {
			t.Fatalf("inconsistent ZIP comment accepted: %v", err)
		}
	}
}

func TestProjectArchiveDirectoryObservation(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "assets")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	cached, err := root.Lstat("assets")
	if err != nil {
		t.Fatal(err)
	}
	entry := fs.FileInfoToDirEntry(cached)
	// NTFS can return an older last-write time in a parent directory listing.
	when := cached.ModTime().Add(-time.Hour)
	if err := os.Chtimes(dir, when, when); err != nil {
		t.Fatal(err)
	}
	current, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := projectEntryInfo(root, "assets", entry); err != nil || !got.ModTime().Equal(current.ModTime()) {
		t.Errorf("stale directory observation: %v, want %v (%v)", got, current, err)
	}
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := projectEntryInfo(root, "assets", entry); !errors.Is(err, ErrProjectConflict) {
		t.Errorf("accepted a different directory: %v", err)
	}
}

func TestProjectArchiveFirstImportViaHomeAlias(t *testing.T) {
	parent := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	src, dst := archiveManager(t), archiveManager(t)
	g := archiveProject(t, src, t.TempDir())
	wire, _ := projectZip(t, src, g.ID, ProjectExportOptions{})
	cfg := *dst.Cfg()
	cfg.Paths.Home = filepath.Join(alias, "new-home")
	dst.ReplaceConfig(&cfg)
	got, err := dst.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{})
	copies := filepath.Join(parent, "new-home", projectCopies)
	if err != nil || !SameWorkspacePath(filepath.Dir(filepath.Dir(got.CWD)), copies) {
		t.Fatalf("first restore under aliased home: %q, %v", got.CWD, err)
	}

	// Only the configured home may have aliases, not its private copy directory.
	other := archiveManager(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(other.Cfg().Paths.Home, projectCopies)); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{}); !errors.Is(err, ErrArchiveDestination) {
		t.Fatalf("accepted linked copy directory: %v", err)
	}
}
