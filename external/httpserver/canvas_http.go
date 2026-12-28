//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/canvas"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// canvasFilePattern is the route a frame's page and its files load from. It
// is authenticated by the capability in its path alone (canvasFile checks it),
// so the auth gate lets it through and the opaque-origin refusal spares it.
const canvasFilePattern = "GET /coddy/canvas/{capability}/{path...}"

// canvasFilePrefix is the path every frame address starts with.
const canvasFilePrefix = "/coddy/canvas/"

// maxCanvasReportBytes bounds a browser's report.
const maxCanvasReportBytes = 64 << 10

// maxCanvasEditBytes bounds a board write's body, as the tool's does.
const maxCanvasEditBytes = 1 << 20

func (s *Server) registerCanvasRoutes() {
	s.mux.HandleFunc("GET /coddy/sessions/{id}/canvas", s.canvasBoard)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/open", s.canvasOpen)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/frames", s.canvasAddFrame)
	s.mux.HandleFunc("DELETE /coddy/sessions/{id}/canvas/frames/{frame}", s.canvasRemoveFrame)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/frames/{frame}/rotate", s.canvasRotateFrame)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/frames/{frame}/report", s.canvasReport)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/nodes", s.canvasAddNode)
	s.mux.HandleFunc("PATCH /coddy/sessions/{id}/canvas/nodes", s.canvasPatchNodes)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/edges", s.canvasAddEdge)
	s.mux.HandleFunc("PATCH /coddy/sessions/{id}/canvas/edges", s.canvasPatchEdges)
	s.mux.HandleFunc("PATCH /coddy/sessions/{id}/canvas/metadata", s.canvasMetadata)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/organize", s.canvasOrganize)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/encapsulate", s.canvasEncapsulate)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/delete", s.canvasDelete)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/restore", s.canvasRestore)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/sketches", s.canvasSketch)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/links", s.canvasLinks)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/trust", s.canvasTrust)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/canvas/untrust", s.canvasUntrust)
	s.mux.HandleFunc(canvasFilePattern, s.canvasFile)
}

func (s *Server) canvasEnabled() bool {
	c := s.activeCfg()
	return c == nil || c.Tools.Canvas.ResolvedEnabled()
}

func (s *Server) canvasSources() []string {
	if c := s.activeCfg(); c != nil {
		return c.Tools.Canvas.Sources()
	}
	return nil
}

// canvasTrustOf is how the routes decide which pages of a board run: the
// receipts under the home and tools.canvas.project_trust of the live config.
func (s *Server) canvasTrustOf() *canvas.Trust {
	c := s.activeCfg()
	if c == nil {
		return canvas.NewTrust("", config.ProjectTrustAsk)
	}
	return canvas.NewTrust(c.Paths.Home, c.Tools.Canvas.ResolvedProjectTrust())
}

// canvasKey signs frame addresses: the media key's secret, derived again for
// the canvas so a token of one kind never passes for the other.
func (s *Server) canvasKey() []byte {
	return canvas.DeriveKey(s.workspaceSigningKey())
}

// canvasRef resolves the board a session's routes act on: the bookkeeping of
// the top session of its spawn tree, the session's working directory and the
// .canvas file the file query names ("" when it names none and need is false).
func (s *Server) canvasRef(w http.ResponseWriter, r *http.Request, need bool) (canvas.Ref, bool) {
	if !s.canvasEnabled() {
		http.NotFound(w, r)
		return canvas.Ref{}, false
	}
	st := s.coddyEnsureLoaded(w, r, r.PathValue("id"))
	if st == nil {
		return canvas.Ref{}, false
	}
	dir := strings.TrimSpace(st.GetPersistedSessionDir())
	if dir == "" {
		writeSubagentsError(w, http.StatusConflict, "this session is not saved, so it has no canvas")
		return canvas.Ref{}, false
	}
	file := strings.TrimSpace(r.URL.Query().Get("file"))
	if file != "" {
		// The file is named relative to the session's workspace; an absolute
		// path or a climb out is refused here and again by the canvas.
		rel, err := session.NormalizeWorkspaceRelativePath(file)
		if err != nil || rel == "" || !canvas.IsCanvasFile(rel) {
			writeSubagentsError(w, http.StatusBadRequest, "file must name a .canvas file of the working directory")
			return canvas.Ref{}, false
		}
		file = rel
	} else if need {
		writeSubagentsError(w, http.StatusBadRequest, "name the .canvas file with the file query")
		return canvas.Ref{}, false
	}
	return canvas.Ref{Bundle: canvas.BoardBundle(dir), Workspace: st.GetCWD(), File: file, Trust: s.canvasTrustOf()}, true
}

