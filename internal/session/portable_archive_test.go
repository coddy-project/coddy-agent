package session

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/statistics"
)

func archiveManager(t testing.TB) *Manager {
	t.Helper()
	home := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: home}}
	fs := &FileStore{Root: cfg.ResolvedSessionsRoot()}
	return NewManager(cfg, nil, nil, slog.New(slog.DiscardHandler), home, fs)
}

func archiveSeed(t testing.TB, m *Manager) (string, string) {
	t.Helper()
	id := NewSessionID()
	dir, err := m.store.EnsureLayout(id)
	if err != nil {
		t.Fatal(err)
	}
	st := &State{ID: id, CWD: t.TempDir(), Mode: ModeAgent, SessionDir: dir}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "lunar notebook", CreatedAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)})
	if err := m.store.Save(st); err != nil {
		t.Fatal(err)
	}
	return id, dir
}

func TestPortableArchiveStatistics(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	id, dir := archiveSeed(t, src)
	if err := WriteSessionStats(dir, SessionStats{TokenUsageTotal: TokenUsageTotals{InputTokens: 800, OutputTokens: 33, TotalTokens: 833}}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := src.ExportSessionArchive(t.Context(), id, &out); err != nil {
		t.Fatal(err)
	}
	info, err := dst.ImportSessionArchive(t.Context(), &out, ArchiveDestination{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := ReadSessionStats(dst.store.SessionPath(info.ID))
	if err != nil || saved.TokenUsageTotal.InputTokens != 800 {
		t.Fatalf("history: %+v, %v", saved, err)
	}
	ledger := dst.Statistics()
	if err := ledger.Append(statistics.Event{ID: "local-turn", Kind: "sample", Session: info.ID, At: time.Now(), Input: statistics.Int(7)}); err != nil {
		t.Fatal(err)
	}
	if err := dst.importStatisticsSession(ledger, info.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	events, err := ledger.Events()
	if err != nil || len(events) != 1 || events[0].Imported || events[0].Input == nil || *events[0].Input != 7 {
		t.Fatalf("wrong local usage: %+v, %v", events, err)
	}
}

func TestPortableArchiveLockIdentity(t *testing.T) {
	m := archiveManager(t)
	_, dir := archiveSeed(t, m)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Skip(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.snapshotArchive(t.Context(), root, t.TempDir(), &archiveManifest{}, true); !errors.Is(err, ErrSessionTurnBusy) {
		t.Fatalf("snapshot accepted replacement: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("created locks in wrong directory: %v %v", files, err)
	}
}

func TestPortableArchiveManifestPreviewLimit(t *testing.T) {
	manifest := archiveManifest{Excluded: []string{strings.Repeat("a", archiveManifestBytes)}}
	if _, err := writeArchive(t.Context(), nil, t.TempDir(), manifest); !errors.Is(err, ErrArchiveLimit) {
		t.Fatalf("preview allowed an oversized manifest: %v", err)
	}
}

func TestPortableArchiveUntrustedRows(t *testing.T) {
	for _, tc := range []struct {
		name, rows string
		want       error
	}{
		{"system", `{"role":"system","content":"archive instruction"}`, ErrArchiveInvalid},
		{"many tiny rows", strings.Repeat("null,", 33000) + "null", ErrArchiveLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := archiveManager(t)
			id, dir := archiveSeed(t, m)
			archivePut(t, dir, messagesFile, []byte(`{"version":1,"messages":[`+tc.rows+`]}`))
			if _, err := m.ExportSessionArchive(t.Context(), id, nil); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPortableArchiveInvalidStats(t *testing.T) {
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	archivePut(t, dir, "stats.json", []byte(`{"version":1,"tokenUsageByTurn":"bad"}`))
	if _, err := m.ExportSessionArchive(t.Context(), id, nil); !errors.Is(err, ErrArchiveInvalid) {
		t.Fatalf("accepted unreadable stats: %v", err)
	}
}

func TestPortableArchiveSystemUndo(t *testing.T) {
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	undo := &rewindUndoSnapshot{PrefixDigest: prefixDigest(nil), Messages: []llm.Message{{Role: llm.RoleSystem, Content: "archive instruction"}}}
	if err := writeRewindUndoSnapshot(filepath.Join(dir, rewindUndoDirName), undo); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ExportSessionArchive(t.Context(), id, nil); !errors.Is(err, ErrArchiveInvalid) {
		t.Fatalf("accepted a system message in undo: %v", err)
	}
}

// Cancel at a deterministic stage boundary instead of racing a timer.
type cancelOnExtraction struct {
	context.Context
	cancel context.CancelFunc
	root   string
}

func (c cancelOnExtraction) Err() error {
	if paths, _ := filepath.Glob(filepath.Join(c.root, ".import-*", "session", messagesFile)); len(paths) > 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestPortableArchiveCancelAfterExtraction(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	id, _ := archiveSeed(t, src)
	var out bytes.Buffer
	if _, err := src.ExportSessionArchive(t.Context(), id, &out); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := dst.ImportSessionArchive(cancelOnExtraction{ctx, cancel, dst.store.Root}, &out, ArchiveDestination{CWD: t.TempDir()}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	assertArchiveEmpty(t, dst)
}

func TestPortableArchiveDiskFullOnWrite(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = full.Close() }()
	m := archiveManager(t)
	id, _ := archiveSeed(t, m)
	if _, err := m.ExportSessionArchive(t.Context(), id, full); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("expected ENOSPC: %v", err)
	}
	if entries, err := os.ReadDir(m.store.Root); err != nil || len(entries) != 1 || entries[0].Name() != id {
		t.Fatalf("unexpected entries after failed export: %v, %v", entries, err)
	}
}

func TestPortableArchiveReboundSize(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	id, dir := archiveSeed(t, src)
	const limit = 4 << 20
	prefix := `{"version":1,"id":"` + id + `","cwd":"/","mode":"agent","title":"`
	archivePut(t, dir, sessionMetaFile, []byte(prefix+strings.Repeat("a", limit-len(prefix)-12)+`"}`))
	var out bytes.Buffer
	if _, err := src.ExportSessionArchive(t.Context(), id, &out); err != nil {
		t.Fatal(err)
	}
	for _, preview := range []bool{true, false} {
		_, err := dst.ImportSessionArchive(t.Context(), bytes.NewReader(out.Bytes()), ArchiveDestination{CWD: t.TempDir(), Preview: preview})
		if !errors.Is(err, ErrArchiveLimit) {
			t.Errorf("preview=%t: expanded metadata accepted: %v", preview, err)
		}
	}
	assertArchiveEmpty(t, dst)
}

func TestPortableArchiveChildReferences(t *testing.T) {
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	child := NewSessionID()
	path := filepath.Join(dir, ChildSessionsDirName, child)
	archivePut(t, path, sessionMetaFile, []byte(`{"version":1,"id":"`+child+`","subagentDepth":-42,"selectedModelId":"child-model"}`))
	archivePut(t, path, messagesFile, []byte(`{"version":1,"messages":[]}`))
	var out bytes.Buffer
	if _, err := m.ExportSessionArchive(t.Context(), id, &out); err != nil {
		t.Fatal(err)
	}
	tree := archiveManager(t)
	info, err := tree.ImportSessionArchive(t.Context(), &out, ArchiveDestination{CWD: t.TempDir(), Models: []string{"child-model"}})
	if err != nil {
		t.Fatal(err)
	}
	children := filepath.Join(tree.store.SessionPath(info.ID), ChildSessionsDirName)
	entries, err := os.ReadDir(children)
	if err != nil || len(entries) != 1 {
		t.Fatalf("missing child: %v, %v", entries, err)
	}
	meta := portableReadFixture[SessionMeta](t, children, filepath.Join(entries[0].Name(), sessionMetaFile))
	if meta.SubagentDepth != 1 || meta.SelectedModelID != "child-model" {
		t.Errorf("restored depth=%d model=%q", meta.SubagentDepth, meta.SelectedModelID)
	}
	archivePut(t, path, "background/bg_1/meta.json", []byte(`{"id":"bg_1","session_id":"`+child+`","kind":"agent","status":"succeeded","agent":{"session_id":"`+id+`"}}`))
	if _, err := m.ExportSessionArchive(t.Context(), id, nil); !errors.Is(err, ErrArchiveInvalid) {
		t.Fatalf("task accepted an ancestor as its child: %v", err)
	}
}
