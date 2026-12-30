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
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/zip" {
		http.Error(w, errorJSON("expected application/zip"), http.StatusUnsupportedMediaType)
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
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(info)
}
