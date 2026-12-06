//go:build http

package httpserver

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/textenc"
)

func TestWorkspaceEditRoundTripAndConflicts(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "edit.txt", "one\r\ntwo\r\n")
	w := workspaceRequest(e, "GET", "text?path_rel=edit.txt&whole=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("read: %d %s", w.Code, w.Body.String())
	}
	var snapshot map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot["content"] != "one\ntwo\n" || snapshot["newline"] != "crlf" || snapshot["final_newline"] != true {
		t.Fatalf("snapshot: %v", snapshot)
	}
	req := map[string]any{"path_rel": "edit.txt", "content": "one\nchanged\n", "edit_etag": snapshot["edit_etag"], "newline": snapshot["newline"], "bom": snapshot["bom"], "final_newline": snapshot["final_newline"]}
	w = workspaceRequest(e, "PUT", "text", mustJSON(t, req), nil)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(e.cwd, "edit.txt"))
	if err != nil || string(data) != "one\r\nchanged\r\n" {
		t.Fatalf("saved %q %v", data, err)
	}
	w = workspaceRequest(e, "PUT", "text", mustJSON(t, req), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"unchanged":true`) {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	req["content"] = "different\n"
	w = workspaceRequest(e, "PUT", "text", mustJSON(t, req), nil)
	if w.Code != 409 {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
	writeInWorkspace(t, e.cwd, "edit.txt", "a\r\nb\nc")
	w = workspaceRequest(e, "GET", "text?path_rel=edit.txt&whole=1", nil, nil)
	if w.Code != 422 {
		t.Fatalf("mixed: %d %s", w.Code, w.Body.String())
	}
}

func TestWorkspaceEditRejectsLossyDecodeAndAmbiguousBOM(t *testing.T) {
	e := newChangesEnv(t)
	badUnicode := filepath.Join(e.cwd, "malformed.txt")
	if err := os.WriteFile(badUnicode, []byte{0xff, 0xfe, 0x61}, 0o600); err != nil {
		t.Fatal(err)
	}
	w := workspaceRequest(e, "GET", "text?path_rel=malformed.txt&whole=1", nil, nil)
	if w.Code != 422 {
		t.Fatalf("lossy Unicode read status %d: %s", w.Code, w.Body.String())
	}

	writeInWorkspace(t, e.cwd, "plain.txt", "plain text")
	w = workspaceRequest(e, "GET", "text?path_rel=plain.txt&whole=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("whole read: %d %s", w.Code, w.Body.String())
	}
	var snapshot map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{
		"path_rel": "plain.txt", "content": "\uFEFFplain text",
		"edit_etag": snapshot["edit_etag"], "newline": snapshot["newline"],
		"bom": snapshot["bom"], "final_newline": snapshot["final_newline"],
	}
	w = workspaceRequest(e, "PUT", "text", mustJSON(t, request), nil)
	if w.Code != 422 {
		t.Fatalf("ambiguous leading BOM status %d: %s", w.Code, w.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(e.cwd, "plain.txt"))
	if err != nil || string(data) != "plain text" {
		t.Fatalf("file changed on rejected save: %q, %v", data, err)
	}
}

func TestWorkspaceEditValidation(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "a.txt", "hello")
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{`, 400}, {`{"path_rel":"../outside","content":"x","edit_etag":"x","newline":"lf","bom":false,"final_newline":false}`, 400},
		{`{"path_rel":"missing","content":"x","edit_etag":"x","newline":"lf","bom":false,"final_newline":false}`, 404},
		{strings.Repeat(" ", workspaceEditBodyLimit+1), 413},
	} {
		w := workspaceRequest(e, "PUT", "text", []byte(tc.body), nil)
		if w.Code != tc.status {
			t.Errorf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
		}
	}
	e.srv.SetExtraAuthTokens([]string{"secret"})
	minted := workspaceRequest(e, "POST", "media-token", []byte(`{"path_rel":"a.txt"}`), map[string]string{"Authorization": "Bearer secret"})
	var token struct {
		Token string `json:"token"`
	}
	if minted.Code != 200 || json.Unmarshal(minted.Body.Bytes(), &token) != nil {
		t.Fatal("mint capability failed")
	}
	w := workspaceRequest(e, "PUT", "text?access_token="+url.QueryEscape(token.Token), []byte(`{}`), nil)
	if w.Code != 401 {
		t.Fatalf("capability authorized write: %d", w.Code)
	}
}