type canvasReportSummary struct {
	Stamp    string    `json:"stamp"`
	Loaded   bool      `json:"loaded"`
	Closed   bool      `json:"closed,omitempty"`
	Hidden   string    `json:"hidden,omitempty"`
	Error    string    `json:"error,omitempty"`
	Title    string    `json:"title,omitempty"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
	At       time.Time `json:"at"`
}

type canvasFrameJSON struct {
	ID      string   `json:"id"`
	Path    string   `json:"path"`
	Root    string   `json:"root"`
	Title   string   `json:"title,omitempty"`
	Device  string   `json:"device,omitempty"`
	Width   int      `json:"width"`
	Height  int      `json:"height"`
	X       int      `json:"x"`
	Y       int      `json:"y"`
	AddedBy string   `json:"added_by,omitempty"`
	Gen     int      `json:"gen"`
	Stamp   string   `json:"stamp"`
	Rank    int      `json:"rank"`
	ZIndex  *float64 `json:"zIndex,omitempty"`
	Color   string   `json:"color,omitempty"`
	// Held is a page that waits for the person: it has no address.
	Held      bool                 `json:"held,omitempty"`
	URL       string               `json:"url,omitempty"`
	ExpiresAt *time.Time           `json:"expires_at,omitempty"`
	Report    *canvasReportSummary `json:"report,omitempty"`
}

// canvasTrustJSON is the trust decision a board offers: the policy, the
// digest of its pages that an approval sends back, and whether every page runs.
type canvasTrustJSON struct {
	Policy  string `json:"policy"`
	Digest  string `json:"digest"`
	Trusted bool   `json:"trusted"`
}

type canvasBoardJSON struct {
	SessionID string `json:"session_id"`
	// File is the board's .canvas file, "" when the chat has none yet.
	File string `json:"file"`
	// Current says the agent shows pages on this file when it names none.
	Current  bool              `json:"current"`
	Revision int64             `json:"revision"`
	Stamp    string            `json:"stamp,omitempty"`
	Error    string            `json:"error,omitempty"`
	Frames   []canvasFrameJSON `json:"frames"`
	Items    []canvas.Item     `json:"items"`
	Edges    []canvas.Edge     `json:"edges"`
	Metadata json.RawMessage   `json:"metadata,omitempty"`
	Trust    *canvasTrustJSON  `json:"trust,omitempty"`
	// AgentUndo is the token POST .../canvas/restore takes to undo the agent's
	// last write, while the file is still as that write left it.
	AgentUndo string `json:"agentUndo,omitempty"`
}

// frameJSON is a frame as the web UI reads it: with its stamp, a fresh
// address relative to the API base and the newest report's counts.
func (s *Server) frameJSON(ctx context.Context, sessionID, file string, f canvas.Frame, now time.Time) canvasFrameJSON {
	out := canvasFrameJSON{
		ID: f.ID, Path: f.Path, Root: f.Root, Title: f.Title, Device: f.Device, Width: f.Width, Height: f.Height,
		X: f.X, Y: f.Y, AddedBy: f.AddedBy, Gen: f.Gen, Rank: f.Rank, ZIndex: f.ZIndex, Color: f.Color,
		Stamp: canvas.Stamp(f.Workspace, f.Root),
		Held:  f.Held,
	}
	if !f.Held {
		// A page that waits gets no address: there is nothing to load.
		scope := scopeIn(ctx)
		token := canvas.SignCapability(scope.signingKey(s.canvasKey()), canvas.Claim{
			Session: sessionID, File: file, Frame: f.ID, Workspace: workspaceIdentity(f.Workspace), Root: f.Root, Gen: f.Gen,
		}, now)
		expires := now.Add(canvas.CapabilityTTL).UTC()
		out.URL = canvasFilePrefix + scope.wrap(token) + "/" + escapeSlashPath(f.PageInRoot())
		out.ExpiresAt = &expires
	}
	if rep, ok := canvas.DefaultReports().Get(sessionID, canvas.NodeKey(file, f.ID)); ok {
		sum := &canvasReportSummary{Stamp: rep.Stamp, Loaded: rep.Loaded, Closed: rep.Closed, Hidden: rep.Hidden, Error: rep.Error, Title: rep.Title, At: rep.At}
		for _, e := range rep.Console {
			if e.Level == "warning" {
				sum.Warnings++
			} else {
				sum.Errors++
			}
		}
		out.Report = sum
	}
	return out
}

func escapeSlashPath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (s *Server) boardJSON(ctx context.Context, ref canvas.Ref, b canvas.Board) canvasBoardJSON {
	sid := canvas.SessionIDOfBundle(ref.Bundle)
	now := time.Now()
	out := canvasBoardJSON{
		SessionID: sid, File: b.File, Revision: b.Revision, Stamp: canvas.FileStamp(b), Error: b.Error,
		Frames: make([]canvasFrameJSON, 0, len(b.Frames)), Items: b.Items, Edges: b.Edges, Metadata: b.Metadata,
	}
	if out.Items == nil {
		out.Items = []canvas.Item{}
	}
	if out.Edges == nil {
		out.Edges = []canvas.Edge{}
	}
	if cur, err := canvas.Current(ref.Bundle, ref.Workspace); err == nil {
		out.Current = cur == b.File
	}
	for _, f := range b.Frames {
		out.Frames = append(out.Frames, s.frameJSON(ctx, sid, b.File, f, now))
	}
	if b.File != "" && b.Error == "" {
		// Receipts use the resolved board name, not a request alias or Windows separators.
		ref.File = b.File
		out.AgentUndo = canvas.AgentUndo(ref, out.Stamp)
		out.Trust = &canvasTrustJSON{Policy: b.Policy(), Digest: canvas.PagesDigest(b.Pages()), Trusted: !b.Held()}
	}
	return out
}

// canvasBoard answers a board: the file the query names, or the chat's
// current one, or an empty answer naming no file while the chat has none.
func (s *Server) canvasBoard(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, false)
	if !ok {
		return
	}
	if ref.File == "" {
		cur, err := canvas.Current(ref.Bundle, ref.Workspace)
		if err != nil {
			writeSubagentsError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if cur == "" {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, canvasBoardJSON{
				SessionID: canvas.SessionIDOfBundle(ref.Bundle), Frames: []canvasFrameJSON{}, Items: []canvas.Item{}, Edges: []canvas.Edge{},
			})
			return
		}
		ref.File = cur
	}
	b, err := canvas.Load(ref)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.boardJSON(r.Context(), ref, b))
}

func writeCanvasError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, canvas.ErrFrameNotFound):
		writeSubagentsError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, canvas.ErrTooManyFrames), errors.Is(err, canvas.ErrPagesMoved), errors.Is(err, canvas.ErrEditConflict):
		writeSubagentsError(w, http.StatusConflict, err.Error())
	case errors.Is(err, canvas.ErrTrustDenied):
		writeSubagentsError(w, http.StatusForbidden, err.Error())
	default:
		writeSubagentsError(w, http.StatusBadRequest, err.Error())
	}
}

// canvasOpen makes a .canvas file the one the agent shows pages on: the web
// UI asks for it when the person opens the file.
func (s *Server) canvasOpen(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	b, err := canvas.Open(ref)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.boardJSON(r.Context(), ref, b))
}

func (s *Server) canvasAddFrame(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, false)
	if !ok {
		return
	}
	var req struct {
		Path   string `json:"path"`
		Root   string `json:"root"`
		Title  string `json:"title"`
		Device string `json:"device"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&req) != nil {
		writeSubagentsError(w, http.StatusBadRequest, "invalid frame request")
		return
	}
	// The page is named relative to the session's workspace; an absolute path
	// or a climb out is refused by canvas.Show like the tool's.
	if rel, err := session.NormalizeWorkspaceRelativePath(req.Path); err != nil || rel == "" {
		writeSubagentsError(w, http.StatusBadRequest, "invalid workspace path")
		return
	}
	res, err := canvas.Show(ref, canvas.ShowRequest{
		Path: req.Path, Root: req.Root, Title: req.Title,
		Device: req.Device, Width: req.Width, Height: req.Height, AddedBy: "user",
	})
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	sid := canvas.SessionIDOfBundle(ref.Bundle)
	writeJSON(w, http.StatusOK, map[string]any{
		"reason": res.Reason, "file": res.Board.File, "created": res.Created,
		"frame": s.frameJSON(r.Context(), sid, res.Board.File, res.Frame, time.Now()), "revision": res.Board.Revision,
	})
}

