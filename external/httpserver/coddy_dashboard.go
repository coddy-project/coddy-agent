//go:build http

package httpserver

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
)

// The dashboard columns. The screen shows a running turn, then background work
// that outlives it, then what waits on the reader, then a failure, then the
// rest. The rank below puts what needs the reader first, so a short page
// keeps those rows.
const (
	dashboardWaiting    = "waiting"
	dashboardWorking    = "working"
	dashboardBackground = "background"
	dashboardError      = "error"
	dashboardIdle       = "idle"
)

// dashboardStatus places a session in its column. A turn held open by a
// permission or a question prompt waits on the reader, so that wins over the
// turn it keeps active. Background work that outlives the turn has its own
// column; a turn that is still running stays with the other turns.
func dashboardStatus(turnActive bool, backgroundRunning int, permissionPending, questionPending bool, lastErrorSeq uint64) string {
	switch {
	case permissionPending || questionPending:
		return dashboardWaiting
	case turnActive:
		return dashboardWorking
	case backgroundRunning > 0:
		return dashboardBackground
	case lastErrorSeq > 0:
		return dashboardError
	default:
		return dashboardIdle
	}
}

// dashboardStatusRank is the attention order, lowest first: a prompt, a
// running turn, background work, a failure, then the rest.
func dashboardStatusRank(status string) int {
	switch status {
	case dashboardWaiting:
		return 0
	case dashboardWorking:
		return 1
	case dashboardBackground:
		return 2
	case dashboardError:
		return 3
	default:
		return 4
	}
}

