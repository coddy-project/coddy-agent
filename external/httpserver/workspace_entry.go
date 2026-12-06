//go:build http

package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type workspaceEntryRequest struct {
	Action  string `json:"action"`
	Kind    string `json:"kind"`
	Path    string `json:"path_rel"`
	NewName string `json:"new_name"`
}

func workspaceEntryNameValid(name string) bool {
	normalized, err := session.NormalizeWorkspaceRelativePath(name)
	if err != nil || normalized != name || strings.TrimSpace(name) != name || name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:<>"|?*`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || !utf8.ValidString(name) || !filepath.IsLocal(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	switch strings.ToLower(name) {
	case ".git", ".coddy", ".hg", ".svn":
		return false
	}
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false
	}
	return true
}

// Open each component relative to the preceding root and compare the opened
// directory to its lstat, rejecting links and replacements during traversal.
func workspaceEntryParent(root *os.Root, rel string) (*os.Root, error) {
	parent := filepath.Dir(rel)
	current, err := root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if parent == "." {
		return current, nil
	}
	for _, part := range strings.Split(parent, string(filepath.Separator)) {
		before, err := current.Lstat(part)
		if err != nil {
			_ = current.Close()
			return nil, err
		}
		if !before.IsDir() {
			_ = current.Close()
			return nil, fs.ErrPermission
		}
		next, err := current.OpenRoot(part)
		if err != nil {
			_ = current.Close()
			return nil, err
		}
		opened, err := next.Stat(".")
		after, e := current.Lstat(part)
		_ = current.Close()
		if err != nil || e != nil || !after.IsDir() || !os.SameFile(before, opened) || !os.SameFile(before, after) {
			_ = next.Close()
			return nil, fs.ErrPermission
		}
		current = next
	}
	return current, nil
}

func (s *Server) workspaceEntryPost(w http.ResponseWriter, r *http.Request) {
	if _, present, _ := workspaceRawAccessToken(r.URL.RawQuery); present {
		writeSubagentsError(w, 401, "operator authentication required")
		return
	}
	if _, ok := r.Context().Value(workspaceCapabilityContextKey{}).(string); ok {
		writeSubagentsError(w, 401, "operator authentication required")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 16385))
	if err != nil || len(body) > 16384 || !utf8.Valid(body) {
		writeSubagentsError(w, 400, "invalid entry request")
		return
	}
	var req workspaceEntryRequest
	if json.Unmarshal(body, &req) != nil || (req.Action != "create" && req.Action != "rename" && req.Action != "delete") || (req.Kind != "file" && req.Kind != "directory") || (req.Action != "rename" && req.NewName != "") {
		writeSubagentsError(w, 400, "invalid entry request")
		return
	}
	if strings.IndexFunc(req.Path, unicode.IsControl) >= 0 || strings.TrimSpace(req.Path) != req.Path {
		writeSubagentsError(w, 400, "invalid workspace path")
		return
	}
	rel, err := session.NormalizeWorkspaceRelativePath(req.Path)
	if err != nil || rel == "" || !filepath.IsLocal(rel) || strings.Contains(req.Path, `\`) {
		writeSubagentsError(w, 400, "invalid workspace path")
		return
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if !workspaceEntryNameValid(part) {
			writeSubagentsError(w, 400, "invalid or reserved name")
			return
		}
	}
	if req.Action == "rename" && !workspaceEntryNameValid(req.NewName) {
		writeSubagentsError(w, 400, "invalid or reserved name")
		return
	}
	st := s.coddyEnsureLoaded(w, r, r.PathValue("id"))
	if st == nil {
		return
	}
	root, err := os.OpenRoot(st.GetCWD())
	if err != nil {
		writeSubagentsError(w, 404, "workspace unavailable")
		return
	}
	defer func() { _ = root.Close() }()
	workspaceEditMu.Lock()
	defer workspaceEditMu.Unlock()
	parent, err := workspaceEntryParent(root, rel)
	if err != nil {
		writeSubagentsError(w, 404, "parent directory unavailable")
		return
	}
	defer func() { _ = parent.Close() }()
	name := filepath.Base(rel)
	if req.Action == "create" {
		if req.Kind == "directory" {
			err = parent.Mkdir(name, 0o755)
		} else {
			var f *os.File
			f, err = parent.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
			if err == nil {
				err = f.Close()
			}
		}
	} else {
		var info fs.FileInfo
		info, err = parent.Lstat(name)
		if err == nil && workspaceEntryKind(info) != req.Kind {
			writeSubagentsError(w, 400, "entry kind mismatch")
			return
		}
		if err == nil && req.Kind == "file" {
			_, status := workspaceSnapshotRead(parent, name)
			if status != 0 {
				writeSubagentsError(w, status, "file is not supported editable text")
				return
			}
		}
		if err == nil {
			latest, e := parent.Lstat(name)
			if e != nil || !os.SameFile(info, latest) || workspaceEntryKind(latest) != req.Kind {
				writeSubagentsError(w, 409, "entry changed")
				return
			}
		}
		if err == nil && req.Action == "delete" {
			err = parent.Remove(name)
		}
		if err == nil && req.Action == "rename" {
			err = workspaceRenameExclusive(parent, name, req.NewName)
		}
	}
	if err != nil {
		status := 500
		switch {
		case errors.Is(err, errWorkspaceRenameUnsupported):
			status = 501
		case errors.Is(err, fs.ErrExist):
			status = 409
		case errors.Is(err, fs.ErrNotExist):
			status = 404
		case errors.Is(err, fs.ErrPermission):
			status = 403
		default:
			if req.Action == "delete" && req.Kind == "directory" {
				status = 409
			}
		}
		writeSubagentsError(w, status, "entry operation failed")
		return
	}
	result := rel
	if req.Action == "rename" {
		result = filepath.Join(filepath.Dir(rel), req.NewName)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "path_rel": filepath.ToSlash(result), "kind": req.Kind})
}