func (s *Server) canvasRemoveFrame(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	frame := r.PathValue("frame")
	b, err := canvas.Remove(ref, frame)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	canvas.DefaultReports().Forget(canvas.SessionIDOfBundle(ref.Bundle), canvas.NodeKey(b.File, frame))
	writeJSON(w, http.StatusOK, map[string]any{"revision": b.Revision})
}

func (s *Server) canvasRotateFrame(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	b, f, err := canvas.Rotate(ref, r.PathValue("frame"))
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"frame": s.frameJSON(r.Context(), canvas.SessionIDOfBundle(ref.Bundle), b.File, f, time.Now()), "revision": b.Revision})
}

// canvasEditAnswer runs one canvas write and answers what it did.
func (s *Server) canvasEditAnswer(w http.ResponseWriter, ref canvas.Ref, ops []canvas.EditOp) {
	res, err := canvas.Edit(ref, ops, false)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// canvasEditBody reads a canvas write's body whole. A stream decoder would
// take a valid prefix and ignore what follows it, so the limit is enforced on
// the whole body and the bytes are unmarshalled once.
func canvasEditBody(r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxCanvasEditBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxCanvasEditBytes {
		return nil, errors.New("the request exceeds the size limit")
	}
	return body, nil
}

// canvasOp decodes one flat op's body and forces the kind its route answers:
// an op the caller names is never trusted.
func canvasOp(r *http.Request, kind string) (canvas.EditOp, error) {
	body, err := canvasEditBody(r)
	if err != nil {
		return nil, err
	}
	var op canvas.EditOp
	if err := json.Unmarshal(body, &op); err != nil || len(op) == 0 {
		return nil, errors.New("expected one " + kind + " object")
	}
	op["op"] = kind
	return op, nil
}

// canvasOps decodes a list of flat ops and forces the kind on each.
func canvasOps(r *http.Request, key, kind string) ([]canvas.EditOp, error) {
	body, err := canvasEditBody(r)
	if err != nil {
		return nil, err
	}
	var req map[string][]canvas.EditOp
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, errors.New("expected a JSON object with " + key)
	}
	ops := req[key]
	for _, op := range ops {
		if len(op) == 0 {
			return nil, errors.New("every " + key + " entry must be an object")
		}
		op["op"] = kind
	}
	return ops, nil
}