// coddyDashboard handles GET /coddy/dashboard: the sessions of this server in
// their columns, newest first inside a column, with the idle column cut at the
// configured window. It reads the same scan as GET /coddy/sessions and adds
// only what a card shows.
func (s *Server) coddyDashboard(w http.ResponseWriter, r *http.Request) {
	fs := s.coddyRequireStore(w)
	if fs == nil {
		return
	}
	windowHours := config.DefaultDashboardIdleWindowHours
	if cfg := s.activeCfg(); cfg != nil && cfg.Dashboard.IdleWindowHours > 0 {
		windowHours = cfg.Dashboard.IdleWindowHours
	}
	if windowHours > config.MaxDashboardIdleWindowHours {
		windowHours = config.MaxDashboardIdleWindowHours
	}
	window := time.Duration(windowHours) * time.Hour

	snap, err := s.scanSessionList(fs, session.ListOptions{
		Archived:     session.ArchiveExclude,
		IncludeEmpty: true,
	})
	if err != nil {
		s.log.Error("coddy dashboard", "error", err)
		http.Error(w, `{"error":{"message":"list failed"}}`, http.StatusInternalServerError)
		return
	}

	now := time.Now()
	type dashboardRow struct {
		ent    map[string]interface{}
		status string
		at     time.Time
		pinned bool
	}
	rows := make([]dashboardRow, 0, len(snap.rows))
	for _, row := range snap.rows {
		dir := fs.SessionPath(row.SessionID)
		turnActive := snap.turnActive(row.SessionID)
		background := snap.backgroundRunning[row.SessionID]
		actSeq, readSeq, lastErrorSeq, _ := fs.ReadDiskActivity(row.SessionID)
		permission := session.PendingPermissionHeld(dir)
		question := QuestionPending(row.SessionID)
		status := dashboardStatus(turnActive, background, permission, question, lastErrorSeq)

		at, err := time.Parse(time.RFC3339, row.UpdatedAt)
		atKnown := err == nil
		// Only the finished column is cut: a failure stays until a later
		// successful turn clears it, as in History.
		if status == dashboardIdle && atKnown && now.Sub(at) > window {
			continue
		}

		ent := map[string]interface{}{
			"id":                row.SessionID,
			"status":            status,
			"turnActive":        turnActive,
			"backgroundRunning": background,
			"permissionPending": permission,
			"questionPending":   question,
			"unread":            actSeq > readSeq && !turnActive,
		}
		if row.Title != "" {
			ent["title"] = row.Title
		}
		if row.UpdatedAt != "" {
			ent["updatedAt"] = row.UpdatedAt
		}
		if row.CWD != "" {
			ent["cwd"] = row.CWD
		}
		if row.Model != "" {
			ent["model"] = row.Model
		}
		if row.Pinned {
			ent["pinned"] = true
		}
		if done, total := dashboardTodoProgress(dir); total > 0 {
			ent["todoDone"] = done
			ent["todoTotal"] = total
		}
		// Work is the clocks this session's own turns left, plus the turn
		// this process is still running. A turn held by another process is
		// not in that sum: its clock lives in that process.
		work := session.GenerationWorkMs(dir)
		if started, ok := s.mgr.TurnStartedAt(row.SessionID); ok {
			ent["turnStartedAt"] = started.UTC().Format(time.RFC3339)
			elapsed := now.Sub(started).Milliseconds()
			ent["turnElapsedMs"] = elapsed
			if elapsed > 0 {
				work += elapsed
			}
		}
		if work > 0 {
			ent["workMs"] = work
		}
		// The same count the session header shows: this session's own tasks,
		// system errands left out, finished ones in the total. The column
		// still uses the folded in-flight count above.
		if running, total := dashboardTaskCounts(row.SessionID, dir); total > 0 {
			ent["tasksRunning"] = running
			ent["tasksTotal"] = total
		}
		rows = append(rows, dashboardRow{ent: ent, status: status, at: at, pinned: row.Pinned})
	}

	sort.SliceStable(rows, func(i, j int) bool {
		ri, rj := dashboardStatusRank(rows[i].status), dashboardStatusRank(rows[j].status)
		if ri != rj {
			return ri < rj
		}
		// A pinned session leads its column: the operator put it forward on
		// purpose, so it outranks the newest-first order below.
		if rows[i].pinned != rows[j].pinned {
			return rows[i].pinned
		}
		return rows[i].at.After(rows[j].at)
	})

	query := r.URL.Query()
	allRows := false
	switch strings.ToLower(strings.TrimSpace(query.Get("all"))) {
	case "1", "true", "yes":
		allRows = true
	}
	sessions := make([]map[string]interface{}, 0, len(rows))
	var nextCursor interface{}
	hasMore := false
	if allRows {
		// One scan is one snapshot: the dashboard screen reads every row in
		// one answer so ids cannot shift across offset pages while it reads.
		for _, row := range rows {
			sessions = append(sessions, row.ent)
		}
	} else {
		limit, offset := parseLimitCursor(query)
		start := offset
		if start > len(rows) {
			start = len(rows)
		}
		end := start + limit
		if end > len(rows) {
			end = len(rows)
		}
		for _, row := range rows[start:end] {
			sessions = append(sessions, row.ent)
		}
		if end < len(rows) {
			nextCursor = strconv.Itoa(end)
			hasMore = true
		}
	}

	type checkout struct{ root, branch string }
	checkouts := make(map[string]checkout)
	for _, card := range sessions {
		cwd, _ := card["cwd"].(string)
		if cwd == "" {
			continue
		}
		info, seen := checkouts[cwd]
		if !seen {
			info.root, info.branch = gitws.CheckoutHead(cwd)
			checkouts[cwd] = info
		}
		if info.root != "" {
			card["repoRoot"] = info.root
		}
		if info.branch != "" {
			card["gitBranch"] = info.branch
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"object":          "coddy.dashboard",
		"generatedAt":     now.UTC().Format(time.RFC3339),
		"activeCount":     snap.activeCount,
		"idleWindowHours": windowHours,
		"nextCursor":      nextCursor,
		"hasMore":         hasMore,
		"sessions":        sessions,
	})
}

// dashboardTodoProgress counts the todo checklist of a session bundle: the
// completed entries and the total. A bundle without a checklist has none.
func dashboardTodoProgress(dir string) (done, total int) {
	b, err := os.ReadFile(filepath.Join(dir, "todos", "active.md"))
	if err != nil {
		return 0, 0
	}
	for _, entry := range todo.ParsePlanMarkdown(string(b)) {
		total++
		if entry.Status == "completed" {
			done++
		}
	}
	return done, total
}

// dashboardTaskCounts is how the session header counts background tasks: the
// session's own, system errands left out, a task still in flight in the
// running half and a finished one only in the total.
func dashboardTaskCounts(sessionID, dir string) (running, total int) {
	for _, snap := range bgtask.Default().SessionTasks(sessionID, dir) {
		if snap.SystemTask() {
			continue
		}
		total++
		if !snap.Status.Finished() {
			running++
		}
	}
	return running, total
}
