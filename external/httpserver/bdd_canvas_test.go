//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/tgfake/pkg/llmstub"
	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/canvas"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type canvasFeature struct {
	root   string
	cwd    string
	sid    string
	model  *httptest.Server
	srv    *Server
	ts     *httptest.Server
	cancel context.CancelFunc

	mu     sync.Mutex
	events []sseFrame

	frame canvasFrameJSON
	file  string

	nodeID     string
	nodeText   string
	edgeID     string
	undoToken  string
	sketchFile string
}

func (s *canvasFeature) reset() error {
	s.close()
	root, err := os.MkdirTemp("", "coddy-canvas-bdd-*")
	if err != nil {
		return err
	}
	*s = canvasFeature{root: root}
	return nil
}

func (s *canvasFeature) close() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.ts != nil {
		s.ts.Close()
	}
	if s.srv != nil {
		s.srv.Drain()
	}
	if s.model != nil {
		s.model.Close()
	}
	if s.root != "" {
		_ = os.RemoveAll(s.root)
	}
}

func (s *canvasFeature) chatWithShopPage(dir string) error {
	stub := &llmstub.Server{Model: "coddy-demo", StripTags: []string{"turn_context"}, Rules: []llmstub.Rule{
		{Match: "show the shop on the canvas", Tool: &llmstub.ToolCall{Name: "canvas_show", Arguments: json.RawMessage(`{"path":"` + dir + `/index.html","title":"Shop"}`)}, Answer: "The shop is on the canvas."},
		{Match: "check the canvas", Tool: &llmstub.ToolCall{Name: "canvas_inspect", Arguments: json.RawMessage(`{}`)}, Answer: "The cart script throws."},
		{Match: "open the design board", Tool: &llmstub.ToolCall{Name: "canvas_show", Arguments: json.RawMessage(`{"path":"design/shop.canvas"}`)}, Answer: "The design board is on the canvas."},
	}}
	s.model = httptest.NewServer(stub.Handler())
	home := filepath.Join(s.root, "home")
	s.cwd = filepath.Join(s.root, "work")
	for _, d := range []string{home, filepath.Join(s.cwd, dir)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	files := map[string]string{
		dir + "/index.html": `<!doctype html><html><head><title>Shop</title><script type="module" src="app.js"></script></head><body><button id="add">Add to cart</button></body></html>`,
		dir + "/app.js":     "document.getElementById('add').onclick = () => cart.push(1);\n",
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(s.cwd, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			return err
		}
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: home, CWD: s.cwd},
		Providers: []config.ProviderConfig{{Name: "stub", Type: "openai", UsageLimitsPanel: new(bool), APIBase: s.model.URL + "/v1", APIKey: "sk-stub"}},
		Models:    []config.ModelEntry{{Model: "stub/coddy-demo", MaxContextTokens: 131072}},
		Agent:     config.Agent{Model: "stub/coddy-demo"},
	}
	log := slog.New(slog.DiscardHandler)
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
		return agent.NewAgent(cfg, st, snd, log).Run(ctx, prompt)
	}
	store := &session.FileStore{Root: filepath.Join(s.root, "sessions")}
	mgr := session.NewManager(cfg, noopSender{}, runner, log, s.cwd, store)
	s.srv = New(cfg, mgr, log, s.cwd)
	s.ts = httptest.NewServer(s.srv.Handler())
	res, err := mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: s.cwd})
	if err != nil {
		return err
	}
	s.sid = res.SessionID
	return nil
}

func (s *canvasFeature) browserFollowsEvents() error {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.ts.URL+"/coddy/events", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return fmt.Errorf("GET /coddy/events: %s", res.Status)
	}
	ready := make(chan struct{})
	go func() {
		defer func() { _ = res.Body.Close() }()
		var once sync.Once
		readSSEStream(res.Body, func(f sseFrame) {
			if f.event == "ready" {
				once.Do(func() { close(ready) })
			}
			s.mu.Lock()
			s.events = append(s.events, f)
			s.mu.Unlock()
		})
	}()
	select {
	case <-ready:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("the events stream never became ready")
	}
}

func (s *canvasFeature) personAsks(text string) error {
	body, _ := json.Marshal(map[string]any{"model": "agent", "input": text, "stream": true})
	req, err := http.NewRequest(http.MethodPost, s.ts.URL+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Coddy-Session-ID", s.sid)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the turn answered %s:\n%s", res.Status, raw)
	}
	return nil
}