// canvasAddNode puts a node on the board, or clones with "clone":[ids].
func (s *Server) canvasAddNode(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	body, err := canvasEditBody(r)
	var op canvas.EditOp
	if err != nil || json.Unmarshal(body, &op) != nil || len(op) == 0 {
		writeSubagentsError(w, http.StatusBadRequest, "invalid node request")
		return
	}
	op["op"] = "add_node"
	if _, clone := op["clone"]; clone {
		op["op"] = "clone"
	}
	s.canvasEditAnswer(w, ref, []canvas.EditOp{op})
}

// canvasPatchNodes changes nodes: their places, as the drag has always sent
// them, and the fields expect names, in one write.
func (s *Server) canvasPatchNodes(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	ops, err := canvasOps(r, "nodes", "patch_node")
	if err != nil {
		writeSubagentsError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.canvasEditAnswer(w, ref, ops)
}

// canvasAddEdge draws an edge between two nodes.
func (s *Server) canvasAddEdge(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	op, err := canvasOp(r, "add_edge")
	if err != nil {
		writeSubagentsError(w, http.StatusBadRequest, "invalid edge request")
		return
	}
	s.canvasEditAnswer(w, ref, []canvas.EditOp{op})
}

// canvasPatchEdges changes edges in one write.
func (s *Server) canvasPatchEdges(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	ops, err := canvasOps(r, "edges", "patch_edge")
	if err != nil {
		writeSubagentsError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.canvasEditAnswer(w, ref, ops)
}

// canvasDelete removes nodes and edges as one undoable write.
func (s *Server) canvasDelete(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	op, err := canvasOp(r, "delete")
	if err != nil {
		writeSubagentsError(w, http.StatusBadRequest, "invalid delete request")
		return
	}
	s.canvasEditAnswer(w, ref, []canvas.EditOp{op})
}

// canvasRestore puts back a write by the token its answer carried; the whole
// answer may be posted back unchanged.
func (s *Server) canvasRestore(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Undo string `json:"undo"`
	}
	body, err := canvasEditBody(r)
	if err != nil || json.Unmarshal(body, &req) != nil || req.Undo == "" {
		writeSubagentsError(w, http.StatusBadRequest, "expected the undo token of a canvas write")
		return
	}
	res, err := canvas.Restore(ref, req.Undo)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// canvasSketch saves the strokes the person drew as an SVG node.
func (s *Server) canvasSketch(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	var req canvas.SketchRequest
	body, err := canvasEditBody(r)
	if err != nil || json.Unmarshal(body, &req) != nil || len(req.Shapes) == 0 {
		writeSubagentsError(w, http.StatusBadRequest, "invalid sketch request")
		return
	}
	res, err := canvas.SaveSketch(ref, req)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// canvasLinks pulls the notes a note links to, or that link to it, onto the
// board with their edges.
func (s *Server) canvasLinks(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Node string `json:"node"`
		Dir  string `json:"dir"`
	}
	body, err := canvasEditBody(r)
	if err != nil || json.Unmarshal(body, &req) != nil || req.Node == "" || req.Dir == "" {
		writeSubagentsError(w, http.StatusBadRequest, "invalid links request")
		return
	}
	res, err := canvas.PullLinks(ref, req.Node, req.Dir)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// canvasTrust records the person's approval of the pages a board shows: the
// digest names the list the dialog showed, so a board whose pages moved since
// answers 409 and approves nothing.
func (s *Server) canvasTrust(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Digest string `json:"digest"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil || strings.TrimSpace(req.Digest) == "" {
		writeSubagentsError(w, http.StatusBadRequest, "send the digest of the pages the person approved")
		return
	}
	b, err := canvas.TrustBoard(ref, req.Digest)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.boardJSON(r.Context(), ref, b))
}

// canvasUntrust takes back the approvals of a board and the pages Coddy put
// on it, in every checkout of the project: its pages wait again.
func (s *Server) canvasUntrust(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	b, err := canvas.UntrustBoard(ref)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.boardJSON(r.Context(), ref, b))
}

func (s *Server) canvasReport(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	frame := r.PathValue("frame")
	b, err := canvas.Load(ref)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	if _, ok := b.Frame(frame); !ok {
		writeSubagentsError(w, http.StatusNotFound, "no such frame on the canvas")
		return
	}
	var req struct {
		Stamp   string                `json:"stamp"`
		Loaded  bool                  `json:"loaded"`
		Closed  bool                  `json:"closed"`
		Hidden  string                `json:"hidden"`
		Error   string                `json:"error"`
		Title   string                `json:"title"`
		Console []canvas.ConsoleEntry `json:"console"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, maxCanvasReportBytes)).Decode(&req) != nil {
		writeSubagentsError(w, http.StatusBadRequest, "invalid report")
		return
	}
	if req.Hidden != "" && (req.Hidden != "collapsed" && req.Hidden != "zoom" || req.Loaded || req.Closed) {
		writeSubagentsError(w, http.StatusBadRequest, "invalid hidden reason")
		return
	}
	canvas.DefaultReports().Put(canvas.Report{
		SessionID: canvas.SessionIDOfBundle(ref.Bundle), FrameID: canvas.NodeKey(b.File, frame), Stamp: req.Stamp,
		Loaded: req.Loaded, Closed: req.Closed, Hidden: req.Hidden, Error: req.Error, Title: req.Title, Console: req.Console,
	})
	w.WriteHeader(http.StatusNoContent)
}

// canvasFile serves a frame's files. The capability names the session, the
// board's file, the frame, its generation, its root and its workspace, and the
// request is served only while the file still holds that frame so, in the
// session's working directory: a frame removed, pointed elsewhere or rotated
// takes every address of it with it.
func (s *Server) canvasFile(w http.ResponseWriter, r *http.Request) {
	if !s.canvasEnabled() {
		http.NotFound(w, r)
		return
	}
	scope := scopeIn(r.Context())
	claim, err := canvas.VerifyCapability(scope.signingKey(s.canvasKey()), scope.unwrap(r.PathValue("capability")), time.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	fs := s.mgr.FileStore()
	if fs == nil || fs.Root == "" || session.ValidateFolderSessionID(claim.Session) != nil {
		http.NotFound(w, r)
		return
	}
	cwd := ""
	if st := s.mgr.SessionByID(claim.Session); st != nil {
		cwd = st.GetCWD()
	} else if meta, err := fs.ReadMeta(claim.Session); err == nil {
		cwd = meta.CWD
	}
	stale := func() {
		http.Error(w, "this canvas address no longer applies; reload the canvas", http.StatusUnauthorized)
	}
	if cwd == "" || workspaceIdentity(cwd) != claim.Workspace {
		stale()
		return
	}
	f, err := canvas.FrameOf(canvas.Ref{Bundle: fs.SessionPath(claim.Session), Workspace: cwd, File: claim.File, Trust: s.canvasTrustOf()}, claim.Frame)
	if errors.Is(err, canvas.ErrFrameHeld) {
		// An address handed out before the board was untrusted, or under
		// another policy: the page waits for the person now.
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil || f.Gen != claim.Gen || f.Root != claim.Root {
		stale()
		return
	}
	canvas.ServeFrame(w, r, f, r.PathValue("path"), canvas.ServeOptions{AllowedSources: s.canvasSources()})
}

// isCanvasFilePath reports whether a request path is a frame's address.
func isCanvasFilePath(p string) bool {
	return strings.HasPrefix(p, canvasFilePrefix)
}

// canvasChangedFrame is the thin event that tells the web UI to read a
// session's board again.
func canvasChangedFrame(c canvas.Change, at time.Time) []byte {
	body, err := json.Marshal(map[string]interface{}{
		"object":    "coddy.canvas_changed",
		"sessionId": c.SessionID,
		"file":      c.File,
		"revision":  c.Revision,
		"frameId":   c.FrameID,
		"reason":    c.Reason,
		"at":        at.UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return nil
	}
	frame := make([]byte, 0, len(body)+40)
	frame = append(frame, "event: canvas_changed\ndata: "...)
	frame = append(frame, body...)
	frame = append(frame, "\n\n"...)
	return frame
}

// publishCanvasChanged tells every events subscriber that a board changed.
func (s *Server) publishCanvasChanged(c canvas.Change) {
	if s.events == nil || c.SessionID == "" {
		return
	}
	if frame := canvasChangedFrame(c, time.Now()); frame != nil {
		s.events.publish(frame)
	}
}

func (s *Server) canvasMutation(w http.ResponseWriter, r *http.Request, kind string, mutate func(canvas.Ref, canvas.EditOp) (canvas.EditResult, error)) {
	ref, ok := s.canvasRef(w, r, true)
	if !ok {
		return
	}
	op, err := canvasOp(r, kind)
	if err != nil {
		writeSubagentsError(w, http.StatusBadRequest, err.Error())
		return
	}
	delete(op, "op")
	res, err := mutate(ref, op)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) canvasMetadata(w http.ResponseWriter, r *http.Request) {
	s.canvasMutation(w, r, "metadata", canvas.SetStartNode)
}
func (s *Server) canvasOrganize(w http.ResponseWriter, r *http.Request) {
	s.canvasMutation(w, r, "organize", canvas.Organize)
}
func (s *Server) canvasEncapsulate(w http.ResponseWriter, r *http.Request) {
	s.canvasMutation(w, r, "encapsulate", canvas.Encapsulate)
}
