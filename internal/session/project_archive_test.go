package session

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func archiveProject(t testing.TB, m *Manager, primary string, extra ...workspace.Folder) workspace.Group {
	t.Helper()
	group, err := workspace.SaveGuarded(m.Cfg().Paths.Home, primary, workspace.Group{Name: "Orbit", Description: "Mission", Folders: extra}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	return group
}

func projectChat(t testing.TB, m *Manager, cwd string, g *workspace.Group, archived bool, text string) string {
	t.Helper()
	id := NewSessionID()
	dir, err := m.store.EnsureLayout(id)
	if err != nil {
		t.Fatal(err)
	}
	st := &State{ID: id, CWD: cwd, Mode: ModeAgent, SessionDir: dir}
	st.setGroupSnapshot(g)
	st.SetArchivedWithoutPersist(archived, "")
	st.SetPinnedWithoutPersist(!archived, "", 1)
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: text})
	if err := m.store.Save(st); err != nil {
		t.Fatal(err)
	}
	return id
}

func projectZip(t testing.TB, src *Manager, id string, opts ProjectExportOptions) ([]byte, ProjectArchiveInfo) {
	t.Helper()
	info, err := src.ExportProjectArchive(t.Context(), id, opts, nil)
	if err != nil || len(info.Blocked) != 0 || info.Review == "" {
		t.Fatalf("preview: %+v, %v", info, err)
	}
	opts.Review = info.Review
	var out bytes.Buffer
	if _, err := src.ExportProjectArchive(t.Context(), id, opts, &out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), info
}

func TestProjectArchiveRoundTrip(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	primary, dep := t.TempDir(), t.TempDir()
	group := archiveProject(t, src, primary, workspace.Folder{Name: "shared", Path: dep, Access: "read_only", DependsOn: []string{"main"}})
	data := []byte{0, 255, 1, 7, 9, 13, 0, 100}
	archivePut(t, primary, "canvas/board.canvas", []byte(`{"nodes":[]}`))
	archivePut(t, primary, ".gitignore", []byte("log"))
	archivePut(t, primary, "untracked.bin", data)
	archivePut(t, dep, "sub/copy.bin", data)
	if err := os.Mkdir(filepath.Join(primary, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".git/config", "keys/agent.pem", ".env.local", ".ssh/id_rsa", ".coddy/mcp.json"} {
		archivePut(t, primary, p, []byte("host-secret"))
	}
	id := projectChat(t, src, primary, &group, true, "keep this transcript")
	archivePut(t, src.store.SessionPath(id), "assets/picture.bin", data)
	projectChat(t, src, primary, &group, false, "second")
	other := group
	other.ID = "another-project"
	projectChat(t, src, primary, &other, false, "do-not-transfer")
	projectChat(t, src, primary, nil, false, "do-not-transfer")
	wire, info := projectZip(t, src, group.ID, ProjectExportOptions{})
	if info.Chats != 2 || info.Archived != 1 || len(info.Roots) != 2 || len(info.Sensitive) == 0 || len(info.Excluded) == 0 {
		t.Fatalf("preview: %+v", info)
	}
	z, err := zip.NewReader(bytes.NewReader(wire), int64(len(wire)))
	if err != nil {
		t.Fatal(err)
	}
	copies := 0
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(b, data) {
			copies++
		}
		if bytes.Contains(b, []byte("host-secret")) || bytes.Contains(b, []byte("do-not-transfer")) {
			t.Fatalf("unexpected payload %s", f.Name)
		}
	}
	if copies != 1 {
		t.Fatalf("identical payload stored %d times", copies)
	}
	for _, root := range []string{primary, dep, src.Cfg().Paths.Home} {
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
	}
	preview, err := dst.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{Preview: true})
	if err != nil || preview.Kind != "project" || preview.Chats != 2 || preview.RequiredBytes < preview.Bytes {
		t.Fatalf("preview %+v, %v", preview, err)
	}
	assertNoProjects(t, dst)
	got, err := dst.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{})
	if err != nil || got.ID == group.ID || len(got.SessionIDs) != 2 {
		t.Fatalf("import %+v, %v", got, err)
	}
	saved, err := workspace.LoadForEdit(dst.Cfg().Paths.Home, got.CWD)
	if err != nil || saved.ID != got.ID || saved.Description != "Mission" || len(saved.Folders) != 1 || saved.Folders[0].Access != "read_only" || !slices.Equal(saved.Folders[0].DependsOn, []string{"main"}) {
		t.Fatalf("restored %+v, %v", saved, err)
	}
	if fi, err := os.Stat(filepath.Join(got.CWD, "empty")); err != nil || !fi.IsDir() {
		t.Fatal("empty folder lost")
	}
	for _, pair := range [][2]string{{got.CWD, "untracked.bin"}, {saved.Folders[0].Path, "sub/copy.bin"}, {got.CWD, ".gitignore"}, {got.CWD, "canvas/board.canvas"}} {
		b, err := os.ReadFile(filepath.Join(pair[0], pair[1]))
		if err != nil || strings.HasSuffix(pair[1], ".bin") && !bytes.Equal(b, data) {
			t.Fatalf("%v: %v", pair, err)
		}
	}
	var archived, pinned bool
	for _, newID := range got.SessionIDs {
		meta, err := dst.store.ReadMeta(newID)
		if err != nil || newID == id || meta.WorkspaceGroup == nil || meta.WorkspaceGroup.ID != got.ID || !SameWorkspacePath(got.CWD, meta.CWD) {
			t.Fatalf("chat: %+v, %v", meta, err)
		}
		if meta.Archived {
			archived = true
			b, err := os.ReadFile(filepath.Join(dst.store.SessionPath(newID), "assets", "picture.bin"))
			if err != nil || !bytes.Equal(b, data) {
				t.Fatalf("attachment: %v", err)
			}
		}
		pinned = pinned || meta.Pinned
	}
	if !archived || !pinned {
		t.Fatal("archive or pin lost")
	}
	if _, err = dst.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{}); !errors.Is(err, ErrProjectConflict) {
		t.Fatalf("silent name conflict: %v", err)
	}
	again, err := dst.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{Name: "Return"})
	if err != nil || again.ID == got.ID || SameWorkspacePath(again.CWD, got.CWD) {
		t.Fatalf("duplicate: %+v, %v", again, err)
	}
	projectZip(t, dst, got.ID, ProjectExportOptions{})
}

