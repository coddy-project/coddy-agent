package session

import (
	"encoding/base64"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestReadSessionTransferFilesReloadedUpload(t *testing.T) {
	store := &FileStore{Root: t.TempDir()}
	const id = "sess_transfer"
	dir, err := store.EnsureLayout(id)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "notes.txt"), []byte("workspace"), 0600); err != nil {
		t.Fatal(err)
	}
	pic := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes(t, 2, 2, color.Black))
	uploads := []llm.ImagePart{
		{Name: "notes.txt", DataURL: "data:text/plain;base64,dXBsb2Fk"},
		{Name: "notes.txt", DataURL: "data:text/plain;base64,c2Vjb25k"},
		{Name: "picture.png", DataURL: pic},
	}
	if err := SavePartsToAssets(uploads, dir); err != nil {
		t.Fatal(err)
	}
	st := &State{ID: id, CWD: cwd, SessionDir: dir, Mode: ModeAgent, Messages: []llm.Message{{Role: llm.RoleUser, ImageParts: uploads}}}
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}
	snap, err := store.ReadSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	st = &State{CWD: cwd, SessionDir: dir, Messages: snap.Messages}
	got, err := ReadSessionTransferFiles(st, []string{"asset:notes.txt", "notes.txt", "asset:notes_1.txt", "asset:picture.png"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{uploads[0].DataURL, "data:text/plain;base64,d29ya3NwYWNl", uploads[1].DataURL, pic}
	if len(got) != len(want) {
		t.Fatalf("got %d parts", len(got))
	}
	for i := range want {
		if got[i].DataURL != want[i] {
			t.Errorf("part %d = %q, want %q", i, got[i].DataURL, want[i])
		}
	}
	if got[2].Name != "notes_1.txt" {
		t.Fatalf("duplicate label = %q", got[2].Name)
	}
	if err := CheckSubagentParts(&config.Config{}, "text-only", got[:3]); err != nil {
		t.Fatalf("text-only target rejected regular files: %v", err)
	}
	if err := CheckSubagentParts(&config.Config{}, "text-only", got); !errors.Is(err, ErrImagesNotSupported) {
		t.Fatalf("text-only target did not reject the forwarded image: %v", err)
	}
	if err := os.Chmod(uploads[0].FilePath, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uploads[0].FilePath, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := ReadSessionTransferFiles(st, []string{"asset:notes.txt"}); err == nil || out != nil {
		t.Fatalf("accepted changed upload: %v, %v", out, err)
	}
}

func TestReadSessionTransferFilesRejectsUnprovenAssets(t *testing.T) {
	dir, cwd, foreign := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(dir, name string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("bytes"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	tool := write(AssetsPath(dir), "tool.txt")
	write(AssetsPath(dir), "foreign.txt")
	st := &State{CWD: cwd, SessionDir: dir, Messages: []llm.Message{
		{Role: llm.RoleTool, ImageParts: []llm.ImagePart{{FilePath: tool}}},
		{Role: llm.RoleUser, Content: "<coddy_session_assets>\n- " + tool + "\n</coddy_session_assets>", ImageParts: []llm.ImagePart{
			{FilePath: write(AssetsPath(foreign), "foreign.txt")},
			{FilePath: write(cwd, "workspace.txt")},
			{Name: "inline.txt", DataURL: "data:text/plain;base64,YQ=="},
		}},
	}}
	for _, bad := range []string{"asset:tool.txt", "asset:foreign.txt", "asset:workspace.txt", "asset:inline.txt", "asset:", "asset:.", "asset:..", "asset:../workspace.txt", "asset:a/b", `asset:a\b`, "asset:" + tool} {
		t.Run(bad, func(t *testing.T) {
			if out, err := ReadSessionTransferFiles(st, []string{"workspace.txt", bad}); err == nil || out != nil {
				t.Fatalf("got %v, %v", out, err)
			}
		})
	}
	t.Run("symlink file", func(t *testing.T) {
		path := filepath.Join(AssetsPath(dir), "linked.txt")
		if err := os.Symlink(filepath.Join(cwd, "workspace.txt"), path); err != nil {
			t.Skip(err)
		}
		st.AddMessage(llm.Message{Role: llm.RoleUser, ImageParts: []llm.ImagePart{{FilePath: path}}})
		if _, err := ReadSessionTransferFiles(st, []string{"asset:linked.txt"}); err == nil {
			t.Fatal("followed symlink")
		}
	})
	t.Run("symlink assets directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Symlink(AssetsPath(foreign), AssetsPath(dir)); err != nil {
			t.Skip(err)
		}
		st := &State{SessionDir: dir, Messages: []llm.Message{{Role: llm.RoleUser, ImageParts: []llm.ImagePart{{FilePath: filepath.Join(AssetsPath(dir), "foreign.txt")}}}}}
		if _, err := ReadSessionTransferFiles(st, []string{"asset:foreign.txt"}); err == nil {
			t.Fatal("followed symlink")
		}
	})
}

func TestReadSessionTransferFilesSharedLimits(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	parts := []llm.ImagePart{{Name: "upload.txt", DataURL: "data:text/plain;base64,YQ=="}}
	if err := SavePartsToAssets(parts, dir); err != nil {
		t.Fatal(err)
	}
	st := &State{CWD: cwd, SessionDir: dir, Messages: []llm.Message{{Role: llm.RoleUser, ImageParts: parts}}}
	f, err := os.Create(filepath.Join(cwd, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	truncateErr := f.Truncate(MaxTransferBytes)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if truncateErr != nil {
		t.Fatal(truncateErr)
	}
	for _, paths := range [][]string{{"asset:upload.txt", "large.bin"}, {"large.bin", "asset:upload.txt"}, {"asset:upload.txt", "large.bin", "large.bin", "large.bin", "large.bin"}} {
		if out, err := ReadSessionTransferFiles(st, paths); err == nil || out != nil {
			t.Fatalf("accepted over-limit batch: %v", paths)
		}
	}
	if _, err := ReadSessionTransferFiles(&State{CWD: cwd}, []string{"asset:upload.txt"}); err == nil || !strings.Contains(err.Error(), "persisted") {
		t.Fatalf("no session directory: %v", err)
	}
}