func TestWorkspaceEditCanChangeFinalNewline(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "ends.txt", "first\r\n")

	readSnapshot := func() map[string]any {
		w := workspaceRequest(e, "GET", "text?path_rel=ends.txt&whole=1", nil, nil)
		if w.Code != 200 {
			t.Fatalf("whole read: %d %s", w.Code, w.Body.String())
		}
		var snapshot map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	save := func(snapshot map[string]any, content string) {
		request := map[string]any{
			"path_rel": "ends.txt", "content": content,
			"edit_etag": snapshot["edit_etag"], "newline": snapshot["newline"],
			"bom": snapshot["bom"], "final_newline": snapshot["final_newline"],
		}
		w := workspaceRequest(e, "PUT", "text", mustJSON(t, request), nil)
		if w.Code != 200 {
			t.Fatalf("save %q: %d %s", content, w.Code, w.Body.String())
		}
	}

	snapshot := readSnapshot()
	save(snapshot, "first\nsecond")
	data, err := os.ReadFile(filepath.Join(e.cwd, "ends.txt"))
	if err != nil || string(data) != "first\r\nsecond" {
		t.Fatalf("save without final newline: %q, %v", data, err)
	}

	snapshot = readSnapshot()
	if snapshot["final_newline"] != false {
		t.Fatalf("snapshot after removing final newline: %v", snapshot)
	}
	save(snapshot, "first\nsecond\n")
	data, err = os.ReadFile(filepath.Join(e.cwd, "ends.txt"))
	if err != nil || string(data) != "first\r\nsecond\r\n" {
		t.Fatalf("save with final newline: %q, %v", data, err)
	}
}

func TestWorkspaceEditRejectsReadOnlyFile(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "readonly.txt", "unchanged")
	path := filepath.Join(e.cwd, "readonly.txt")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	w := workspaceRequest(e, "GET", "text?path_rel=readonly.txt&whole=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("whole read: %d %s", w.Code, w.Body.String())
	}
	var snapshot map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{
		"path_rel": "readonly.txt", "content": "changed",
		"edit_etag": snapshot["edit_etag"], "newline": snapshot["newline"],
		"bom": snapshot["bom"], "final_newline": snapshot["final_newline"],
	}
	w = workspaceRequest(e, "PUT", "text", mustJSON(t, request), nil)
	if w.Code != 403 {
		t.Fatalf("read-only save status %d: %s", w.Code, w.Body.String())
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "unchanged" {
		t.Fatalf("file changed on rejected save: %q, %v", data, err)
	}
}