func assertNoProjects(t *testing.T, m *Manager) {
	t.Helper()
	groups, err := workspace.ListGroups(m.Cfg().Paths.Home)
	if err != nil || len(groups) != 0 {
		t.Fatalf("projects: %+v, %v", groups, err)
	}
	if rows, err := m.store.ListSnapshots("", false); err != nil && !os.IsNotExist(err) || len(rows) != 0 {
		t.Fatalf("partial History: %+v, %v", rows, err)
	}
}

func TestProjectArchiveSourceOnly(t *testing.T) {
	m := archiveManager(t)
	primary := t.TempDir()
	g := archiveProject(t, m, primary)
	archivePut(t, primary, "README.md", []byte("text"))
	archivePut(t, primary, ".gitignore", []byte("build"))
	archivePut(t, primary, ".env", []byte("secret"))
	projectChat(t, m, primary, &g, false, "private conversation")
	for _, dots := range []bool{false, true} {
		wire, info := projectZip(t, m, g.ID, ProjectExportOptions{Source: true, Dotfiles: dots})
		z, err := zip.NewReader(bytes.NewReader(wire), int64(len(wire)))
		if err != nil || info.Chats != 0 || info.Kind != "source" {
			t.Fatalf("source preview %+v, %v", info, err)
		}
		var names []string
		for _, f := range z.File {
			names = append(names, f.Name)
		}
		if !slices.Contains(names, "README.md") || slices.Contains(names, ".gitignore") != dots || len(names) != map[bool]int{true: 2, false: 1}[dots] {
			t.Fatalf("source payload: %v", names)
		}
		dst := archiveManager(t)
		got, err := dst.ImportProjectArchive(t.Context(), bytes.NewReader(wire), ProjectImportOptions{Name: "Source"})
		if err != nil || got.Kind != "source" || got.Chats != 0 || got.ID == "" {
			t.Fatalf("plain ZIP: %+v, %v", got, err)
		}
	}
}

