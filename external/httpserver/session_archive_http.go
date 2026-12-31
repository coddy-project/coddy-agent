//go:build http

package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func archiveError(w http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "archive operation failed"
	switch {
	case errors.Is(err, syscall.ENOSPC):
		status, message = http.StatusInsufficientStorage, "insufficient storage for archive"
	case errors.Is(err, session.ErrArchiveInvalid):
		status, message = http.StatusBadRequest, "invalid session archive"
	case errors.Is(err, session.ErrArchiveDestination):
		status, message = http.StatusBadRequest, "invalid archive destination"
	case errors.Is(err, os.ErrNotExist):
		status, message = http.StatusNotFound, "session not found"
	case errors.Is(err, session.ErrSessionTurnBusy):
		status, message = http.StatusConflict, "session is busy"
	case errors.Is(err, session.ErrArchiveLimit):
		status, message = http.StatusRequestEntityTooLarge, "session archive exceeds limits"
	case errors.Is(err, session.ErrArchiveModel):
		status, message = http.StatusUnprocessableEntity, "select an available destination model"
	}
	http.Error(w, errorJSON(message), status)
}

func archivePreview(w http.ResponseWriter, r *http.Request, importing bool) (bool, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, errorJSON("invalid query"), http.StatusBadRequest)
		return false, false
	}
	for key, values := range q {
		allowed := key == "preview" || (importing && (key == "cwd" || key == "projectId" || key == "model"))
		if len(values) != 1 || !allowed {
			http.Error(w, errorJSON("invalid query"), http.StatusBadRequest)
			return false, false
		}
	}
	values, present := q["preview"]
	if !present {
		return false, true
	}
	if len(values) != 1 || values[0] != "1" {
		http.Error(w, errorJSON("preview must be 1"), http.StatusBadRequest)
		return false, false
	}
	return true, true
}

