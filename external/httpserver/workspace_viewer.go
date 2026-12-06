//go:build http

package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/textenc"
)

const workspaceRawPattern = "GET /coddy/sessions/{id}/workspace/raw"
const workspaceMediaTTL = time.Hour

func (s *Server) registerWorkspaceViewerRoutes() {
	s.mux.HandleFunc("GET /coddy/sessions/{id}/workspace/tree", s.workspaceTree)
	s.mux.HandleFunc(workspaceRawPattern, s.workspaceRaw)
	s.mux.HandleFunc("GET /coddy/sessions/{id}/workspace/text", s.workspaceText)
	s.mux.HandleFunc("PUT /coddy/sessions/{id}/workspace/text", s.workspaceTextPut)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/workspace/entry", s.workspaceEntryPost)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/workspace/media-token", s.workspaceMediaToken)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/workspace/stat", s.workspaceStat)
}

// Navigation filters are convenience, not access control: an authenticated
// operator may explicitly read a hidden file. Root confines every operation.
func (s *Server) workspaceRoot(w http.ResponseWriter, r *http.Request) (*os.Root, string) {
	st := s.coddyEnsureLoaded(w, r, r.PathValue("id"))
	if st == nil {
		return nil, ""
	}
	if bound, ok := r.Context().Value(workspaceCapabilityContextKey{}).(string); ok && bound != workspaceIdentity(st.GetCWD()) {
		writeSubagentsError(w, 401, "workspace capability no longer applies")
		return nil, ""
	}
	rel, err := session.NormalizeWorkspaceRelativePath(r.URL.Query().Get("path_rel"))
	if err != nil || (rel != "" && !filepath.IsLocal(rel)) {
		writeSubagentsError(w, 400, "invalid workspace path")
		return nil, ""
	}
	root, err := os.OpenRoot(st.GetCWD())
	if err != nil {
		writeSubagentsError(w, 404, "workspace unavailable")
		return nil, ""
	}
	return root, rel
}

type workspaceEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path_rel"`
	Kind    string    `json:"kind"`
	Size    int64     `json:"size_bytes"`
	ModTime time.Time `json:"mod_time"`
}

func (s *Server) workspaceTree(w http.ResponseWriter, r *http.Request) {
	root, rel := s.workspaceRoot(w, r)
	if root == nil {
		return
	}
	defer func() { _ = root.Close() }()
	if rel == "" {
		rel = "."
	}
	info, err := root.Lstat(rel)
	if err != nil || !info.IsDir() {
		writeSubagentsError(w, 404, "directory unavailable")
		return
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|workspaceNonblockFlag, 0)
	if err != nil {
		writeSubagentsError(w, 404, "directory unavailable")
		return
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
		writeSubagentsError(w, 404, "directory changed while opening")
		return
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		writeSubagentsError(w, 500, "directory could not be read")
		return
	}
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, err = strconv.Atoi(v)
		if err != nil || limit < 1 || limit > 1000 {
			writeSubagentsError(w, 400, "limit must be between 1 and 1000")
			return
		}
	}
	afterGroup, afterName, ok := parseTreeCursor(r.URL.Query().Get("cursor"))
	if !ok {
		writeSubagentsError(w, 400, "invalid cursor")
		return
	}
	hidden := r.URL.Query().Get("include_hidden") == "1"
	// Folders first, then everything else, each group by name: the order a file
	// tree reads in. A page may end anywhere in it, so the cursor names the
	// group of its last row as well as the name.
	sort.Slice(entries, func(i, j int) bool {
		gi, gj := treeGroup(entries[i]), treeGroup(entries[j])
		if gi != gj {
			return gi < gj
		}
		return entries[i].Name() < entries[j].Name()
	})
	rows := make([]workspaceEntry, 0, limit)
	hasMore := false
	lastGroup := byte(0)
	for _, e := range entries {
		name := e.Name()
		group := treeGroup(e)
		if afterGroup != 0 && (group < afterGroup || (group == afterGroup && name <= afterName)) {
			continue
		}
		if !utf8.ValidString(name) || (!hidden && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor")) {
			continue
		}
		if len(rows) == limit {
			hasMore = true
			break
		}
		lastGroup = group
		p := filepath.Join(rel, name)
		info, err := root.Lstat(p)
		if err != nil {
			continue
		}
		kind, size := workspaceEntryKind(info), info.Size()
		if kind == "directory" {
			size = 0
		}
		rows = append(rows, workspaceEntry{name, filepath.ToSlash(p), kind, size, info.ModTime().UTC()})
	}
	next := ""
	if hasMore {
		next = string(lastGroup) + "/" + rows[len(rows)-1].Name
	}
	writeJSON(w, 200, map[string]any{"entries": rows, "next_cursor": next, "has_more": hasMore})
}