func TestProjectArchiveReviewAndCancellation(t *testing.T) {
	m := archiveManager(t)
	p := t.TempDir()
	g := archiveProject(t, m, p)
	info, err := m.ExportProjectArchive(t.Context(), g.ID, ProjectExportOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	archivePut(t, p, "new.txt", []byte("new"))
	if _, err := m.ExportProjectArchive(t.Context(), g.ID, ProjectExportOptions{Review: info.Review}, io.Discard); !errors.Is(err, ErrProjectConflict) {
		t.Fatalf("stale review: %v", err)
	}
	if _, err := m.ExportProjectArchive(t.Context(), g.ID, ProjectExportOptions{Path: t.TempDir()}, nil); err == nil {
		t.Fatal("incorrect path accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.ImportProjectArchive(ctx, strings.NewReader("x"), ProjectImportOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	dst := archiveManager(t)
	if _, err := dst.ImportProjectArchive(t.Context(), failedArchiveReader{}, ProjectImportOptions{}); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("storage: %v", err)
	}
	assertNoProjects(t, dst)
}

func TestProjectArchiveRejectsMalformed(t *testing.T) {
	for _, names := range [][]string{{"../outside"}, {"a/../../etc"}, {"a\\b"}, {"C:/x"}, {"folder/A", "folder/a"}, {"Test/a", "test/b"}, {"é/a", "e\u0301/b"}, {"x", "x/y"}, {"x/", "x"}, {"manifest.json", "session/messages.json"}, {"session/session.json", "session/messages.json"}, {"link"}} {
		t.Run(strings.Join(names, "-"), func(t *testing.T) {
			var out bytes.Buffer
			w := zip.NewWriter(&out)
			for _, name := range names {
				h := &zip.FileHeader{Name: name}
				if name == "link" {
					h.SetMode(os.ModeSymlink | 0777)
				}
				f, err := w.CreateHeader(h)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasSuffix(name, "/") {
					if _, err = f.Write([]byte("invalid")); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			m := archiveManager(t)
			if _, err := m.ImportProjectArchive(t.Context(), &out, ProjectImportOptions{}); !errors.Is(err, ErrArchiveInvalid) {
				t.Fatalf("accepted %q: %v", names, err)
			}
			assertNoProjects(t, m)
		})
	}
}

func TestProjectArchiveDetectsSession(t *testing.T) {
	m := archiveManager(t)
	id, _ := archiveSeed(t, m)
	var b bytes.Buffer
	if _, err := m.ExportSessionArchive(t.Context(), id, &b); err != nil {
		t.Fatal(err)
	}
	dst := archiveManager(t)
	info, err := dst.ImportProjectArchive(t.Context(), bytes.NewReader(b.Bytes()), ProjectImportOptions{Preview: true})
	if err != nil || info.Kind != "session" {
		t.Fatalf("session detection: %+v %v", info, err)
	}
	if _, err := dst.ImportProjectArchive(t.Context(), &b, ProjectImportOptions{}); !errors.Is(err, ErrArchiveInvalid) {
		t.Fatalf("unpacked a session: %v", err)
	}
	assertNoProjects(t, dst)
}

func TestProjectArchiveManifestRequired(t *testing.T) {
	m := archiveManager(t)
	for _, version := range []int{1, 2} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, err := z.Create("manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"format": "coddy.project", "version": version}); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := m.ImportProjectArchive(t.Context(), &b, ProjectImportOptions{}); !errors.Is(err, ErrArchiveInvalid) {
			t.Fatalf("invalid manifest v%d: %v", version, err)
		}
	}
	assertNoProjects(t, m)
}