func (s *canvasFeature) readBoard() (canvasBoardJSON, error) {
	var b canvasBoardJSON
	res, err := http.Get(s.ts.URL + "/coddy/sessions/" + s.sid + "/canvas")
	if err != nil {
		return b, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		return b, fmt.Errorf("GET canvas: %s %s", res.Status, raw)
	}
	return b, json.NewDecoder(res.Body).Decode(&b)
}

func (s *canvasFeature) canvasHoldsOneFrame(file, path string, width, height int) error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	if b.File != file || !b.Current {
		return fmt.Errorf("the chat's canvas is %q (current %v), want %q", b.File, b.Current, file)
	}
	raw, err := os.ReadFile(filepath.Join(s.cwd, filepath.FromSlash(file)))
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), `"file":"`+path+`"`) {
		return fmt.Errorf("%s has no file node for the page:\n%s", file, raw)
	}
	s.file = b.File
	if len(b.Frames) != 1 {
		return fmt.Errorf("the canvas holds %d frames: %+v", len(b.Frames), b.Frames)
	}
	f := b.Frames[0]
	if f.Path != path || f.Width != width || f.Height != height || f.Title != "Shop" || f.AddedBy != "agent" {
		return fmt.Errorf("frame %+v", f)
	}
	s.frame = f
	return nil
}

func (s *canvasFeature) eventsAnnouncedAdded() error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		for _, f := range s.events {
			if f.event == "canvas_changed" && strings.Contains(f.data, s.frame.ID) && strings.Contains(f.data, `"reason":"added"`) && strings.Contains(f.data, s.sid) {
				s.mu.Unlock()
				return nil
			}
		}
		s.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("no canvas_changed event for %s", s.frame.ID)
}

func (s *canvasFeature) get(rel string, headers map[string]string) (*http.Response, string, error) {
	req, err := http.NewRequest(http.MethodGet, s.ts.URL+rel, nil)
	if err != nil {
		return nil, "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw), nil
}

func (s *canvasFeature) frameServesThePage() error {
	res, body, err := s.get(s.frame.URL, nil)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `<script src=".coddy/bridge.js"></script>`) || !strings.Contains(body, "Add to cart") {
		return fmt.Errorf("page %s:\n%s", res.Status, body)
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") {
		return fmt.Errorf("CSP %q", csp)
	}
	if res.Header.Get("Referrer-Policy") != "no-referrer" {
		return fmt.Errorf("referrer policy %q", res.Header.Get("Referrer-Policy"))
	}
	return nil
}

func (s *canvasFeature) moduleLoadsFromOpaqueOrigin() error {
	base := strings.TrimSuffix(s.frame.URL, "index.html")
	res, body, err := s.get(base+"app.js", map[string]string{"Origin": "null"})
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Access-Control-Allow-Origin") != "*" || !strings.Contains(body, "cart.push") {
		return fmt.Errorf("module %s %v", res.Status, res.Header)
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") {
		return fmt.Errorf("module type %q", res.Header.Get("Content-Type"))
	}
	return nil
}

func (s *canvasFeature) personAsked(text string) error {
	if err := s.personAsks(text); err != nil {
		return err
	}
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	if len(b.Frames) != 1 {
		return fmt.Errorf("the canvas holds %d frames", len(b.Frames))
	}
	s.frame, s.file = b.Frames[0], b.File
	return nil
}

func (s *canvasFeature) browserReportsError(message string) error {
	body, _ := json.Marshal(map[string]any{
		"stamp": s.frame.Stamp, "loaded": true, "title": "Shop",
		"console": []map[string]any{{"level": "error", "message": message, "source": "app.js", "line": 1}},
	})
	res, err := http.Post(s.ts.URL+"/coddy/sessions/"+s.sid+"/canvas/frames/"+s.frame.ID+"/report?file="+s.file, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("report: %s", res.Status)
	}
	return nil
}

func (s *canvasFeature) agentReadPageOutput(message string) error {
	defer canvas.DefaultReports().Forget(s.sid, canvas.NodeKey(s.file, s.frame.ID))
	st := s.srv.mgr.SessionByID(s.sid)
	if st == nil {
		return fmt.Errorf("no session")
	}
	for _, m := range st.GetMessages() {
		if m.Role != llm.RoleTool || !strings.Contains(m.Content, "<page_console") {
			continue
		}
		if strings.Contains(m.Content, message) && strings.Contains(m.Content, "untrusted output of the page") && strings.Contains(m.Content, "for the current files") {
			return nil
		}
		return fmt.Errorf("canvas_inspect result:\n%s", m.Content)
	}
	return fmt.Errorf("no canvas_inspect result quoting the page's console")
}