func (s *Server) coddySessionArchiveExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	preview, ok := archivePreview(w, r, false)
	if !ok {
		return
	}
	if preview {
		info, err := s.mgr.ExportSessionArchive(r.Context(), r.PathValue("id"), nil)
		if err != nil {
			archiveError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
		return
	}
	f, err := os.CreateTemp("", "coddy-session-export-*.zip")
	if err != nil {
		archiveError(w, err)
		return
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, err = s.mgr.ExportSessionArchive(r.Context(), r.PathValue("id"), f); err != nil {
		archiveError(w, err)
		return
	}
	if err = f.Sync(); err != nil {
		archiveError(w, err)
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		archiveError(w, err)
		return
	}
	stat, err := f.Stat()
	if err != nil {
		archiveError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	filename := r.PathValue("id") + ".zip"
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	http.ServeContent(w, r, filename, stat.ModTime(), f)
}

func (s *Server) coddySessionArchiveImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	preview, ok := archivePreview(w, r, true)
	if !ok {
		return
	}
	if !archiveZipContentType(w, r) {
		return
	}
	q := r.URL.Query()
	cwd := q.Get("cwd")
	if cwd == "" {
		cwd = s.defaultCWD
	}
	if !filepath.IsAbs(cwd) {
		http.Error(w, errorJSON("destination cwd must be absolute"), http.StatusBadRequest)
		return
	}
	validationRequest := r.Clone(r.Context())
	validationRequest.Header.Del("X-Coddy-Session-ID")
	validationRequest.URL.RawQuery = url.Values{"cwd": {cwd}}.Encode()
	cwd, ok = s.resolveListingCWD(w, validationRequest)
	if !ok {
		return
	}
	var group *workspace.Group
	if id := q.Get("projectId"); id != "" {
		g, err := workspace.LoadForEdit(s.mgr.Cfg().Paths.Home, cwd)
		if err != nil || g.Revision == "" || workspace.ProjectID(cwd, g) != id {
			http.Error(w, errorJSON("destination project not found or unavailable"), http.StatusBadRequest)
			return
		}
		group = &g
	}
	cfg := s.mgr.Cfg()
	chatModels := cfg.ChatModels()
	models := make([]string, 0, len(chatModels))
	for _, model := range chatModels {
		models = append(models, model.Model)
	}
	dest := session.ArchiveDestination{Preview: preview, CWD: cwd, Group: group, Model: strings.TrimSpace(q.Get("model")), Models: models}
	info, err := s.mgr.ImportSessionArchive(r.Context(), r.Body, dest)
	if err != nil {
		archiveError(w, err)
		return
	}
	status := http.StatusCreated
	if dest.Preview {
		status = http.StatusOK
	}
	writeArchiveInfo(w, status, info)
}

// coddySessionArchiveAction is the console transport for the two
// explicit archive actions. It is deliberately separate from POST
// /coddy/sessions/import: that endpoint only creates a new chat, while this
// one either appends to the root chat named in the path or uses that chat as
// the scope for a separately restored copy.
func (s *Server) coddySessionArchiveAction(w http.ResponseWriter, r *http.Request) {
	id, action, project, fresh, ok := parseSessionArchiveAction(w, r)
	if !ok {
		return
	}
	var info session.ArchiveInfo
	var err error
	if fresh {
		if s.archiveSessionExists(id) {
			http.Error(w, errorJSON("session already exists"), http.StatusConflict)
			return
		}
		cwd := s.defaultCWD
		if local, _ := r.Context().Value(localConsoleCWDKey{}).(string); local != "" {
			// Only the process-private IPC listener installs this value, after
			// authenticating its per-home owner. It is the console's launch cwd.
			cwd = local
		}
		switch action {
		case "merge":
			info, err = s.mgr.MergeNewSessionArchive(r.Context(), id, cwd, r.URL.Query().Get("mode"), r.URL.Query().Get("model"), r.Body)
		case "restore":
			var dest session.ArchiveDestination
			dest, err = s.mgr.ArchiveImportDestination(r.Context(), cwd, project)
			if err == nil {
				info, err = s.mgr.ImportSessionArchive(r.Context(), r.Body, dest)
			}
		}
	} else if action == "restore" {
		info, err = s.mgr.RestoreSessionArchive(r.Context(), id, project, r.Body)
	} else {
		info, err = s.mgr.MergeSessionArchive(r.Context(), id, r.Body)
	}
	if err != nil {
		archiveError(w, err)
		return
	}
	status := http.StatusOK
	if action == "restore" {
		status = http.StatusCreated
	}
	writeArchiveInfo(w, status, info)
}

func parseSessionArchiveAction(w http.ResponseWriter, r *http.Request) (id, action, project string, fresh, ok bool) {
	reject := func(message string) {
		http.Error(w, errorJSON(message), http.StatusBadRequest)
	}
	id = r.PathValue("id")
	if err := session.ValidateFolderSessionID(id); err != nil {
		reject("invalid archive target session")
		return "", "", "", false, false
	}
	if !archiveZipContentType(w, r) {
		return "", "", "", false, false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		reject("invalid archive import query")
		return "", "", "", false, false
	}
	for key, values := range query {
		if len(values) != 1 {
			reject("invalid archive import query")
			return "", "", "", false, false
		}
		switch key {
		case "action", "project", "fresh", "mode", "model":
		default:
			reject("invalid archive import query")
			return "", "", "", false, false
		}
	}
	actions := query["action"]
	if len(actions) != 1 || (actions[0] != "merge" && actions[0] != "restore") {
		reject("explicit archive action required")
		return "", "", "", false, false
	}
	action = actions[0]
	project = query.Get("project")
	if action == "merge" && query.Has("project") || action == "restore" && strings.TrimSpace(project) == "" {
		reject("invalid archive action query")
		return "", "", "", false, false
	}
	if values, present := query["fresh"]; present {
		if len(values) != 1 || values[0] != "1" {
			reject("invalid archive fresh marker")
			return "", "", "", false, false
		}
		fresh = true
	}
	for _, key := range []string{"mode", "model"} {
		if query.Has(key) && (action != "merge" || !fresh || strings.TrimSpace(query.Get(key)) == "") {
			reject("invalid archive action query")
			return "", "", "", false, false
		}
	}
	return id, action, project, fresh, true
}

func archiveZipContentType(w http.ResponseWriter, r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/zip" {
		http.Error(w, errorJSON("expected application/zip"), http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

func (s *Server) archiveSessionExists(id string) bool {
	if s == nil || s.mgr == nil {
		return false
	}
	if s.mgr.SessionByID(id) != nil {
		return true
	}
	store := s.mgr.FileStore()
	if store == nil || store.Root == "" {
		return false
	}
	if store.HasPersistedSnapshot(id) {
		return true
	}
	// A damaged or partially written bundle still owns its id: fresh=1 must
	// never overwrite it just because session.json cannot be read. os.Root
	// keeps the lookup inside the store even though id was already validated.
	root, err := os.OpenRoot(store.Root)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	_, err = root.Lstat(id)
	return err == nil
}

func writeArchiveInfo(w http.ResponseWriter, status int, info session.ArchiveInfo) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(info)
}
