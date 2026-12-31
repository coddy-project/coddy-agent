package session

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func archivePut(t testing.TB, dir, name string, data []byte) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPortableArchiveIndependent(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	id, dir := archiveSeed(t, src)
	bin := []byte{0, 255, 42, 11}
	for _, name := range []string{"assets/report.bin", "assets/peer-files/peer.bin", "todos/archive/plan_1.md", "plans/api.plan.md", "tool_calls/req_1/result.md"} {
		archivePut(t, dir, name, bin)
	}
	for _, name := range []string{"pending_permission.json", "permission_grants.json", "config-staging.json", "unrecognized.file"} {
		archivePut(t, dir, name, []byte("do-not-export"))
	}
	var out bytes.Buffer
	info, err := src.ExportSessionArchive(t.Context(), id, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(info.Excluded, "unrecognized.file") || info.Files < 7 || info.Bytes <= 0 {
		t.Fatalf("unexpected inventory: %+v", info)
	}
	if preview, err := src.ExportSessionArchive(t.Context(), id, nil); err != nil || preview.Bytes != info.Bytes || preview.Files != info.Files {
		t.Fatalf("export preview: %+v, %v; want %+v", preview, err, info)
	}
	if err := os.RemoveAll(src.store.Root); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	dest := ArchiveDestination{CWD: cwd, Preview: true}
	preview, err := dst.ImportSessionArchive(t.Context(), bytes.NewReader(out.Bytes()), dest)
	if err != nil || preview.Files != info.Files || preview.ID != id {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	assertArchiveEmpty(t, dst)
	dest.Preview = false
	var previous string
	for range 2 {
		got, err := dst.ImportSessionArchive(t.Context(), bytes.NewReader(out.Bytes()), dest)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID == id || got.ID == previous {
			t.Fatalf("reused id %s", got.ID)
		}
		previous = got.ID
		fresh := &FileStore{Root: dst.store.Root}
		snap, err := fresh.ReadSnapshot(got.ID)
		if err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(AssetThumbnailsPath(snap.Dir)); err != nil || !fi.IsDir() {
			t.Errorf("no thumbnail directory: %v", err)
		}
		if fi, err := os.Stat(filepath.Join(snap.Dir, "assets", "report.bin")); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm()&0222 != 0 {
			t.Errorf("asset is not read-only: %v, %v", fi, err)
		}
		if snap.Meta.CWD != cwd || snap.Meta.ID != got.ID || len(snap.Messages) != 1 {
			t.Fatalf("wrong chat: %+v", snap)
		}
		for _, name := range []string{"assets/report.bin", "assets/peer-files/peer.bin", "todos/archive/plan_1.md", "plans/api.plan.md", "tool_calls/req_1/result.md"} {
			if data, err := os.ReadFile(filepath.Join(snap.Dir, name)); err != nil || !bytes.Equal(data, bin) {
				t.Fatalf("%s: %x %v", name, data, err)
			}
		}
		for _, name := range []string{"pending_permission.json", "permission_grants.json", "config-staging.json", "unrecognized.file"} {
			if _, err := os.Stat(filepath.Join(snap.Dir, name)); !os.IsNotExist(err) {
				t.Fatalf("unexpected %s: %v", name, err)
			}
		}
		if b, err := os.ReadFile(filepath.Join(snap.Dir, searchSidecar)); err != nil || !bytes.Contains(b, []byte("lunar notebook")) {
			t.Fatalf("search not rebuilt: %q, %v", b, err)
		}
	}
}

func assertArchiveEmpty(t *testing.T, m *Manager) {
	t.Helper()
	files, err := os.ReadDir(m.store.Root)
	if (err != nil && !os.IsNotExist(err)) || len(files) != 0 {
		t.Fatalf("partial import: %v, %v", files, err)
	}
}

func TestPortableArchiveBusyAndLinks(t *testing.T) {
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	child := NewSessionID()
	sub, err := m.store.EnsureChildLayout(id, child)
	if err != nil {
		t.Fatal(err)
	}
	for _, lock := range []func() (func(), error){func() (func(), error) { return m.acquireDeleteTurnLock(child, sub) }, func() (func(), error) { return m.store.lockSessionBundle(dir) }} {
		release, err := lock()
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.ExportSessionArchive(t.Context(), id, io.Discard)
		release()
		if !errors.Is(err, ErrSessionTurnBusy) {
			t.Fatalf("busy export: %v", err)
		}
	}
	archivePut(t, sub, "background/bg_1/meta.json", []byte(`{"id":"bg_1","status":"running"}`))
	if _, err := m.ExportSessionArchive(t.Context(), id, nil); !errors.Is(err, ErrSessionTurnBusy) {
		t.Fatalf("active background: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(dir, ChildSessionsDirName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "assets", "escape")); err != nil {
		t.Skip(err)
	}
	if _, err := m.ExportSessionArchive(t.Context(), id, io.Discard); !errors.Is(err, ErrArchiveInvalid) {
		t.Fatalf("link export: %v", err)
	}
}

func TestPortableArchiveNormalizesTags(t *testing.T) {
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	raw := []string{"#Release", "release", strings.Repeat("я", 48), "a", "b", "c", "d", "e", "f", "g"}
	want := NormalizeTags(raw)
	meta, err := json.Marshal(SessionMeta{ID: id, Version: 1, Mode: string(ModeAgent), Tags: raw})
	if err != nil {
		t.Fatal(err)
	}
	archivePut(t, dir, sessionMetaFile, meta)
	check := func(tags []string, err error) {
		t.Helper()
		if err != nil || !slices.Equal(tags, want) {
			t.Errorf("want %q, got %q, err %v", want, tags, err)
		}
	}
	info, err := m.ExportSessionArchive(t.Context(), id, nil)
	check(info.Tags, err)
	// Bypass export sanitization, as an archive from an external source can.
	var buf bytes.Buffer
	manifest := archiveManifest{Format: archiveFormat, Version: 1, Files: []archiveEntry{
		{Path: "session/session.json"}, {Path: "session/messages.json"},
	}}
	if _, err := writeArchive(t.Context(), &buf, dir, manifest); err != nil {
		t.Fatal(err)
	}
	for _, preview := range []bool{true, false} {
		info, err = m.ImportSessionArchive(t.Context(), bytes.NewReader(buf.Bytes()), ArchiveDestination{CWD: t.TempDir(), Preview: preview})
		check(info.Tags, err)
	}
	saved, err := m.store.ReadSnapshot(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(saved.Meta.Tags, nil)
}

func TestPortableArchiveRejectsInvalid(t *testing.T) {
	dst := archiveManager(t)
	dest := ArchiveDestination{CWD: t.TempDir()}
	for _, name := range []string{"valid", "traversal", "absolute", "backslash", "dot", "device", "link", "checksum", "version", "support report", "duplicate", "case", "unicode", "forbidden", "unlisted", "oversize", "truncated", "cancel"} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			manifest := archiveManifest{Format: archiveFormat, Version: 1}
			add := func(path, data string, mode os.FileMode) {
				h := &zip.FileHeader{Name: path}
				h.SetMode(mode)
				w, err := z.CreateHeader(h)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(w, data); err != nil {
					t.Fatal(err)
				}
				manifest.Files = append(manifest.Files, archiveEntry{Path: path, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data)))})
			}
			add("session/session.json", `{"version":1,"id":"sess_test","mode":"agent"}`, 0600)
			add("session/messages.json", `{"version":1,"messages":[]}`, 0600)
			add("session/assets/é.txt", "data", 0600)
			want := ErrArchiveInvalid
			switch name {
			case "valid":
				want = nil
			case "traversal":
				add("session/assets/../../escape", "", 0600)
			case "absolute":
				add("/session/assets/file", "", 0600)
			case "backslash":
				add(`session/assets/..\escape`, "", 0600)
			case "dot":
				add("session/assets/./file", "", 0600)
			case "device":
				add("session/assets/NUL.txt", "", 0600)
			case "link":
				add("session/assets/link", "elsewhere", os.ModeSymlink|0777)
			case "checksum":
				manifest.Files[2].SHA256 = strings.Repeat("0", 64)
			case "version":
				manifest.Version++
			case "support report":
				manifest.Format = "coddy.support"
			case "duplicate":
				add("session/assets/é.txt", "different", 0600)
			case "case":
				add("session/assets/É.txt", "different", 0600)
			case "unicode":
				add("session/assets/e\u0301.txt", "different", 0600)
			case "forbidden":
				add("session/permission_grants.json", `{}`, 0600)
			case "unlisted":
				manifest.Files = manifest.Files[:2]
			case "oversize":
				manifest.Files[2].Size = 1 << 50
				want = ErrArchiveLimit
			}
			w, err := z.Create("manifest.json")
			if err != nil {
				t.Fatal(err)
			}
			if err := json.NewEncoder(w).Encode(manifest); err != nil {
				t.Fatal(err)
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if name == "cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				want = context.Canceled
			}
			if name == "truncated" {
				buf.Truncate(buf.Len() - 8)
			}
			options := dest
			options.Preview = name == "valid"
			if _, err := dst.ImportSessionArchive(ctx, &buf, options); !errors.Is(err, want) {
				t.Fatalf("want %v, got %v", want, err)
			}
			assertArchiveEmpty(t, dst)
		})
	}
}

type failedArchiveReader struct{}

func (failedArchiveReader) Read([]byte) (int, error) { return 0, syscall.ENOSPC }
func TestPortableArchiveIOFailure(t *testing.T) {
	m := archiveManager(t)
	if _, err := m.ImportSessionArchive(t.Context(), failedArchiveReader{}, ArchiveDestination{CWD: t.TempDir()}); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	assertArchiveEmpty(t, m)
}