func (s *canvasFeature) personRemovesFrame() error {
	req, _ := http.NewRequest(http.MethodDelete, s.ts.URL+"/coddy/sessions/"+s.sid+"/canvas/frames/"+s.frame.ID+"?file="+s.file, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("remove: %s", res.Status)
	}
	return nil
}

func (s *canvasFeature) addressRefused() error {
	res, body, err := s.get(s.frame.URL, nil)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("the removed frame's address answered %s:\n%s", res.Status, body)
	}
	return nil
}

func (s *canvasFeature) stillInWorkspace(rel string) error {
	_, err := os.Stat(filepath.Join(s.cwd, filepath.FromSlash(rel)))
	return err
}

// obsidianNote is the text card of the Obsidian canvas, with a key of
// Obsidian's own that Coddy does not read.
const obsidianNote = `{"id":"6e0d3c2b1a0f9e8d","type":"text","text":"Checkout has two steps","x":-420,"y":0,"width":320,"height":140,"color":"5","styleAttributes":{"textAlign":"center"}}`

func (s *canvasFeature) obsidianCanvas(rel string) error {
	doc := "{\n\t\"nodes\":[\n\t\t" + obsidianNote + ",\n" +
		"\t\t{\"id\":\"1d2c3b4a5f6e7d8c\",\"type\":\"file\",\"file\":\"site/index.html\",\"x\":0,\"y\":0,\"width\":390,\"height\":844}\n\t],\n" +
		"\t\"edges\":[\n\t\t{\"id\":\"a0b1c2d3e4f5a6b7\",\"fromNode\":\"6e0d3c2b1a0f9e8d\",\"fromSide\":\"right\",\"toNode\":\"1d2c3b4a5f6e7d8c\",\"toSide\":\"left\",\"label\":\"opens\"}\n\t]\n}\n"
	p := filepath.Join(s.cwd, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(doc), 0o644)
}

func (s *canvasFeature) canvasIsTheFile(rel string) error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	if b.File != rel || !b.Current || b.Error != "" {
		return fmt.Errorf("the canvas is not %s: %q %v %q", rel, b.File, b.Current, b.Error)
	}
	s.file = b.File
	if len(b.Frames) != 1 || b.Frames[0].Path != "site/index.html" || b.Frames[0].Device != canvas.DevicePhone {
		return fmt.Errorf("frames %+v", b.Frames)
	}
	if len(b.Items) != 1 || b.Items[0].Type != canvas.NodeText || b.Items[0].Color != "5" {
		return fmt.Errorf("items %+v", b.Items)
	}
	if len(b.Edges) != 1 || b.Edges[0].Label != "opens" || b.Edges[0].ToNode != b.Frames[0].ID {
		return fmt.Errorf("edges %+v", b.Edges)
	}
	s.frame = b.Frames[0]
	return nil
}

