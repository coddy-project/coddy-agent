//go:build http

package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const projectCopyPattern = "/coddy/projects/{id}/copy"

type authenticatedProjectCopyKey struct{}

func markAuthenticatedProjectCopy(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), authenticatedProjectCopyKey{}, true))
}

func (s *Server) authenticatedProjectCopyHost(r *http.Request) bool {
	cfg := s.activeCfg()
	return cfg != nil && cfg.Paths.Credentials != nil && r.Context().Value(authenticatedHostKey{}) == cfg.Paths.Credentials &&
		projectCopyLocalRequest(r) && (!isStateChanging(r) || isSameOriginRequest(r))
}

func (s *Server) registerProjectCopyRoutes() {
	s.mux.HandleFunc("GET "+projectCopyPattern, s.projectCopy)
	s.mux.HandleFunc("DELETE "+projectCopyPattern, s.projectCopy)
}

func projectCopyLocalRequest(r *http.Request) bool {
	if r.URL.RawPath != "" || !isProjectCopyPath(r.URL.Path) {
		return false
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() || !arrivedOnLoopback(r) || !isLocalHostName(hostName(r.Host)) {
		return false
	}
	for k := range r.Header {
		k = strings.ToLower(k)
		if k == "forwarded" || strings.HasPrefix(k, "x-forwarded-") || k == "x-real-ip" || k == "x-coddy-remote" {
			return false
		}
	}
	return true
}

func isProjectCopyPath(p string) bool {
	rest, ok := strings.CutPrefix(p, "/coddy/projects/")
	id, action, found := strings.Cut(rest, "/")
	return ok && found && id != "" && action == "copy"
}

func projectCopyForgetRevision(raw string) (string, bool) {
	q, err := url.ParseQuery(raw)
	if err != nil || len(q) != 2 || len(q["revision"]) != 1 || len(q["confirm"]) != 1 || q.Get("confirm") != "forget" {
		return "", false
	}
	revision := q.Get("revision")
	return revision, revision != "" && len(revision) <= 128
}

func (s *Server) projectCopy(w http.ResponseWriter, r *http.Request) {
	if !projectCopyLocalRequest(r) {
		http.NotFound(w, r)
		return
	}
	if r.Context().Value(authenticatedProjectCopyKey{}) != true || s.mgr == nil ||
		(r.Method != http.MethodGet && r.Method != http.MethodDelete) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	if r.Method == http.MethodDelete {
		revision, ok := projectCopyForgetRevision(r.URL.RawQuery)
		if !ok {
			http.Error(w, "forget confirmation and a revision are required", http.StatusBadRequest)
			return
		}
		if err := s.mgr.ForgetProjectCopy(r.Context(), id, revision); err != nil {
			projectCopyError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	preview, err := s.mgr.PreviewProjectCopy(r.Context(), id)
	if err != nil {
		projectCopyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func projectCopyError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, session.ErrProjectCopyUnmanaged) || errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	http.Error(w, "project copy or revision could not be verified", http.StatusConflict)
}

func mergeProjectCopyOpenAPI(doc map[string]any) {
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		return
	}
	response := func(description string) map[string]any { return map[string]any{"description": description} }
	properties := map[string]any{"revision": map[string]any{"type": "string"}, "location": map[string]any{"type": "string"}}
	for _, field := range []string{"roots", "files", "bytes", "chats", "shared"} {
		properties[field] = map[string]any{"type": "integer", "minimum": 0}
	}
	inventory := response("Copy inventory and references")
	inventory["content"] = map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": properties, "required": []string{"revision", "roots", "files", "bytes", "chats", "shared", "location"}}}}
	id := map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}
	refused := response("Origin refused")
	paths[projectCopyPattern] = map[string]any{
		"get": map[string]any{
			"operationId": "coddyProjectCopyPreview",
			"summary":     "Preview a local restored project copy",
			"parameters":  []any{id},
			"responses":   map[string]any{"200": inventory, "401": response("Authentication required"), "403": refused, "404": response("Copy unavailable"), "409": response("Copy could not be verified")},
		},
		"delete": map[string]any{
			"operationId": "coddyProjectCopyForget",
			"summary":     "Forget a saved local restored project entry; keep files and chats",
			"parameters": []any{id,
				map[string]any{"name": "revision", "in": "query", "required": true, "schema": map[string]any{"type": "string"}},
				map[string]any{"name": "confirm", "in": "query", "required": true, "schema": map[string]any{"type": "string", "enum": []string{"forget"}}},
			},
			"responses": map[string]any{"204": response("Saved entry forgotten"), "400": response("Explicit confirmation and revision required"), "401": response("Authentication required"), "403": refused, "404": response("Copy unavailable"), "409": response("Copy or revision could not be verified")},
		},
	}
}
