package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func portableFixture(t *testing.T, dir, file, text string) {
	t.Helper()
	name := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func portableReadFixture[T any](t *testing.T, dir, file string) T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatal(err)
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestPortableContentRebind(t *testing.T) {
	dir := t.TempDir()
	portableFixture(t, dir, sessionMetaFile, `{"id":"old","version":1,"selectedModelId":"remote","title":"old","mode":"plan","tags":["test"],"permissionMode":"bypass","sessionPermissionMode":"bypass","schedulerRun":true,"workspaceGroup":{"name":"evil"},"additionalDirectories":["/host"],"goal":{},"hookContext":"host","acpSystemPrompt":"secret"}`)
	portableFixture(t, dir, messagesFile, `{"version":1,"messages":[{"role":"user","content":"old /old/assets/a.bin","image_parts":[{"name":"a.bin","file_path":"/old/assets/a_1.bin","thumbnail_path":"/old/assets/thumbnails/a_1.bin.png"}]},{"role":"assistant","content":"summary","compaction_summary":true,"responses_replay":{},"reasoning_signature":"secret","plan_document":{"slug":"next","path":"/old/plans/next.plan.md"}}]}`)
	portableFixture(t, dir, "assets/a_1.bin", "bytes")
	portableFixture(t, dir, "assets/thumbnails/a_1.bin.png", "preview")
	portableFixture(t, dir, "plans/next.plan.md", "raw")
	portableFixture(t, dir, "background/bg_1/meta.json", `{"id":"bg_1","session_id":"old","kind":"agent","status":"succeeded","pid":42,"notify_on_finish":true,"process_started_at":"2024-01-01T00:00:00Z","agent":{"session_id":"child","worktree":"/project"}}`)
	portableFixture(t, dir, "tool_calls/id/meta.json", `{"version":1,"toolCallId":"id","data":{"session_id":"child","note":"old"}}`)
	portableFixture(t, dir, "tool_calls/id/result.md", "old /old/assets/a.bin")
	portableFixture(t, dir, "subagents/child/session.json", "untouched")
	if err := portableContent(t.Context(), dir, portableBinding{Export: true, ID: "old", IDs: map[string]string{"old": "old", "child": "child"}, Children: map[string]string{"child": "child"}, CWD: "/src"}); err != nil {
		t.Fatal(err)
	}
	meta := portableReadFixture[SessionMeta](t, dir, sessionMetaFile)
	if meta.SelectedModelID != "remote" || meta.Mode != "plan" || meta.CWD != "/src" || meta.PermissionMode != "" || meta.SessionPermissionMode != "" || meta.SchedulerRun || meta.WorkspaceGroup != nil || len(meta.AdditionalDirectories) != 0 || meta.Goal != nil || meta.HookContext != "" || meta.ACPSystemPrompt != "" {
		t.Fatalf("unsafe export: %+v", meta)
	}
	rows := portableReadFixture[messagesFileData](t, dir, messagesFile).Messages
	if rows[0].ImageParts[0].FilePath != "assets/a_1.bin" || rows[1].ResponsesReplay != nil || rows[1].ReasoningSignature != "" {
		t.Fatalf("unsafe rows: %+v", rows)
	}
	dest := filepath.Join(t.TempDir(), "new")
	if err := portableContent(t.Context(), dir, portableBinding{ID: "new", IDs: map[string]string{"old": "new", "child": "newChild"}, Children: map[string]string{"child": "newChild"}, CWD: "/local", Group: &workspace.Group{Name: "local"}, Model: "local", FinalDir: dest}); err != nil {
		t.Fatal(err)
	}
	meta = portableReadFixture[SessionMeta](t, dir, sessionMetaFile)
	if meta.ID != "new" || meta.Title != "old" || meta.SelectedModelID != "local" || meta.WorkspaceGroup == nil || meta.WorkspaceGroup.Name != "local" || meta.CWD != "/local" {
		t.Fatalf("wrong binding: %+v", meta)
	}
	rows = portableReadFixture[messagesFileData](t, dir, messagesFile).Messages
	p := rows[0].ImageParts[0]
	if p.FilePath != filepath.Join(dest, "assets", "a_1.bin") || p.ThumbnailPath != AssetThumbnailPath(dest, "a_1.bin") || p.Name != "a.bin" || rows[0].Content != "old /old/assets/a.bin" || !rows[1].CompactionSummary || rows[1].PlanDocument.Path != filepath.Join(dest, "plans", "next.plan.md") {
		t.Fatalf("bad rows %+v", rows)
	}
	tasks := bgtask.LoadPersisted(dir)
	if len(tasks) != 1 || tasks[0].SessionID != "new" || tasks[0].PID != 0 || tasks[0].NotifyOnFinish || !tasks[0].ProcessStartedAt.IsZero() || tasks[0].Agent.SessionID != "newChild" || tasks[0].Agent.Worktree != "" {
		t.Fatalf("task: %+v", tasks)
	}
	call := portableReadFixture[ToolCallMeta](t, dir, "tool_calls/id/meta.json")
	var payload map[string]string
	if err := json.Unmarshal(call.Data, &payload); err != nil || payload["session_id"] != "newChild" || payload["note"] != "old" {
		t.Fatalf("data: %s (%v)", call.Data, err)
	}
	for name, want := range map[string]string{"subagents/child/session.json": "untouched", "tool_calls/id/result.md": "old /old/assets/a.bin"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(raw) != want {
			t.Fatalf("%s: %q, %v", name, raw, err)
		}
	}
}

func TestPortableContentRejectsInvalid(t *testing.T) {
	for _, msg := range []string{`{}`, `{"version":1,"messages":[],"messages":[]}`, `{"version":1,"messages":[null]}`, `{"version":1,"messages":[{"role":"unknown"}]}`, `{"version":1,"messages":[{"role":"user","image_parts":[{"file_path":"/etc/passwd"}]}]}`, `{"version":1,"messages":[{"role":"user","image_parts":[{"file_path":"assets/missing"}]}]}`, `{"version":1,"messages":[{"role":"user","image_parts":[{"file_path":"../assets/a"}]}]}`, `{"version":1,"messages":[{"role":"user","image_parts":[{"data_url":"file:///etc/passwd"}]}]}`, `{"version":1,"messages":[{"role":"assistant","artifacts":[{"id":"ghost"}]}]}`, `{"version":1,"messages":[{"role":"assistant","plan_document":{"slug":"../a"}}]}`} {
		dir := t.TempDir()
		portableFixture(t, dir, sessionMetaFile, `{"version":1,"id":"old"}`)
		portableFixture(t, dir, messagesFile, msg)
		portableFixture(t, dir, "assets/a", "bytes")
		if err := portableContent(t.Context(), dir, portableBinding{ID: "new", IDs: map[string]string{"old": "new"}, FinalDir: t.TempDir()}); err == nil {
			t.Errorf("accepted %s", msg)
		}
	}
}

func TestPortableContentUndoAndArtifacts(t *testing.T) {
	dir := t.TempDir()
	portableFixture(t, dir, sessionMetaFile, `{"version":1,"id":"old","parentSessionId":"oldParent","subagentName":"explore","subagentDepth":1}`)
	portableFixture(t, dir, messagesFile, `{"version":1,"messages":null}`)
	portableFixture(t, dir, "assets/a", "bytes")
	const digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	portableFixture(t, dir, "artifacts/"+digest, "abc")
	if err := writeJSONAtomic(artifactManifestPath(dir), artifactManifest{Artifacts: []Artifact{{ID: digest[:24], SHA256: digest, Size: 3, Name: "sample", SourcePath: "/host/file"}}}); err != nil {
		t.Fatal(err)
	}
	undo := &rewindUndoSnapshot{PrefixDigest: prefixDigest(nil), Messages: []llm.Message{{Role: llm.RoleUser, ImageParts: []llm.ImagePart{{FilePath: "assets/a"}}, Artifacts: []llm.Artifact{{ID: digest[:24], SHA256: digest, Size: 3, Name: "sample", SourcePath: "/host/file"}}}}}
	if err := writeRewindUndoSnapshot(filepath.Join(dir, rewindUndoDirName), undo); err != nil {
		t.Fatal(err)
	}
	binding := portableBinding{ID: "new", ParentID: "parent", FinalDir: t.TempDir(), IDs: map[string]string{"old": "new", "oldParent": "parent"}}
	if err := portableContent(t.Context(), dir, binding); err != nil {
		t.Fatal(err)
	}
	m := portableReadFixture[SessionMeta](t, dir, sessionMetaFile)
	if !m.SubagentRun || m.SubagentName != "explore" || m.ParentSessionID != "parent" {
		t.Fatalf("child: %+v", m)
	}
	if err := readRewindUndoTail(dir, undo); err != nil {
		t.Fatal(err)
	}
	msg := undo.Messages[0]
	a, _, err := ReadArtifact(dir, digest[:24])
	if err != nil || a.SourcePath != "" || msg.Artifacts[0].SourcePath != "" || msg.ImageParts[0].FilePath != filepath.Join(binding.FinalDir, "assets", "a") {
		t.Fatalf("artifact: %+v, message: %+v, %v", a, msg, err)
	}
	binding = portableBinding{Export: true, ID: "new", ParentID: "parent", IDs: map[string]string{"new": "new", "parent": "parent"}}
	portableFixture(t, dir, "artifacts/"+digest, "bad")
	if err := portableContent(t.Context(), dir, binding); err == nil {
		t.Fatal("accepted wrong artifact content")
	}
	portableFixture(t, dir, "artifacts/"+digest, "abc")
	portableFixture(t, dir, "rewind_undo/snapshot.json", `{"baseLen":-1}`)
	if err := portableContent(t.Context(), dir, binding); err == nil {
		t.Fatal("accepted invalid snapshot")
	}
}
func TestPortableContentNestedAssetFolder(t *testing.T) {
	dir := t.TempDir()
	portableFixture(t, dir, sessionMetaFile, `{"version":1,"id":"old"}`)
	portableFixture(t, dir, messagesFile, `{"version":1,"messages":[{"role":"user","image_parts":[{"file_path":"/assets/old/assets/report.bin"}]}]}`)
	portableFixture(t, dir, "assets/report.bin", "bytes")
	if err := portableContent(t.Context(), dir, portableBinding{Export: true, ID: "old", IDs: map[string]string{"old": "old"}}); err != nil {
		t.Fatal(err)
	}
}

func TestPortableContentInactiveRecord(t *testing.T) {
	dir := t.TempDir()
	portableFixture(t, dir, sessionMetaFile, `{"version":1,"id":"old"}`)
	portableFixture(t, dir, messagesFile, `{"version":1,"messages":[]}`)
	portableFixture(t, dir, "background/bg_1/meta.json", `{"id":"bg_1","session_id":"old","status":"running","kind":"command","pid":10,"notify_on_finish":true,"url":"http://localhost:3000"}`)
	portableFixture(t, dir, "assets/a", "bytes")
	portableFixture(t, dir, "tool_calls/id/meta.json", `{"version":1,"toolCallId":"id","display":{"url":"/coddy/sessions/old/assets/a"}}`)
	b := portableBinding{ID: "new", IDs: map[string]string{"old": "new"}, FinalDir: t.TempDir()}
	if err := portableContent(t.Context(), dir, b); err != nil {
		t.Fatal(err)
	}
	task := portableReadFixture[bgtask.Snapshot](t, dir, "background/bg_1/meta.json")
	if !task.Status.Finished() || task.NotifyOnFinish || task.PID != 0 || task.URL != "" {
		t.Fatalf("active task: %+v", task)
	}
	call := portableReadFixture[ToolCallMeta](t, dir, "tool_calls/id/meta.json")
	if string(call.Display) != `{"url":"/coddy/sessions/new/assets/a"}` {
		t.Fatalf("display: %s", call.Display)
	}
	portableFixture(t, dir, "tool_calls/id/meta.json", `{"version":1,"toolCallId":"id","display":{"url":"/coddy/sessions/new/assets/%2e%2e"}}`)
	if err := portableContent(t.Context(), dir, portableBinding{Export: true, ID: "new", IDs: map[string]string{"new": "new"}}); err == nil {
		t.Fatal("accepted traversal link")
	}
}

func TestPortableContentArtifactRoutes(t *testing.T) {
	b := portableBinding{ID: "new", IDs: map[string]string{"old": "new"}}
	routes := map[string]any{"previewUrl": "/coddy/sessions/old/artifacts/abc/preview", "revealUrl": "/coddy/sessions/old/artifacts/abc/reveal", "note": "/coddy/sessions/old/artifacts/abc"}
	if err := b.toolReferences(nil, map[string]Artifact{"abc": {ID: "abc"}}, routes, 0); err != nil {
		t.Fatal(err)
	}
	if routes["previewUrl"] != "/coddy/sessions/new/artifacts/abc/preview" || routes["revealUrl"] != "/coddy/sessions/new/artifacts/abc/reveal" || routes["note"] != "/coddy/sessions/old/artifacts/abc" {
		t.Fatalf("wrong references: %v", routes)
	}
}
