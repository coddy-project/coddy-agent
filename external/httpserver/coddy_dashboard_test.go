//go:build http

package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestDashboardStatusPriority holds the column order: the reader's attention
// first, then work, then a failure, then the rest.
func TestDashboardStatusPriority(t *testing.T) {
	for _, tc := range []struct {
		name       string
		turnActive bool
		background int
		permission bool
		question   bool
		lastError  uint64
		want       string
	}{
		{"finished", false, 0, false, false, 0, dashboardIdle},
		{"failed", false, 0, false, false, 2, dashboardError},
		{"turn running", true, 0, false, false, 0, dashboardWorking},
		{"turn stays working beside background work", true, 2, false, false, 0, dashboardWorking},
		{"background work", false, 2, false, false, 0, dashboardBackground},
		{"permission waits", true, 0, true, false, 0, dashboardWaiting},
		{"question waits", true, 1, false, true, 0, dashboardWaiting},
		{"permission wins over background work", false, 2, true, false, 0, dashboardWaiting},
		{"waiting wins over an old failure", false, 0, true, false, 3, dashboardWaiting},
		{"work wins over an old failure", true, 0, false, false, 3, dashboardWorking},
		{"background wins over an old failure", false, 1, false, false, 3, dashboardBackground},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := dashboardStatus(tc.turnActive, tc.background > 0, tc.permission, tc.question, tc.lastError)
			if got != tc.want {
				t.Fatalf("status = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDashboardListsRootSessionsWithinTheIdleWindow reads the real handler: a
// subagent is never a card of its own, a finished session older than the window
// drops out, the unread flag and the todo progress are on the row, and the
// limit pages the sorted listing.
func TestDashboardListsRootSessionsWithinTheIdleWindow(t *testing.T) {
	_, srv, root := testHTTPServerPersist(t)
	write := func(rel string, meta map[string]interface{}) {
		t.Helper()
		dir := filepath.Join(root, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		meta["version"] = 1
		meta["id"] = filepath.Base(rel)
		// An empty fixture stays listed only when it is pinned: the listing
		// drops a conversation nobody wrote in otherwise.
		if _, set := meta["pinned"]; !set {
			meta["pinned"] = true
		}
		b, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "session.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ago := func(d time.Duration) string { return time.Now().UTC().Add(-d).Format(time.RFC3339) }
	write("sess_unread", map[string]interface{}{
		"updatedAt":       ago(10 * time.Minute),
		"activitySeq":     5,
		"readActivitySeq": 0,
	})
	write("sess_recent", map[string]interface{}{"updatedAt": ago(time.Hour)})
	// Newer than both pinned sessions, yet unpinned: it must still come after
	// them in its column.
	write("sess_plain", map[string]interface{}{"updatedAt": ago(2 * time.Minute), "pinned": false})
	if err := os.WriteFile(filepath.Join(root, "sess_plain", "messages.json"), []byte(`{"version":1,"messages":[{"role":"user","content":"hi"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	write("sess_old", map[string]interface{}{"updatedAt": ago(48 * time.Hour)})
	write(filepath.Join("sess_unread", "subagents", "sess_child"), map[string]interface{}{
		"updatedAt":   ago(5 * time.Minute),
		"subagentRun": true,
	})
	todos := filepath.Join(root, "sess_unread", "todos")
	if err := os.MkdirAll(todos, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(todos, "active.md"), []byte("- [x] one\n- [ ] two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sess_unread", "ui_log.json"), []byte(`{"version":1,"entries":[
		{"id":"a","generation":{"elapsedMs":90000}},
		{"id":"b","generation":{"elapsedMs":30000}},
		{"id":"n","level":"notice","message":"no clock"}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTask := func(id string, body string) {
		t.Helper()
		dir := filepath.Join(root, "sess_unread", "background", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeTask("bg_1", `{"id":"bg_1","session_id":"sess_unread","kind":"command","status":"succeeded","label":"one"}`)
	writeTask("bg_2", `{"id":"bg_2","session_id":"sess_unread","kind":"command","status":"succeeded","label":"two"}`)
	writeTask("bg_sys", `{"id":"bg_sys","session_id":"sess_unread","kind":"agent","status":"running","label":"goal","agent":{"name":"goal","system":true}}`)

	read := func(query string) (ids []string, byID map[string]map[string]interface{}) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/dashboard"+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Sessions []map[string]interface{} `json:"sessions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		byID = make(map[string]map[string]interface{}, len(body.Sessions))
		for _, row := range body.Sessions {
			id, _ := row["id"].(string)
			ids = append(ids, id)
			byID[id] = row
		}
		return ids, byID
	}

	ids, rows := read("")
	if len(ids) != 3 || ids[0] != "sess_unread" || ids[1] != "sess_recent" || ids[2] != "sess_plain" {
		t.Fatalf("listed %v, want the pinned sessions first (newest first) and the unpinned one after them", ids)
	}
	unread := rows["sess_unread"]
	if unread["status"] != dashboardIdle || unread["unread"] != true {
		t.Fatalf("sess_unread row = %v", unread)
	}
	if unread["todoDone"] != float64(1) || unread["todoTotal"] != float64(2) {
		t.Fatalf("todo progress = %v/%v, want 1/2", unread["todoDone"], unread["todoTotal"])
	}
	if unread["workMs"] != float64(120_000) {
		t.Fatalf("workMs = %v, want 120000", unread["workMs"])
	}
	if unread["tasksRunning"] != float64(0) || unread["tasksTotal"] != float64(2) {
		t.Fatalf("tasks = %v/%v, want 0 running of 2, system task left out", unread["tasksRunning"], unread["tasksTotal"])
	}
	if _, ok := rows["sess_recent"]["workMs"]; ok {
		t.Fatalf("sess_recent has no recorded work, got %v", rows["sess_recent"]["workMs"])
	}
	if _, ok := rows["sess_recent"]["tasksTotal"]; ok {
		t.Fatalf("sess_recent has no tasks, got %v", rows["sess_recent"]["tasksTotal"])
	}

	if got, _ := read("?limit=1"); len(got) != 1 || got[0] != "sess_unread" {
		t.Fatalf("limited listing = %v, want just sess_unread", got)
	}
	if got, _ := read("?limit=1&cursor=1"); len(got) != 1 || got[0] != "sess_recent" {
		t.Fatalf("second page = %v, want just sess_recent", got)
	}
	if got, _ := read("?all=true&limit=1"); len(got) != 3 || got[0] != "sess_unread" || got[1] != "sess_recent" || got[2] != "sess_plain" {
		t.Fatalf("all=true listing = %v, want every session in one snapshot", got)
	}
}

func TestDashboardGitBranchReflectsCurrentHEAD(t *testing.T) {
	_, srv, sessionRoot := testHTTPServerPersist(t)
	cwd := t.TempDir()
	gitDir := filepath.Join(cwd, ".git")
	for _, dir := range []string{filepath.Join(gitDir, "objects"), filepath.Join(gitDir, "refs"), filepath.Join(sessionRoot, "sess_branch")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	meta, err := json.Marshal(map[string]interface{}{
		"version": 1, "id": "sess_branch", "pinned": true, "cwd": cwd,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionRoot, "sess_branch", "session.json"), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ head, branch string }{
		{"ref: refs/heads/main\n", "main"},
		{"ref: refs/heads/feature/next\n", "feature/next"},
		{"1234567890123456789012345678901234567890\n", ""},
	} {
		if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(tc.head), 0o644); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/dashboard", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Sessions []map[string]interface{} `json:"sessions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Sessions) != 1 || body.Sessions[0]["id"] != "sess_branch" {
			t.Fatalf("sessions = %v, want sess_branch", body.Sessions)
		}
		got, present := body.Sessions[0]["gitBranch"]
		if tc.branch == "" {
			if present {
				t.Fatalf("detached HEAD returned gitBranch = %v, want field omitted", got)
			}
		} else if got != tc.branch {
			t.Fatalf("gitBranch = %v, want %q", got, tc.branch)
		}
	}
}