// workspaceEntryKind names what an Lstat found, the way the tree lists it: a
// link is a link whatever it points at, since the viewer never follows one.
func workspaceEntryKind(info fs.FileInfo) string {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return "symlink"
	case info.IsDir():
		return "directory"
	case !info.Mode().IsRegular():
		return "special"
	}
	return "file"
}

// workspaceStatMaxPaths bounds one stat request: an answer names a handful of
// files, and the page of a long transcript a few dozen.
const workspaceStatMaxPaths = 256

// workspaceStat tells the chat which of the paths its answers name are
// entries of the session's workspace, and of what kind, so that only a file
// the Files window can open is drawn as a link to it. Each entry carries the
// path as it was asked, which is what the client matches. A path that leaves
// the workspace, is malformed or names nothing is left out rather than
// failing the batch: it is simply not a file of this workspace.
func (s *Server) workspaceStat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req) != nil {
		writeSubagentsError(w, 400, "invalid stat request")
		return
	}
	if len(req.Paths) > workspaceStatMaxPaths {
		writeSubagentsError(w, 400, fmt.Sprintf("at most %d paths per request", workspaceStatMaxPaths))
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
	entries := make([]map[string]string, 0, len(req.Paths))
	seen := make(map[string]bool, len(req.Paths))
	for _, asked := range req.Paths {
		if seen[asked] {
			continue
		}
		seen[asked] = true
		rel, err := session.NormalizeWorkspaceRelativePath(asked)
		if err != nil || rel == "" || !filepath.IsLocal(rel) {
			continue
		}
		info, err := root.Lstat(rel)
		if err != nil {
			continue
		}
		entries = append(entries, map[string]string{"path_rel": asked, "kind": workspaceEntryKind(info)})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"object": "coddy.workspace_stat", "entries": entries})
}

// treeGroup sorts a directory entry into the listing's groups: 'd' for a
// folder, 'f' for everything else (a link to a folder included: it is not
// followed, so it is not a folder of this tree).
func treeGroup(e fs.DirEntry) byte {
	if e.IsDir() {
		return 'd'
	}
	return 'f'
}

// parseTreeCursor reads a next_cursor back: the group of the last row listed,
// a slash, and its name. A slash cannot be part of a name, so the first one is
// the separator. An empty cursor starts at the top (group 0).
func parseTreeCursor(cursor string) (byte, string, bool) {
	if cursor == "" {
		return 0, "", true
	}
	if len(cursor) < 3 || cursor[1] != '/' || (cursor[0] != 'd' && cursor[0] != 'f') {
		return 0, "", false
	}
	return cursor[0], cursor[2:], true
}

func workspaceETag(rel string, info fs.FileInfo) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d", rel, info.Size(), info.ModTime().UnixNano())))
	return `W/"` + hex.EncodeToString(sum[:]) + `"`
}

func openWorkspaceFile(root *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	if rel == "" {
		return nil, nil, fs.ErrNotExist
	}
	// Nonblocking Open also covers a regular file replaced by a FIFO after Lstat.
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fs.ErrPermission
	}
	before := info
	f, err := root.OpenFile(rel, os.O_RDONLY|workspaceNonblockFlag, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		_ = f.Close()
		return nil, nil, fs.ErrPermission
	}
	return f, info, nil
}