func TestWorkspaceEditRejectsLoneSurrogateEscape(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "surrogate.txt", "unchanged")
	w := workspaceRequest(e, "GET", "text?path_rel=surrogate.txt&whole=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("whole read: %d %s", w.Code, w.Body.String())
	}
	var snapshot map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"path_rel":"surrogate.txt","content":"\ud800","edit_etag":%q,"newline":%q,"bom":%t,"final_newline":%t}`,
		snapshot["edit_etag"], snapshot["newline"], snapshot["bom"], snapshot["final_newline"])
	w = workspaceRequest(e, "PUT", "text", []byte(body), nil)
	if w.Code != 400 {
		t.Fatalf("lone surrogate status %d: %s", w.Code, w.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(e.cwd, "surrogate.txt"))
	if err != nil || string(data) != "unchanged" {
		t.Fatalf("file changed on rejected save: %q, %v", data, err)
	}
	body = fmt.Sprintf(`{"path_rel":"surrogate.txt","content":"\ud83d\ude00","edit_etag":%q,"newline":%q,"bom":%t,"final_newline":%t}`,
		snapshot["edit_etag"], snapshot["newline"], snapshot["bom"], snapshot["final_newline"])
	w = workspaceRequest(e, "PUT", "text", []byte(body), nil)
	if w.Code != 200 {
		t.Fatalf("valid surrogate pair status %d: %s", w.Code, w.Body.String())
	}
	data, err = os.ReadFile(filepath.Join(e.cwd, "surrogate.txt"))
	if err != nil || string(data) != "😀" {
		t.Fatalf("valid surrogate pair saved as %q, %v", data, err)
	}
}

func TestWorkspaceEditStaleETagConflictsBeforeEncoding(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "legacy.txt", "before\n")
	w := workspaceRequest(e, "GET", "text?path_rel=legacy.txt&whole=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("initial whole read: %d %s", w.Code, w.Body.String())
	}
	var original map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &original); err != nil {
		t.Fatal(err)
	}

	legacy, err := textenc.EncodeUTF8(strings.Repeat("café €\n", 16), "windows-1252", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.cwd, "legacy.txt"), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	w = workspaceRequest(e, "GET", "text?path_rel=legacy.txt&whole=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("legacy whole read: %d %s", w.Code, w.Body.String())
	}
	var current map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	charset, ok := current["charset"].(string)
	if !ok || charset == textenc.CharsetUTF8 {
		t.Fatalf("legacy charset was not detected: %v", current["charset"])
	}
	if _, err := textenc.EncodeUTF8("😀", charset, false); err == nil {
		t.Fatalf("fixture charset %q unexpectedly represents emoji", charset)
	}

	request := map[string]any{
		"path_rel": "legacy.txt", "content": "😀",
		"edit_etag": original["edit_etag"], "newline": original["newline"],
		"bom": original["bom"], "final_newline": original["final_newline"],
	}
	w = workspaceRequest(e, "PUT", "text", mustJSON(t, request), nil)
	if w.Code != 409 {
		t.Fatalf("stale save status %d: %s", w.Code, w.Body.String())
	}
}

func TestWorkspaceEditConcurrentWrites(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "edit.txt", "original")
	w := workspaceRequest(e, "GET", "text?path_rel=edit.txt&whole=1", nil, nil)
	var snap map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	bodies := make([][]byte, 2)
	for i, text := range []string{"first", "second"} {
		bodies[i] = mustJSON(t, map[string]any{"path_rel": "edit.txt", "content": text, "edit_etag": snap["edit_etag"], "newline": snap["newline"], "bom": snap["bom"], "final_newline": snap["final_newline"]})
	}
	start := make(chan struct{})
	results := make(chan int, 2)
	for _, body := range bodies {
		go func(body []byte) { <-start; results <- workspaceRequest(e, "PUT", "text", body, nil).Code }(body)
	}
	close(start)
	a, b := <-results, <-results
	if min(a, b) != 200 || max(a, b) != 409 {
		t.Fatalf("statuses: %d, %d", a, b)
	}
}

func TestWorkspaceEditRejectsUnsupportedCandidateBeforeReplace(t *testing.T) {
	e := newChangesEnv(t)
	original, err := textenc.EncodeUTF8(strings.Repeat("café €\n", 16), "windows-1252", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.cwd, "candidate.txt"), original, 0o600); err != nil {
		t.Fatal(err)
	}
	w := workspaceRequest(e, "GET", "text?path_rel=candidate.txt&whole=1", nil, nil)
	var snap map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot: %d %s", w.Code, w.Body.String())
	}
	body := mustJSON(t, map[string]any{"path_rel": "candidate.txt", "content": "ascii only", "edit_etag": snap["edit_etag"], "newline": snap["newline"], "bom": snap["bom"], "final_newline": snap["final_newline"]})
	w = workspaceRequest(e, "PUT", "text", body, nil)
	if w.Code != 422 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(e.cwd, "candidate.txt"))
	if err != nil || string(data) != string(original) {
		t.Fatalf("original changed: %q %v", data, err)
	}
}

func TestWorkspaceEditEscapedBodyLimit(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "large.txt", "original")
	w := workspaceRequest(e, "GET", "text?path_rel=large.txt&whole=1", nil, nil)
	var snap map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot: %d", w.Code)
	}
	body := fmt.Sprintf(`{"path_rel":"large.txt","content":"%s","edit_etag":%q,"newline":"lf","bom":false,"final_newline":false}`, strings.Repeat(`\u0061`, workspaceEditTextLimit), snap["edit_etag"])
	w = workspaceRequest(e, "PUT", "text", []byte(body), nil)
	if w.Code != 200 {
		t.Fatalf("escaped body: %d %s", w.Code, w.Body.String())
	}
}

func TestWorkspaceEditRejectsSymlinkParent(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "actual/file.txt", "original")
	if err := os.Symlink("actual", filepath.Join(e.cwd, "linked")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	w := workspaceRequest(e, "GET", "text?path_rel=actual/file.txt&whole=1", nil, nil)
	var snap map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot: %d", w.Code)
	}
	w = workspaceRequest(e, "GET", "text?path_rel=linked/file.txt&whole=1", nil, nil)
	if w.Code == 200 {
		t.Fatal("whole read followed parent link")
	}
	body := mustJSON(t, map[string]any{"path_rel": "linked/file.txt", "content": "changed", "edit_etag": snap["edit_etag"], "newline": snap["newline"], "bom": snap["bom"], "final_newline": snap["final_newline"]})
	w = workspaceRequest(e, "PUT", "text", body, nil)
	if w.Code == 200 {
		t.Fatal("save followed parent link")
	}
	data, err := os.ReadFile(filepath.Join(e.cwd, "actual/file.txt"))
	if err != nil || string(data) != "original" {
		t.Fatalf("file changed: %q %v", data, err)
	}
}

func TestWorkspaceEditNestedResponseKeepsPath(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "folder/note.txt", "before")
	w := workspaceRequest(e, "GET", "text?path_rel=folder/note.txt&whole=1", nil, nil)
	var snap map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot: %d %s", w.Code, w.Body.String())
	}
	body := mustJSON(t, map[string]any{"path_rel": "folder/note.txt", "content": "after", "edit_etag": snap["edit_etag"], "newline": snap["newline"], "bom": snap["bom"], "final_newline": snap["final_newline"]})
	w = workspaceRequest(e, "PUT", "text", body, nil)
	var saved map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if saved["path_rel"] != "folder/note.txt" || saved["content"] != "after" || saved["size_bytes"] != float64(5) {
		t.Fatalf("saved snapshot: %v", saved)
	}
	w = workspaceRequest(e, "GET", "text?path_rel=folder/note.txt&whole=1", nil, nil)
	var after map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &after) != nil || after["etag"] != saved["etag"] || after["edit_etag"] != saved["edit_etag"] {
		t.Fatalf("subsequent snapshot: %d %s", w.Code, w.Body.String())
	}
}

func TestWorkspaceEditDetectsReplacedParent(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "parent"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	parent, err := workspaceEntryParent(root, filepath.Join("parent", "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Close() }()
	if !workspaceEditParentMatches(root, parent, filepath.Join("parent", "file")) {
		t.Fatal("original parent did not match")
	}
	if err := os.Rename(filepath.Join(dir, "parent"), filepath.Join(dir, "old")); err != nil {
		t.Skipf("cannot rename open directory: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "parent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if workspaceEditParentMatches(root, parent, filepath.Join("parent", "file")) {
		t.Fatal("replacement parent matched")
	}
}
