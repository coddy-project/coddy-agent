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
	"strconv"
	"syscall"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func writeProjectArchiveError(w http.ResponseWriter, message string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, errorJSON(message)+"\n")
}

func projectArchiveError(w http.ResponseWriter, err error) {
	if errors.Is(err, session.ErrProjectConflict) {
		writeProjectArchiveError(w, "project archive conflicts with current state", http.StatusConflict)
		return
	}
	status, message := http.StatusInternalServerError, "archive operation failed"
	switch {
	case errors.Is(err, syscall.ENOSPC):
		status, message = http.StatusInsufficientStorage, "insufficient storage for archive"
	case errors.Is(err, session.ErrArchiveInvalid):
		status, message = http.StatusBadRequest, "invalid project archive"
	case errors.Is(err, session.ErrArchiveDestination):
		status, message = http.StatusBadRequest, "invalid archive destination"
	case errors.Is(err, os.ErrNotExist):
		status, message = http.StatusNotFound, "project not found"
	case errors.Is(err, session.ErrSessionTurnBusy):
		status, message = http.StatusConflict, "project session is busy"
	case errors.Is(err, session.ErrArchiveLimit):
		status, message = http.StatusRequestEntityTooLarge, "project archive exceeds limits"
	case errors.Is(err, session.ErrArchiveModel):
		status, message = http.StatusUnprocessableEntity, "select an available destination model"
	}
	writeProjectArchiveError(w, message, status)
}

func projectExportQuery(w http.ResponseWriter, r *http.Request) (session.ProjectExportOptions, bool, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProjectArchiveError(w, "invalid query", http.StatusBadRequest)
		return session.ProjectExportOptions{}, false, false
	}
	var opts session.ProjectExportOptions
	preview := false
	for key, values := range q {
		if len(values) != 1 {
			writeProjectArchiveError(w, "invalid query", http.StatusBadRequest)
			return opts, false, false
		}
		value := values[0]
		switch key {
		case "preview":
			if value != "1" {
				writeProjectArchiveError(w, "preview must be 1", http.StatusBadRequest)
				return opts, false, false
			}
			preview = true
		case "source":
			if value != "1" {
				writeProjectArchiveError(w, "source must be 1", http.StatusBadRequest)
				return opts, false, false
			}
			opts.Source = true
		case "dotfiles":
			if value != "1" {
				writeProjectArchiveError(w, "dotfiles must be 1", http.StatusBadRequest)
				return opts, false, false
			}
			opts.Dotfiles = true
		case "path":
			if value == "" {
				writeProjectArchiveError(w, "path must not be empty", http.StatusBadRequest)
				return opts, false, false
			}
			opts.Path = value
		case "review":
			if value == "" {
				writeProjectArchiveError(w, "review must not be empty", http.StatusBadRequest)
				return opts, false, false
			}
			opts.Review = value
		default:
			writeProjectArchiveError(w, "invalid query", http.StatusBadRequest)
			return opts, false, false
		}
	}
	return opts, preview, true
}

func projectImportQuery(w http.ResponseWriter, r *http.Request) (session.ProjectImportOptions, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProjectArchiveError(w, "invalid query", http.StatusBadRequest)
		return session.ProjectImportOptions{}, false
	}
	var opts session.ProjectImportOptions
	for key, values := range q {
		if len(values) != 1 {
			writeProjectArchiveError(w, "invalid query", http.StatusBadRequest)
			return opts, false
		}
		value := values[0]
		switch key {
		case "preview":
			if value != "1" {
				writeProjectArchiveError(w, "preview must be 1", http.StatusBadRequest)
				return opts, false
			}
			opts.Preview = true
		case "name":
			if value == "" {
				writeProjectArchiveError(w, "name must not be empty", http.StatusBadRequest)
				return opts, false
			}
			opts.Name = value
		case "model":
			if value == "" {
				writeProjectArchiveError(w, "model must not be empty", http.StatusBadRequest)
				return opts, false
			}
			opts.Model = value
		default:
			writeProjectArchiveError(w, "invalid query", http.StatusBadRequest)
			return opts, false
		}
	}
	return opts, true
}

func (s *Server) coddyProjectArchiveExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	opts, preview, ok := projectExportQuery(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if preview {
		info, err := s.mgr.ExportProjectArchive(r.Context(), id, opts, nil)
		if err != nil {
			projectArchiveError(w, err)
			return
		}
		writeProjectArchiveInfo(w, http.StatusOK, info)
		return
	}
	f, err := os.CreateTemp("", "coddy-project-export-*.zip")
	if err != nil {
		projectArchiveError(w, err)
		return
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, err = s.mgr.ExportProjectArchive(r.Context(), id, opts, f); err != nil {
		projectArchiveError(w, err)
		return
	}
	if err = f.Sync(); err != nil {
		projectArchiveError(w, err)
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		projectArchiveError(w, err)
		return
	}
	stat, err := f.Stat()
	if err != nil {
		projectArchiveError(w, err)
		return
	}
	kind := "project"
	if opts.Source {
		kind = "source"
	}
	filename := id + "." + kind + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	// Each download regenerates the archive rather than serving a stable byte representation.
	w.Header().Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, f); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) coddyProjectArchiveImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	opts, ok := projectImportQuery(w, r)
	if !ok {
		return
	}
	contentTypes := r.Header.Values("Content-Type")
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(contentTypes) != 1 || err != nil || mediaType != "application/zip" {
		writeProjectArchiveError(w, "expected application/zip", http.StatusUnsupportedMediaType)
		return
	}
	info, err := s.mgr.ImportProjectArchive(r.Context(), r.Body, opts)
	if err != nil {
		projectArchiveError(w, err)
		return
	}
	status := http.StatusCreated
	if opts.Preview {
		status = http.StatusOK
	}
	writeProjectArchiveInfo(w, status, info)
}

func writeProjectArchiveInfo(w http.ResponseWriter, status int, info session.ProjectArchiveInfo) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(info)
}