// Inline types are fixed across platforms and checked against the bytes. HTML
// and SVG always download; a filename alone never grants an inline renderer.
func workspaceInlineType(rel string, head []byte) string {
	ext := strings.ToLower(filepath.Ext(rel))
	types := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac", ".pdf": "application/pdf", ".txt": "text/plain; charset=utf-8"}
	want := types[ext]
	got := http.DetectContentType(head)
	if want == got {
		return want
	}
	if ext == ".wav" && got == "audio/wave" {
		return want
	}
	if ext == ".flac" && bytesPrefix(head, "fLaC") {
		return want
	}
	if ext == ".avif" && len(head) >= 12 && string(head[4:8]) == "ftyp" && (string(head[8:12]) == "avif" || string(head[8:12]) == "avis") {
		return want
	}
	return "application/octet-stream"
}
func bytesPrefix(data []byte, prefix string) bool {
	return len(data) >= len(prefix) && string(data[:len(prefix)]) == prefix
}

func (s *Server) workspaceRaw(w http.ResponseWriter, r *http.Request) {
	root, rel := s.workspaceRoot(w, r)
	if root == nil {
		return
	}
	defer func() { _ = root.Close() }()
	f, info, err := openWorkspaceFile(root, rel)
	if err != nil {
		writeSubagentsError(w, 404, "regular file unavailable")
		return
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		writeSubagentsError(w, 500, "file could not be read")
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		writeSubagentsError(w, 500, "file could not be read")
		return
	}
	ct := workspaceInlineType(rel, head[:n])
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" || ct == "application/octet-stream" {
		disposition = "attachment"
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filepath.Base(rel)}))
	w.Header().Set("ETag", workspaceETag(filepath.Join(root.Name(), rel), info))
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	http.ServeContent(w, r, filepath.Base(rel), info.ModTime(), f)
}

func (s *Server) workspaceText(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("whole") == "1" {
		s.workspaceTextWhole(w, r)
		return
	}
	root, rel := s.workspaceRoot(w, r)
	if root == nil {
		return
	}
	defer func() { _ = root.Close() }()
	f, info, err := openWorkspaceFile(root, rel)
	if err != nil {
		writeSubagentsError(w, 404, "regular file unavailable")
		return
	}
	defer func() { _ = f.Close() }()
	versionPath := filepath.Join(root.Name(), rel)
	etag := workspaceETag(versionPath, info)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if expected := r.URL.Query().Get("etag"); expected != "" && expected != etag {
		writeSubagentsError(w, 409, "file changed; reload before reading another page")
		return
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(304)
		return
	}
	offset, limit := 0, 300
	for name, target := range map[string]*int{"offset": &offset, "max_lines": &limit} {
		if value := r.URL.Query().Get(name); value != "" {
			n, e := strconv.Atoi(value)
			if e != nil || n < 0 {
				writeSubagentsError(w, 400, "invalid line window")
				return
			}
			*target = n
		}
	}
	if limit < 1 || limit > 1000 || offset > 10000000 {
		writeSubagentsError(w, 400, "line window exceeds the limit")
		return
	}
	reader, charset, err := textenc.NewReader(f)
	if err != nil {
		writeSubagentsError(w, 415, "file is not decodable text")
		return
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 8192), 1024*1024)
	lines := make([]string, 0, limit)
	index, totalBytes := 0, 0
	hasMore := false
	for scanner.Scan() {
		if r.Context().Err() != nil {
			return
		}
		if index < offset {
			index++
			continue
		}
		line := scanner.Text()
		if len(lines) == limit || totalBytes+len(line) > 1024*1024 {
			hasMore = true
			break
		}
		lines = append(lines, line)
		totalBytes += len(line)
		index++
	}
	if err := scanner.Err(); err != nil {
		writeSubagentsError(w, 413, "text line exceeds the preview limit")
		return
	}
	// A concurrent rewrite must not splice two versions into a paged document.
	current, err := root.Lstat(rel)
	if err != nil || !os.SameFile(info, current) || workspaceETag(versionPath, current) != etag {
		writeSubagentsError(w, 409, "file changed while reading; reload")
		return
	}
	writeJSON(w, 200, map[string]any{"path_rel": filepath.ToSlash(rel), "lines": lines, "offset": offset, "next_offset": index, "has_more": hasMore, "total_lines_known": !hasMore, "mod_time": info.ModTime().UTC(), "size_bytes": info.Size(), "etag": etag, "charset": charset})
}