func (s *canvasFeature) personMovesTheNote() error {
	req, _ := http.NewRequest(http.MethodPatch, s.ts.URL+"/coddy/sessions/"+s.sid+"/canvas/nodes?file="+s.file, strings.NewReader(`{"nodes":[{"id":"6e0d3c2b1a0f9e8d","x":-460,"y":60}]}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("move the note: %s", res.Status)
	}
	return nil
}

func (s *canvasFeature) fileHoldsTheMovedNote(rel string) error {
	raw, err := os.ReadFile(filepath.Join(s.cwd, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	// As Obsidian writes a node it changed that holds an object: one key a
	// line, the geometry after the other keys, the colour last.
	moved := "\t\t{\n" +
		"\t\t\t\"id\":\"6e0d3c2b1a0f9e8d\",\n" +
		"\t\t\t\"type\":\"text\",\n" +
		"\t\t\t\"text\":\"Checkout has two steps\",\n" +
		"\t\t\t\"styleAttributes\":{\"textAlign\":\"center\"},\n" +
		"\t\t\t\"x\":-460,\n\t\t\t\"y\":60,\n\t\t\t\"width\":320,\n\t\t\t\"height\":140,\n" +
		"\t\t\t\"color\":\"5\"\n" +
		"\t\t},"
	if !strings.Contains(string(raw), moved) {
		return fmt.Errorf("the file does not hold the moved note as Obsidian writes it:\n%s", raw)
	}
	if !strings.Contains(string(raw), `"label":"opens"`) {
		return fmt.Errorf("the edge lost its label:\n%s", raw)
	}
	return nil
}

// personTrustsTheBoard is the person answering the dialog of a held board:
// the digest of the pages it named goes back with the approval.
func (s *canvasFeature) personTrustsTheBoard() error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	if b.Trust == nil || b.Trust.Digest == "" {
		return fmt.Errorf("the board offers no trust decision: %+v", b.Trust)
	}
	body, _ := json.Marshal(map[string]string{"digest": b.Trust.Digest})
	res, err := http.Post(s.ts.URL+"/coddy/sessions/"+s.sid+"/canvas/trust?file="+b.File, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		return fmt.Errorf("trust the board: %s %s", res.Status, raw)
	}
	return nil
}

func (s *canvasFeature) canvasListsShopPageHeld() error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	if len(b.Frames) != 1 || b.Frames[0].Path != "site/index.html" {
		return fmt.Errorf("frames %+v", b.Frames)
	}
	f := b.Frames[0]
	if !f.Held || f.URL != "" {
		return fmt.Errorf("the page of a board that came with the checkout runs: %+v", f)
	}
	if b.Trust == nil || b.Trust.Policy != config.ProjectTrustAsk || b.Trust.Trusted {
		return fmt.Errorf("trust %+v", b.Trust)
	}
	return nil
}

func (s *canvasFeature) canvasListsShopPageLive() error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	if len(b.Frames) != 1 || b.Frames[0].Held || b.Frames[0].URL == "" {
		return fmt.Errorf("frames %+v", b.Frames)
	}
	s.frame, s.file = b.Frames[0], b.File
	return nil
}

// canvasPost runs a canvas write route and answers its EditResult body.
func (s *canvasFeature) canvasPost(route, body string) (canvas.EditResult, error) {
	var res canvas.EditResult
	req, err := http.NewRequest(http.MethodPost, s.ts.URL+"/coddy/sessions/"+s.sid+"/canvas/"+route, strings.NewReader(body))
	if err != nil {
		return res, err
	}
	req.Header.Set("Content-Type", "application/json")
	got, err := http.DefaultClient.Do(req)
	if err != nil {
		return res, err
	}
	defer func() { _ = got.Body.Close() }()
	raw, _ := io.ReadAll(got.Body)
	if got.StatusCode != http.StatusOK {
		return res, fmt.Errorf("%s: %s %s", route, got.Status, raw)
	}
	return res, json.Unmarshal(raw, &res)
}

func (s *canvasFeature) personAddsCard(text string) error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"type": "text", "text": text, "x": -760, "y": 220, "width": 280, "height": 120})
	res, err := s.canvasPost("nodes?file="+b.File, string(body))
	if err != nil {
		return err
	}
	if res.ID == "" || res.Stamp == "" || res.Undo == "" {
		return fmt.Errorf("the add answered %+v", res)
	}
	s.nodeID, s.nodeText, s.file = res.ID, text, b.File
	return nil
}

func (s *canvasFeature) fileHoldsNewCard(rel, text string) error {
	raw, err := os.ReadFile(filepath.Join(s.cwd, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), `"id":"`+s.nodeID+`"`) || !strings.Contains(string(raw), `"text":"`+text+`"`) {
		return fmt.Errorf("%s does not hold the card %q (%s):\n%s", rel, s.nodeID, text, raw)
	}
	return nil
}

func (s *canvasFeature) personWritesInCard(text string) error {
	body, _ := json.Marshal(map[string]any{"nodes": []map[string]any{{"id": s.nodeID, "text": text, "expect": map[string]any{"text": s.nodeText}}}})
	req, err := http.NewRequest(http.MethodPatch, s.ts.URL+"/coddy/sessions/"+s.sid+"/canvas/nodes?file="+s.file, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("write in the card: %s", res.Status)
	}
	s.nodeText = text
	return nil
}

func (s *canvasFeature) fileHoldsCardText(rel string) error {
	raw, err := os.ReadFile(filepath.Join(s.cwd, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), `"text":"`+s.nodeText+`"`) {
		return fmt.Errorf("%s does not hold the card's text %q whole:\n%s", rel, s.nodeText, raw)
	}
	return nil
}

func (s *canvasFeature) personConnectsCard() error {
	body, _ := json.Marshal(map[string]any{"fromNode": s.nodeID, "fromSide": "right", "toNode": s.frame.ID, "toSide": "left"})
	res, err := s.canvasPost("edges?file="+s.file, string(body))
	if err != nil {
		return err
	}
	if res.ID == "" {
		return fmt.Errorf("the edge answered %+v", res)
	}
	s.edgeID = res.ID
	return nil
}

func (s *canvasFeature) fileHoldsCardEdge(rel string) error {
	raw, err := os.ReadFile(filepath.Join(s.cwd, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), `"id":"`+s.edgeID+`"`) || !strings.Contains(string(raw), `"fromNode":"`+s.nodeID+`"`) || !strings.Contains(string(raw), `"toNode":"`+s.frame.ID+`"`) {
		return fmt.Errorf("%s does not hold the edge %s from %s to %s:\n%s", rel, s.edgeID, s.nodeID, s.frame.ID, raw)
	}
	return nil
}

func (s *canvasFeature) personDeletesCard() error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"nodes": []map[string]any{{"id": s.nodeID, "edges": []string{s.edgeID}}}, "stamp": b.Stamp})
	res, err := s.canvasPost("delete?file="+s.file, string(body))
	if err != nil {
		return err
	}
	if res.Undo == "" {
		return fmt.Errorf("the deletion carries no undo: %+v", res)
	}
	s.undoToken = res.Undo
	return nil
}

func (s *canvasFeature) canvasWithoutCard() error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	for _, item := range b.Items {
		if item.ID == s.nodeID {
			return fmt.Errorf("the card %s is still on the board", s.nodeID)
		}
	}
	for _, edge := range b.Edges {
		if edge.ID == s.edgeID {
			return fmt.Errorf("the edge %s is still on the board", s.edgeID)
		}
	}
	return nil
}

func (s *canvasFeature) personRestoresDeletion() error {
	body, _ := json.Marshal(map[string]any{"undo": s.undoToken})
	_, err := s.canvasPost("restore?file="+s.file, string(body))
	return err
}

func (s *canvasFeature) fileHoldsCardAndEdge(rel, text string) error {
	raw, err := os.ReadFile(filepath.Join(s.cwd, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	for _, part := range []string{`"id":"` + s.nodeID + `"`, `"id":"` + s.edgeID + `"`, `"text":"` + text + `"`} {
		if !strings.Contains(string(raw), part) {
			return fmt.Errorf("%s misses %s after the restore:\n%s", rel, part, raw)
		}
	}
	return nil
}

func (s *canvasFeature) personSketches() error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	body := `{"shapes":[{"kind":"rect","color":"#ff0000","width":4,"a":{"x":-390,"y":150},"b":{"x":-140,"y":240}}],"over":["6e0d3c2b1a0f9e8d"],"stamp":"` + b.Stamp + `"}`
	res, err := s.canvasPost("sketches?file="+b.File, body)
	if err != nil {
		return err
	}
	if res.ID == "" || !strings.HasSuffix(res.File, ".svg") {
		return fmt.Errorf("the sketch answered %+v", res)
	}
	s.nodeID, s.sketchFile, s.file = res.ID, res.File, b.File
	return nil
}

func (s *canvasFeature) fileHoldsSketchNode(rel string) error {
	raw, err := os.ReadFile(filepath.Join(s.cwd, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), `"id":"`+s.nodeID+`"`) || !strings.Contains(string(raw), `"file":"`+s.sketchFile+`"`) {
		return fmt.Errorf("%s holds no picture node for the sketch %s:\n%s", rel, s.sketchFile, raw)
	}
	return nil
}

func (s *canvasFeature) sketchSVGInWorkspace() error {
	if s.sketchFile == "" {
		return fmt.Errorf("no sketch was saved")
	}
	_, err := os.Stat(filepath.Join(s.cwd, filepath.FromSlash(s.sketchFile)))
	return err
}

func initializeCanvasScenario(sc *godog.ScenarioContext) {
	s := &canvasFeature{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) { return ctx, s.reset() })
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		s.close()
		return ctx, nil
	})
	sc.Step(`^a chat whose agent is a scripted model, in a workspace with a shop page in "([^"]*)"$`, s.chatWithShopPage)
	sc.Step(`^a browser following the server's events$`, s.browserFollowsEvents)
	sc.Step(`^the person asks "([^"]*)"$`, s.personAsks)
	sc.Step(`^the person asked "([^"]*)"$`, s.personAsked)
	sc.Step(`^the chat's canvas is the new file "([^"]*)" holding one frame for "([^"]*)" at (\d+)x(\d+)$`, s.canvasHoldsOneFrame)
	sc.Step(`^the events stream announced the frame as added$`, s.eventsAnnouncedAdded)
	sc.Step(`^the frame's address serves the page with the bridge under a sandbox policy$`, s.frameServesThePage)
	sc.Step(`^the frame's module script loads from the frame's opaque origin$`, s.moduleLoadsFromOpaqueOrigin)
	sc.Step(`^the browser reports the frame hidden by a collapsed group$`, s.reportCollapsed)
	sc.Step(`^the canvas summary says the frame is hidden by a collapsed group$`, s.summaryCollapsed)
	sc.Step(`^the browser reports the console error "([^"]*)" for the frame's current files$`, s.browserReportsError)
	sc.Step(`^the agent read "([^"]*)" as untrusted output of the page$`, s.agentReadPageOutput)
	sc.Step(`^the person takes the frame off the canvas$`, s.personRemovesFrame)
	sc.Step(`^the frame's address is refused$`, s.addressRefused)
	sc.Step(`^"([^"]*)" is still in the workspace$`, s.stillInWorkspace)
	sc.Step(`^the workspace has an Obsidian canvas "([^"]*)" with a note linked to the shop page$`, s.obsidianCanvas)
	sc.Step(`^the canvas of the chat is "([^"]*)" with the shop page as a live frame, the note and the edge$`, s.canvasIsTheFile)
	sc.Step(`^the person moves the note on the canvas$`, s.personMovesTheNote)
	sc.Step(`^the person trusts the pages of the board$`, s.personTrustsTheBoard)
	sc.Step(`^the canvas lists the shop page as held, with no address$`, s.canvasListsShopPageHeld)
	sc.Step(`^the canvas lists the shop page as a live frame$`, s.canvasListsShopPageLive)
	sc.Step(`^"([^"]*)" holds the note at its new place and every key Coddy does not know$`, s.fileHoldsTheMovedNote)
	sc.Step(`^the person adds a card "([^"]*)" to the canvas$`, s.personAddsCard)
	sc.Step(`^"([^"]*)" holds the new card "([^"]*)"$`, s.fileHoldsNewCard)
	sc.Step(`^the person writes "([^"]*)" in the new card$`, s.personWritesInCard)
	sc.Step(`^"([^"]*)" holds the card's new text whole$`, s.fileHoldsCardText)
	sc.Step(`^the person connects the new card to the shop frame$`, s.personConnectsCard)
	sc.Step(`^"([^"]*)" holds an edge from the new card to the shop frame$`, s.fileHoldsCardEdge)
	sc.Step(`^the person deletes the new card from the canvas$`, s.personDeletesCard)
	sc.Step(`^the canvas holds neither the new card nor its edge$`, s.canvasWithoutCard)
	sc.Step(`^the person restores the deletion$`, s.personRestoresDeletion)
	sc.Step(`^"([^"]*)" holds the card "([^"]*)" and its edge again$`, s.fileHoldsCardAndEdge)
	sc.Step(`^the person sketches a rectangle over the note$`, s.personSketches)
	sc.Step(`^"([^"]*)" holds a picture node for the sketch$`, s.fileHoldsSketchNode)
	sc.Step(`^the sketch's svg is in the workspace$`, s.sketchSVGInWorkspace)
}

func TestCanvasFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "canvas",
		ScenarioInitializer: initializeCanvasScenario,
		Options:             &godog.Options{Format: "pretty", Paths: []string{"../../features/canvas.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("canvas feature suite failed")
	}
}

func (s *canvasFeature) reportCollapsed() error {
	body := bytes.NewBufferString(`{"hidden":"collapsed"}`)
	res, err := http.Post(s.ts.URL+"/coddy/sessions/"+s.sid+"/canvas/frames/"+s.frame.ID+"/report?file="+s.file, "application/json", body)
	if err != nil {
		return err
	}
	if err := res.Body.Close(); err != nil {
		return err
	}
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("report: %s", res.Status)
	}
	return nil
}

func (s *canvasFeature) summaryCollapsed() error {
	b, err := s.readBoard()
	if err != nil {
		return err
	}
	if len(b.Frames) != 1 || b.Frames[0].Report == nil || b.Frames[0].Report.Hidden != "collapsed" {
		return fmt.Errorf("hidden report missing from %d frame(s)", len(b.Frames))
	}
	return nil
}
