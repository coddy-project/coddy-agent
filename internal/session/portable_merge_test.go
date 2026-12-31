package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
)

func mergeSource(t *testing.T) []byte {
	t.Helper()
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	child := NewSessionID()
	for name, data := range map[string]string{
		"assets/chart.png":                      "archive bytes",
		"assets/thumbnails/chart.png.png":       "thumb",
		"tool_calls/call_1/result.md":           "archive result",
		"tool_calls/call_1/meta.json":           `{"version":1,"toolCallId":"call_1","data":{"task_id":"bg_1","background_task_id":"bg_99","url":"/coddy/sessions/` + id + `/assets/chart.png"}}`,
		"plans/run.plan.md":                     "source plan",
		"background/bg_1/meta.json":             `{"id":"bg_1","session_id":"` + id + `","kind":"agent","status":"succeeded","agent":{"session_id":"` + child + `"}}`,
		"background/bg_1/output.log":            "child log",
		"subagents/" + child + "/session.json":  `{"version":1,"id":"` + child + `","parentSessionId":"` + id + `","subagentTaskId":"bg_1"}`,
		"subagents/" + child + "/messages.json": `{"version":1,"messages":[]}`,
		messagesFile:                            `{"version":1,"messages":[{"role":"user","content":"original","image_parts":[{"file_path":"assets/chart.png","name":"chart.png","thumbnail_path":"assets/thumbnails/chart.png.png"}]},{"role":"user","content":"summary","compaction_summary":true},{"role":"assistant","content":"quote call_1","tool_calls":[{"id":"call_1","name":"read","input":"{}"}]},{"role":"tool","tool_call_id":"call_1","content":"report"},{"role":"assistant","content":"done","plan_document":{"slug":"run"}}]}`,
	} {
		portableFixture(t, dir, name, data)
	}
	if err := writeJSONAtomic(filepath.Join(dir, uiLogFile), uiLogFileData{Version: uiLogLayout, Entries: []UILogEntry{{ID: "notice", Message: "note", UserTurnIndex: 1}}}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	info, err := m.ExportSessionArchive(t.Context(), id, &out)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(info)
	if err != nil || !bytes.Contains(raw, []byte(`"entries":5`)) {
		t.Errorf("archive summary: %s (%v)", raw, err)
	}
	return out.Bytes()
}

func TestPortableMergeIntoLiveChat(t *testing.T) {
	zip := mergeSource(t)
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	for _, p := range []string{"assets/chart.png", "tool_calls/call_1/result.md", "plans/run.plan.md", "background/bg_1/output.log", "todos/active.md"} {
		portableFixture(t, dir, p, "local")
	}
	portableFixture(t, dir, "background/bg_1/meta.json", `{"id":"bg_1","status":"succeeded"}`)
	st, err := m.PreviewHTTPSession(id)
	if err != nil || st == nil {
		t.Fatal(err)
	}
	m.registerSession(id, st)
	before := portableReadFixture[SessionMeta](t, dir, sessionMetaFile)
	seen := map[string]bool{"call_1": true}
	for i := 0; i < 2; i++ {
		info, err := m.MergeSessionArchive(t.Context(), id, bytes.NewReader(zip))
		if err != nil || info.ID != id || info.CWD != before.CWD {
			t.Fatalf("merge: %+v %v", info, err)
		}
		snap, err := m.store.readSnapshotAt(dir, id)
		if err != nil {
			t.Fatal(err)
		}
		offset := 1 + i*5
		if len(snap.Messages) != offset+5 || len(st.GetMessages()) != len(snap.Messages) || snap.Meta.ID != id || snap.Meta.CWD != before.CWD || snap.Meta.Mode != before.Mode || snap.Meta.SelectedModelID != before.SelectedModelID {
			t.Fatalf("wrong local session: %#v", snap)
		}
		window := MessagesForLLM(snap.Messages)
		if window[0].Content != "lunar notebook" || window[len(window)-1].Content != "done" {
			t.Fatal("foreign compaction hid the target history")
		}
		if len(snap.UILog) != i+1 || snap.UILog[i].UserTurnIndex != CountUserTurns(snap.Messages[:offset])+1 {
			t.Errorf("log: %+v", snap.UILog)
		}
		added := snap.Messages[offset:]
		part := added[0].ImageParts[0]
		call := added[2].ToolCalls[0].ID
		if seen[call] || call == "" || call != added[3].ToolCallID || added[2].Content != "quote call_1" {
			t.Fatal("tool identity or quoted text changed incorrectly")
		}
		seen[call] = true
		for path, want := range map[string]string{part.FilePath: "archive bytes", part.ThumbnailPath: "thumb", added[4].PlanDocument.Path: "source plan", filepath.Join(dir, "tool_calls", ToolCallDirName(call), "result.md"): "archive result"} {
			if got, err := os.ReadFile(path); err != nil || string(got) != want || !strings.HasPrefix(path, dir+string(filepath.Separator)) {
				t.Errorf("%q: %q, %v", path, got, err)
			}
		}
		meta := portableReadFixture[ToolCallMeta](t, dir, "tool_calls/"+ToolCallDirName(call)+"/meta.json")
		var link struct {
			Task    string `json:"task_id"`
			Missing string `json:"background_task_id"`
			URL     string `json:"url"`
		}
		if err := json.Unmarshal(meta.Data, &link); err != nil || link.Task == "bg_1" || link.URL != "/coddy/sessions/"+id+"/assets/"+filepath.Base(part.FilePath) {
			t.Fatalf("reference: %+v %v", link, err)
		}
		if link.Missing != "" {
			t.Errorf("unresolved task leaked: %s", link.Missing)
		}
		task := portableReadFixture[bgtask.Snapshot](t, dir, "background/"+link.Task+"/meta.json")
		child := portableReadFixture[SessionMeta](t, dir, "subagents/"+task.Agent.SessionID+"/session.json")
		if task.ID != link.Task || task.SessionID != id || child.ParentSessionID != id || child.SubagentTaskID != task.ID {
			t.Fatalf("task: %+v child: %+v", task, child)
		}
	}
	for _, p := range []string{"assets/chart.png", "tool_calls/call_1/result.md", "plans/run.plan.md", "background/bg_1/output.log", "todos/active.md"} {
		if raw, err := os.ReadFile(filepath.Join(dir, p)); err != nil || string(raw) != "local" {
			t.Errorf("target file %q changed", p)
		}
	}
	if _, err := m.ExportSessionArchive(t.Context(), id, io.Discard); err != nil {
		t.Fatalf("re-export: %v", err)
	}
}

func TestPortableMergeFailure(t *testing.T) {
	zip := mergeSource(t)
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	before, err := os.ReadFile(filepath.Join(dir, messagesFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.MergeSessionArchive(t.Context(), id, bytes.NewReader(zip[:len(zip)/2])); !errors.Is(err, ErrArchiveInvalid) {
		t.Fatalf("corrupt: %v", err)
	}
	unlock, err := m.acquireDeleteTurnLock(id, dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.MergeSessionArchive(t.Context(), id, bytes.NewReader(zip))
	unlock()
	if !errors.Is(err, ErrSessionTurnBusy) {
		t.Fatalf("busy: %v", err)
	}
	if err := os.Remove(AssetThumbnailsPath(dir)); err != nil {
		t.Fatal(err)
	}
	portableFixture(t, dir, "assets/thumbnails", "not a directory")
	if _, err := m.MergeSessionArchive(t.Context(), id, bytes.NewReader(zip)); err == nil {
		t.Fatal("invalid target accepted")
	}
	if data, err := os.ReadFile(filepath.Join(dir, messagesFile)); err != nil || !bytes.Equal(before, data) {
		t.Error("failed import changed messages")
	}
	if names, err := os.ReadDir(filepath.Join(dir, "assets")); err != nil || len(names) != 1 {
		t.Fatalf("leaked attachments: %v %v", names, err)
	}
}

func TestPortableArchiveDefaultModel(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	id, dir := archiveSeed(t, src)
	meta := portableReadFixture[SessionMeta](t, dir, sessionMetaFile)
	meta.SelectedModelID = "source-only"
	if err := writeJSONAtomic(filepath.Join(dir, sessionMetaFile), meta); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := src.ExportSessionArchive(t.Context(), id, &out); err != nil {
		t.Fatal(err)
	}
	dest := ArchiveDestination{CWD: t.TempDir(), DefaultModel: "local", Models: []string{"other", "local"}}
	got, err := dst.ImportSessionArchive(t.Context(), bytes.NewReader(out.Bytes()), dest)
	if err != nil || got.Model != "local" {
		t.Fatalf("configured default: %+v %v", got, err)
	}
	dest.Model = "typo"
	if _, err := dst.ImportSessionArchive(t.Context(), bytes.NewReader(out.Bytes()), dest); !errors.Is(err, ErrArchiveModel) {
		t.Fatalf("invalid explicit choice: %v", err)
	}
}

// Cancel after a sidecar has changed but before committing the transcript.
type cancelOnMergeMeta struct {
	context.Context
	dir      string
	prior    []byte
	canceled bool
}

func (c *cancelOnMergeMeta) Err() error {
	raw, err := os.ReadFile(filepath.Join(c.dir, sessionMetaFile))
	if c.canceled || err != nil || !bytes.Equal(raw, c.prior) {
		c.canceled = true
		return context.Canceled
	}
	return c.Context.Err()
}

func mergeBundleFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	contents := map[string]string{}
	if err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasSuffix(file, ".lock") {
			return nil
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		contents[file] = string(data)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return contents
}

func TestPortableMergeLateCancellation(t *testing.T) {
	zip := mergeSource(t)
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	before := mergeBundleFiles(t, dir)
	ctx := &cancelOnMergeMeta{Context: t.Context(), dir: dir, prior: []byte(before[filepath.Join(dir, sessionMetaFile)])}
	_, err := m.MergeSessionArchive(ctx, id, bytes.NewReader(zip))
	if !errors.Is(err, context.Canceled) || !ctx.canceled {
		t.Fatalf("late cancellation: %v", err)
	}
	if !reflect.DeepEqual(before, mergeBundleFiles(t, dir)) {
		t.Fatal("partial write after cancellation")
	}
	if names, err := os.ReadDir(m.store.Root); err != nil || len(names) != 1 {
		t.Fatalf("leaked stage: %v %v", names, err)
	}
}

func TestPortableMergeDuplicateArtifact(t *testing.T) {
	src, dst := archiveManager(t), archiveManager(t)
	id, dir := archiveSeed(t, src)
	const digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	portableFixture(t, dir, "artifacts/"+digest, "abc")
	if err := writeJSONAtomic(artifactManifestPath(dir), artifactManifest{Artifacts: []Artifact{{ID: digest[:24], SHA256: digest, Size: 3, Name: "sample"}}}); err != nil {
		t.Fatal(err)
	}
	portableFixture(t, dir, messagesFile, `{"version":1,"messages":[{"role":"user","content":"normal text"},{"role":"assistant","tool_calls":[{"id":"read1","name":"read","input":"{}"}]},{"role":"tool","tool_call_id":"read1","content":"original result","rules":"foreign rules","command_preview_id":"local-id","restored_command_id":"local-id"}]}`)
	var zip bytes.Buffer
	if _, err := src.ExportSessionArchive(t.Context(), id, &zip); err != nil {
		t.Fatal(err)
	}
	chat, target := archiveSeed(t, dst)
	for range 2 {
		if _, err := dst.MergeSessionArchive(t.Context(), chat, bytes.NewReader(zip.Bytes())); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := dst.store.ReadSnapshot(chat)
	if err != nil {
		t.Fatal(err)
	}
	tool := snap.Messages[len(snap.Messages)-1]
	if tool.Content != "original result" || tool.Rules != "" || tool.CommandPreviewID != "" || tool.RestoredCommandID != "" {
		t.Error("foreign runtime metadata leaked or tool text changed")
	}
	index, err := readArtifactManifest(target)
	if err != nil || len(index.Artifacts) != 1 {
		t.Fatalf("duplicate artifact: %v %v", index, err)
	}
	file := ArtifactPath(target, digest)
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.MergeSessionArchive(t.Context(), chat, bytes.NewReader(zip.Bytes())); !errors.Is(err, ErrArchiveInvalid) {
		t.Errorf("wrong digest on duplicate: %v", err)
	}
}

func TestPortableMergeFirstMessage(t *testing.T) {
	zip := mergeSource(t)
	m := archiveManager(t)
	id := NewSessionID()
	st := &State{ID: id, CWD: t.TempDir(), Mode: ModeAsk, PermissionMode: "ask"}
	st.bundleDeferred.Store(true)
	m.registerSession(id, st)
	if _, err := m.MergeSessionArchive(t.Context(), id, bytes.NewReader(zip[:len(zip)-1])); err == nil {
		t.Fatal("corrupt input")
	}
	if m.store.HasPersistedSnapshot(id) || !st.BundleDeferred() {
		t.Fatal("failed merge created an empty chat")
	}
	info, err := m.MergeSessionArchive(t.Context(), id, bytes.NewReader(zip))
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != id || st.BundleDeferred() || st.GetPersistedSessionDir() != m.store.SessionPath(id) || len(st.GetMessages()) != 5 {
		t.Fatal("deferred session not published")
	}
	snap, err := m.store.ReadSnapshot(id)
	if err != nil || snap.Meta.CWD != st.CWD || snap.Meta.Mode != string(ModeAsk) {
		t.Fatalf("lost first chat settings: %+v %v", snap, err)
	}
}

func TestPortableMergeContextEstimate(t *testing.T) {
	m := archiveManager(t)
	id, dir := archiveSeed(t, m)
	st, err := m.PreviewHTTPSession(id)
	if err != nil {
		t.Fatal(err)
	}
	m.registerSession(id, st)
	before := &ContextBreakdown{EstimatedTotal: 123}
	st.SetLastContextBreakdown(before)
	if err := WriteSessionStats(dir, SessionStats{TokenUsageTotal: TokenUsageTotals{TotalTokens: 42}, ContextBreakdown: before}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.MergeSessionArchive(t.Context(), id, bytes.NewReader(mergeSource(t))); err != nil {
		t.Fatal(err)
	}
	stats, err := ReadSessionStats(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TokenUsageTotal.TotalTokens != 42 || stats.ContextBreakdown != nil || st.GetLastContextBreakdown() != nil {
		t.Errorf("stale estimate or changed totals: live=%v disk=%v tokens=%v", st.GetLastContextBreakdown(), stats.ContextBreakdown, stats.TokenUsageTotal)
	}
}

func TestPortableMergeReplacedTarget(t *testing.T) {
	m := archiveManager(t)
	_, dir := archiveSeed(t, m)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	stage := t.TempDir()
	if err := os.Rename(dir, dir+"-detached"); err != nil {
		t.Skipf("platform locks open directories: %v", err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.publishMerge(t.Context(), root, stage, &mergeNames{}); !errors.Is(err, ErrSessionTurnBusy) {
		t.Errorf("changed directory: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("staging leaked to replacement: %v, %v", entries, err)
	}
}

func TestPortableMergeUnsupportedLocalVersion(t *testing.T) {
	src := mergeSource(t)
	for _, name := range []string{messagesFile, uiLogFile, sessionMetaFile} {
		t.Run(name, func(t *testing.T) {
			m := archiveManager(t)
			id, dir := archiveSeed(t, m)
			data := map[string]any{"version": 99, "extra": "future", "id": id, "messages": []string{}, "entries": []string{}}
			if err := writeJSONAtomic(filepath.Join(dir, name), data); err != nil {
				t.Fatal(err)
			}
			before := mergeBundleFiles(t, dir)
			_, err := m.MergeSessionArchive(t.Context(), id, bytes.NewReader(src))
			if !errors.Is(err, ErrArchiveInvalid) || !reflect.DeepEqual(before, mergeBundleFiles(t, dir)) {
				t.Errorf("future %s changed or accepted: %v", name, err)
			}
		})
	}
}

func TestPortableMergePendingUILog(t *testing.T) {
	src := mergeSource(t)
	for _, kind := range []string{"notice", "generation"} {
		t.Run(kind, func(t *testing.T) {
			m := archiveManager(t)
			id, dir := archiveSeed(t, m)
			st, err := m.PreviewHTTPSession(id)
			if err != nil {
				t.Fatal(err)
			}
			m.registerSession(id, st)
			pending, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			st.persist = func() { close(pending); <-release }
			go func() {
				defer close(done)
				if kind == "notice" {
					st.AppendUILogNotice(1, "pending")
				} else {
					st.AppendGenerationSummary(time.Now(), 1, 50, 12.0)
				}
			}()
			<-pending
			before := mergeBundleFiles(t, dir)
			_, err = m.MergeSessionArchive(t.Context(), id, bytes.NewReader(src))
			close(release)
			<-done
			if !errors.Is(err, ErrSessionTurnBusy) || !reflect.DeepEqual(before, mergeBundleFiles(t, dir)) || len(st.GetUILog()) != 1 {
				t.Errorf("unsaved %s overwritten: %v", kind, err)
			}
		})
	}
}

func TestPortableMergeFreshCollision(t *testing.T) {
	m := archiveManager(t)
	id, cwd, src := NewSessionID(), t.TempDir(), mergeSource(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := m.MergeNewSessionArchive(t.Context(), id, cwd, "", "", bytes.NewReader(src))
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, ErrSessionTurnBusy) || b != nil {
		t.Fatalf("want one successful publication and one busy: %v %v", a, b)
	}
	snap, err := m.store.ReadSnapshot(id)
	if err != nil || len(snap.Messages) != 5 {
		t.Fatalf("fresh merge was not a single import: %v", err)
	}
}