type workspaceCapability struct {
	Version   int    `json:"v"`
	Session   string `json:"session"`
	Path      string `json:"path"`
	Download  bool   `json:"download"`
	Expires   int64  `json:"exp"`
	Workspace string `json:"workspace"`
}

type workspaceCapabilityContextKey struct{}

func workspaceIdentity(cwd string) string {
	sum := sha256.Sum256([]byte(cwd))
	return hex.EncodeToString(sum[:])
}

func (s *Server) workspaceSigningKey() []byte {
	// Domain-separated API credentials provide a stable key on replicas and
	// across restarts. Cookie-only deployments use the process's random key.
	if pol := s.authPolicyNow(); len(pol.tokens) > 0 {
		sum := sha256.Sum256([]byte("coddy-workspace-media\x00" + pol.tokens[0]))
		return sum[:]
	}
	if c := s.activeCfg(); c != nil && c.HTTPServer.Login.PasswordHash != "" {
		sum := sha256.Sum256([]byte("coddy-workspace-media\x00" + c.HTTPServer.Login.PasswordHash))
		return sum[:]
	}
	return []byte(s.workspaceMediaKey)
}

func (s *Server) workspaceMediaToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path     string `json:"path_rel"`
		Download bool   `json:"download"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&req) != nil {
		writeSubagentsError(w, 400, "invalid token request")
		return
	}
	rel, err := session.NormalizeWorkspaceRelativePath(req.Path)
	if err != nil || rel == "" || !filepath.IsLocal(rel) {
		writeSubagentsError(w, 400, "invalid workspace path")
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
	f, _, err := openWorkspaceFile(root, rel)
	if err != nil {
		writeSubagentsError(w, 404, "regular file unavailable")
		return
	}
	_ = f.Close()
	exp := time.Now().Add(workspaceMediaTTL).Unix()
	claim := workspaceCapability{Version: 1, Session: st.GetID(), Path: filepath.ToSlash(rel), Download: req.Download, Expires: exp, Workspace: workspaceIdentity(st.GetCWD())}
	payload, err := json.Marshal(claim)
	if err != nil {
		writeSubagentsError(w, 500, "token unavailable")
		return
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	scope := scopeIn(r.Context())
	mac := hmac.New(sha256.New, scope.signingKey(s.workspaceSigningKey()))
	_, _ = mac.Write([]byte(encoded))
	token := encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"token": scope.wrap(token), "expires_at": time.Unix(exp, 0).UTC()})
}

func (s *Server) acceptWorkspaceCapability(r *http.Request) bool {
	scope := scopeIn(r.Context())
	token := scope.unwrap(r.URL.Query().Get("access_token"))
	if len(token) > 16384 {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, scope.signingKey(s.workspaceSigningKey()))
	_, _ = mac.Write([]byte(parts[0]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	var claim workspaceCapability
	if json.Unmarshal(payload, &claim) != nil {
		return false
	}
	pathParts := strings.Split(r.URL.Path, "/")
	rel, err := session.NormalizeWorkspaceRelativePath(r.URL.Query().Get("path_rel"))
	now := time.Now().Unix()
	valid := err == nil && len(pathParts) == 6 && claim.Version == 1 && claim.Session == pathParts[3] && claim.Path == filepath.ToSlash(rel) && claim.Download == (r.URL.Query().Get("download") == "1") && claim.Expires > now && claim.Expires <= now+int64(workspaceMediaTTL/time.Second) && claim.Workspace != ""
	if valid {
		*r = *r.WithContext(context.WithValue(r.Context(), workspaceCapabilityContextKey{}, claim.Workspace))
	}
	return valid
}

const (
	workspaceEditRawLimit  = 4 << 20
	workspaceEditTextLimit = 4 << 20
	workspaceEditLineLimit = 50000
	workspaceEditBodyLimit = 6*workspaceEditTextLimit + (64 << 10)
)

type workspaceSnapshot struct {
	raw                                 []byte
	info                                fs.FileInfo
	content, charset, newline, editETag string
	bom, final                          bool
	lines                               int
}

func workspaceStrongETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func workspaceSnapshotRead(root *os.Root, rel string) (*workspaceSnapshot, int) {
	f, info, err := openWorkspaceFile(root, rel)
	if err != nil {
		if os.IsNotExist(err) || errors.Is(err, fs.ErrPermission) {
			return nil, 404
		}
		return nil, 500
	}
	defer func() { _ = f.Close() }()
	if info.Size() > workspaceEditRawLimit {
		return nil, 413
	}
	raw, err := io.ReadAll(io.LimitReader(f, workspaceEditRawLimit+1))
	if err != nil {
		return nil, 500
	}
	if len(raw) > workspaceEditRawLimit {
		return nil, 413
	}
	after, err := f.Stat()
	if err != nil {
		return nil, 500
	}
	current, err := root.Lstat(rel)
	if err != nil || !os.SameFile(info, current) || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
		return nil, 409
	}
	return workspaceSnapshotValidate(raw, info)
}

func workspaceSnapshotValidate(raw []byte, info fs.FileInfo) (*workspaceSnapshot, int) {
	if len(raw) > workspaceEditRawLimit {
		return nil, 413
	}
	text, charset, err := textenc.DecodeToUTF8(raw)
	if err != nil {
		return nil, 422
	}
	decodedRoundTrip, err := textenc.EncodeUTF8(text, charset, textenc.HasBOM(raw))
	if err != nil || !bytes.Equal(decodedRoundTrip, raw) {
		return nil, 422
	}
	if len(text) > workspaceEditTextLimit {
		return nil, 413
	}
	newline := ""
	for i := 0; i < len(text); i++ {
		kind := ""
		switch text[i] {
		case '\r':
			kind = "cr"
			if i+1 < len(text) && text[i+1] == '\n' {
				kind = "crlf"
				i++
			}
		case '\n':
			kind = "lf"
		}
		if kind != "" {
			if newline != "" && newline != kind {
				return nil, 422
			}
			newline = kind
		}
	}
	if newline == "" {
		newline = "lf"
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Count(text, "\n") + 1
	if lines > workspaceEditLineLimit {
		return nil, 413
	}
	return &workspaceSnapshot{raw: raw, info: info, content: text, charset: charset, newline: newline, editETag: workspaceStrongETag(raw), bom: textenc.HasBOM(raw), final: strings.HasSuffix(text, "\n"), lines: lines}, 0
}

func workspaceSnapshotJSON(root *os.Root, rel string, snap *workspaceSnapshot) map[string]any {
	return map[string]any{"object": "coddy.workspace_text", "path_rel": filepath.ToSlash(rel), "content": snap.content, "charset": snap.charset, "newline": snap.newline, "bom": snap.bom, "final_newline": snap.final, "line_count": snap.lines, "size_bytes": snap.info.Size(), "mod_time": snap.info.ModTime().UTC(), "etag": workspaceETag(filepath.Join(root.Name(), rel), snap.info), "edit_etag": snap.editETag}
}

func (s *Server) workspaceTextWhole(w http.ResponseWriter, r *http.Request) {
	root, rel := s.workspaceRoot(w, r)
	if root == nil {
		return
	}
	defer func() { _ = root.Close() }()
	if rel == "" {
		writeSubagentsError(w, 400, "invalid workspace path")
		return
	}
	parent, err := workspaceEntryParent(root, rel)
	if err != nil {
		writeSubagentsError(w, 404, "parent directory unavailable")
		return
	}
	defer func() { _ = parent.Close() }()
	snap, status := workspaceSnapshotRead(parent, filepath.Base(rel))
	if status != 0 {
		writeSubagentsError(w, status, "file cannot be read for editing")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", workspaceETag(filepath.Join(root.Name(), rel), snap.info))
	writeJSON(w, 200, workspaceSnapshotJSON(root, rel, snap))
}

type workspaceEditRequest struct {
	Path     string          `json:"path_rel"`
	Content  json.RawMessage `json:"content"`
	EditETag string          `json:"edit_etag"`
	Newline  string          `json:"newline"`
	BOM      *bool           `json:"bom"`
	Final    *bool           `json:"final_newline"`
}

func workspaceEditContent(raw json.RawMessage) (string, bool) {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return "", false
	}
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw)-1 {
			return "", false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw)-1 {
			return "", false
		}
		code, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return "", false
		}
		i += 4
		switch {
		case code >= 0xD800 && code <= 0xDBFF:
			if i+6 >= len(raw)-1 || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return "", false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xDC00 || low > 0xDFFF {
				return "", false
			}
			i += 6
		case code >= 0xDC00 && code <= 0xDFFF:
			return "", false
		}
	}
	var content string
	if err := json.Unmarshal(raw, &content); err != nil {
		return "", false
	}
	return content, true
}

// Serialize the read-check-rename transaction across server instances in this process.
var workspaceEditMu sync.Mutex

func workspaceEditParentMatches(root, parent *os.Root, rel string) bool {
	check, err := workspaceEntryParent(root, rel)
	if err != nil {
		return false
	}
	defer func() { _ = check.Close() }()
	original, e1 := parent.Stat(".")
	current, e2 := check.Stat(".")
	return e1 == nil && e2 == nil && os.SameFile(original, current)
}

func (s *Server) workspaceTextPut(w http.ResponseWriter, r *http.Request) {
	if _, ok := r.Context().Value(workspaceCapabilityContextKey{}).(string); ok {
		writeSubagentsError(w, 401, "operator authentication required")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, workspaceEditBodyLimit+1))
	if err != nil {
		writeSubagentsError(w, 400, "invalid request")
		return
	}
	if len(body) > workspaceEditBodyLimit {
		writeSubagentsError(w, 413, "request too large")
		return
	}
	var req workspaceEditRequest
	if !utf8.Valid(body) || json.Unmarshal(body, &req) != nil || req.Content == nil || req.EditETag == "" || req.BOM == nil || req.Final == nil || (req.Newline != "lf" && req.Newline != "crlf" && req.Newline != "cr") {
		writeSubagentsError(w, 400, "invalid edit request")
		return
	}
	content, ok := workspaceEditContent(req.Content)
	if !ok {
		writeSubagentsError(w, 400, "invalid edit request")
		return
	}
	rel, err := session.NormalizeWorkspaceRelativePath(req.Path)
	if err != nil || rel == "" || !filepath.IsLocal(rel) {
		writeSubagentsError(w, 400, "invalid workspace path")
		return
	}
	if len(content) > workspaceEditTextLimit || strings.Count(content, "\n")+1 > workspaceEditLineLimit {
		writeSubagentsError(w, 413, "text exceeds editing limit")
		return
	}
	if strings.Contains(content, "\r") {
		writeSubagentsError(w, 400, "content must use LF newlines")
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
	snap, status := workspaceSnapshotRead(parent, name)
	if status != 0 {
		writeSubagentsError(w, status, "file cannot be edited")
		return
	}
	formatMatches := req.Newline == snap.newline && *req.BOM == snap.bom && *req.Final == snap.final
	if req.EditETag == snap.editETag && !formatMatches {
		writeSubagentsError(w, 409, "file format changed; reload before saving")
		return
	}
	text := content
	switch snap.newline {
	case "crlf":
		text = strings.ReplaceAll(text, "\n", "\r\n")
	case "cr":
		text = strings.ReplaceAll(text, "\n", "\r")
	}
	if !snap.bom && strings.HasPrefix(text, "\uFEFF") {
		if req.EditETag != snap.editETag {
			writeSubagentsError(w, 409, "file changed; reload before saving")
		} else {
			writeSubagentsError(w, 422, "leading U+FEFF cannot be represented without a BOM")
		}
		return
	}
	encoded, err := textenc.EncodeUTF8(text, snap.charset, snap.bom)
	if err != nil {
		if req.EditETag != snap.editETag {
			writeSubagentsError(w, 409, "file changed; reload before saving")
		} else {
			writeSubagentsError(w, 422, "text cannot be encoded in the original charset")
		}
		return
	}
	if len(encoded) > workspaceEditRawLimit {
		writeSubagentsError(w, 413, "encoded file too large")
		return
	}
	if bytes.Equal(encoded, snap.raw) {
		result := workspaceSnapshotJSON(root, rel, snap)
		result["unchanged"] = true
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, result)
		return
	}
	if req.EditETag != snap.editETag || !formatMatches {
		writeSubagentsError(w, 409, "file changed; reload before saving")
		return
	}
	candidate, status := workspaceSnapshotValidate(encoded, nil)
	if status != 0 || candidate.content != content || candidate.charset != snap.charset || candidate.bom != snap.bom {
		if status == 413 {
			writeSubagentsError(w, 413, "text exceeds editing limit")
		} else {
			writeSubagentsError(w, 422, "encoded text cannot be read in the original charset")
		}
		return
	}
	if snap.info.Mode().Perm()&0o222 == 0 {
		writeSubagentsError(w, 403, "workspace file is read-only")
		return
	}
	probe, err := parent.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			writeSubagentsError(w, 403, "workspace file is not writable")
		} else {
			writeSubagentsError(w, 409, "file changed while saving")
		}
		return
	}
	if err := probe.Close(); err != nil {
		writeSubagentsError(w, 500, "workspace file could not be checked for writing")
		return
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		writeSubagentsError(w, 500, "temporary file unavailable")
		return
	}
	tmp := ".coddy-edit-" + hex.EncodeToString(random[:])
	f, err := parent.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			writeSubagentsError(w, 403, "workspace directory is not writable")
		} else {
			writeSubagentsError(w, 500, "temporary file unavailable")
		}
		return
	}
	defer func() { _ = parent.Remove(tmp) }()
	_, err = f.Write(encoded)
	if err == nil {
		err = f.Chmod(snap.info.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		candidate.info, err = f.Stat()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			writeSubagentsError(w, 403, "workspace directory is not writable")
		} else {
			writeSubagentsError(w, 500, "temporary file could not be written")
		}
		return
	}
	latest, status := workspaceSnapshotRead(parent, name)
	if status != 0 || !os.SameFile(snap.info, latest.info) || !snap.info.ModTime().Equal(latest.info.ModTime()) || snap.info.Mode().Perm() != latest.info.Mode().Perm() || snap.editETag != latest.editETag {
		writeSubagentsError(w, 409, "file changed while saving")
		return
	}
	if !workspaceEditParentMatches(root, parent, rel) {
		writeSubagentsError(w, 409, "parent directory changed while saving")
		return
	}
	if err = parent.Rename(tmp, name); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			writeSubagentsError(w, 403, "workspace directory is not writable")
		} else {
			writeSubagentsError(w, 500, "file could not be replaced")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, workspaceSnapshotJSON(root, rel, candidate))
}
