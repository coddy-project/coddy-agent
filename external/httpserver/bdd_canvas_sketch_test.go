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
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/canvas"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	sketchPNG      = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	sourceDiagram  = "```mermaid\ngraph LR\nA --> B\n```"
	revisedDiagram = "```mermaid\ngraph LR\nStart --> End\n```"
	changeMarks    = "Change what it marks"
)

// The script advances only on actual tool results. In particular it never gets
// the Examples column from the test client: it has to read the question reply.
type sketchModel struct {
	node   canvas.Item
	stamp  string
	marked bool
}

func (p *sketchModel) Complete(ctx context.Context, msgs []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	return p.Stream(ctx, msgs, tools, func(llm.StreamChunk) {})
}

func (p *sketchModel) Stream(_ context.Context, msgs []llm.Message, tools []llm.ToolDefinition, send func(llm.StreamChunk)) (*llm.Response, error) {
	finish := func(text string) (*llm.Response, error) {
		send(llm.StreamChunk{TextDelta: text})
		return &llm.Response{Content: text, StopReason: "end_turn"}, nil
	}
	if len(tools) == 0 {
		return finish("Sketch")
	}
	call := func(id, name string, args any) (*llm.Response, error) {
		if !slices.ContainsFunc(tools, func(t llm.ToolDefinition) bool { return t.Name == name }) {
			return finish("Missing tool: " + name)
		}
		data, err := json.Marshal(args)
		if err != nil {
			return nil, err
		}
		tc := llm.ToolCall{ID: id, Name: name, InputJSON: string(data)}
		send(llm.StreamChunk{ToolCall: &tc})
		return &llm.Response{ToolCalls: []llm.ToolCall{tc}, StopReason: "tool_use"}, nil
	}
	edit := func(id string, ops ...canvas.EditOp) (*llm.Response, error) {
		return call(id, "canvas_edit", map[string]any{"file": "board.canvas", "ops": ops})
	}
	var last, choice, frame string
	var group canvas.EditResult
	var image bool
	for _, m := range msgs {
		if m.Role == llm.RoleUser && strings.Contains(m.Content, p.node.ID) && strings.Contains(m.Content, p.node.File) &&
			strings.Contains(m.Content, "board.canvas") && len(m.ImageParts) == 1 && m.ImageParts[0].DataURL == sketchPNG {
			image = true
		}
		if m.Role != llm.RoleTool {
			continue
		}
		last = m.ToolCallID
		switch last {
		case "choose":
			var answer acp.QuestionResult
			if json.Unmarshal([]byte(m.Content), &answer) != nil || len(answer.Answers) != 1 || len(answer.Answers[0]) != 1 {
				return finish("Bad answer: " + m.Content)
			}
			choice = answer.Answers[0][0]
		case "group":
			if json.Unmarshal([]byte(m.Content), &group) != nil || group.IDs["box"] == "" {
				return finish("Bad group: " + m.Content)
			}
		case "show":
			if _, err := fmt.Sscanf(m.Content, "Canvas frame %s", &frame); err != nil {
				return finish("Bad frame: " + m.Content)
			}
		case "apply":
			if strings.Contains(m.Content, "conflict (409)") && strings.Contains(m.Content, `"diagram"`) {
				return finish("Conflict on diagram")
			}
			var result canvas.EditResult
			if json.Unmarshal([]byte(m.Content), &result) != nil || result.Undo == "" {
				return finish("Bad edit: " + m.Content)
			}
			return finish("Sketch complete")
		}
	}
	if !image {
		return finish("Missing sketch text or PNG")
	}
	switch last {
	case "":
		labels := []string{"Mermaid diagram", "movable diagram", "live page", "SVG picture"}
		if p.marked {
			labels = append([]string{changeMarks}, labels...)
		}
		var options []map[string]string
		for _, label := range labels {
			options = append(options, map[string]string{"label": label})
		}
		return call("choose", "question", map[string]any{"questions": []any{map[string]any{"question": "I see a flow. What should I make?", "options": options}}})
	case "choose":
		switch choice {
		case changeMarks:
			return edit("apply",
				canvas.EditOp{"op": "patch_node", "id": "diagram", "text": revisedDiagram, "expect": map[string]string{"text": sourceDiagram}},
				canvas.EditOp{"op": "patch_node", "id": "a", "text": "Start", "expect": map[string]string{"text": "A"}},
				canvas.EditOp{"op": "patch_node", "id": "b", "text": "End", "expect": map[string]string{"text": "B"}},
				canvas.EditOp{"op": "delete", "stamp": p.stamp, "edges": []any{map[string]string{"id": "crossed"}}},
			)
		case "live page":
			return call("write", "write", map[string]string{"path": "flow/index.html", "content": "<h1>Flow</h1>"})
		case "SVG picture":
			return call("write", "write", map[string]string{"path": "flow.svg", "content": `<svg xmlns="http://www.w3.org/2000/svg"><circle r="10"/></svg>`})
		}
	case "write":
		if choice == "live page" {
			return call("show", "canvas_show", map[string]string{"file": "board.canvas", "path": "flow/index.html"})
		}
	case "group":
		x, y := group.X+40, group.Y+40
		switch choice {
		case "live page":
			return edit("apply", canvas.EditOp{"op": "patch_node", "id": frame, "x": x, "y": y})
		case "SVG picture":
			return edit("apply", canvas.EditOp{"op": "add_node", "type": "file", "file": "flow.svg", "x": x, "y": y})
		case "Mermaid diagram":
			return edit("apply", canvas.EditOp{"op": "add_node", "type": "text", "text": sourceDiagram, "x": x, "y": y})
		case "movable diagram":
			return edit("apply",
				canvas.EditOp{"op": "add_node", "type": "text", "local": "a", "text": "A", "x": x, "y": y},
				canvas.EditOp{"op": "add_node", "type": "text", "local": "b", "text": "B", "x": x + 500, "y": y},
				canvas.EditOp{"op": "add_edge", "fromNode": "a", "fromSide": "right", "toNode": "b", "toSide": "left"},
			)
		}
		return finish("Unexpected answer: " + choice)
	}
	return edit("group",
		canvas.EditOp{"op": "add_node", "local": "box", "type": "group", "near": p.node.ID, "width": 1500, "height": 1000, "label": choice},
		canvas.EditOp{"op": "add_edge", "fromNode": p.node.ID, "fromSide": "right", "toNode": "box", "toSide": "left"},
	)
}

type sketchFeature struct {
	canvasFeature
	script        sketchModel
	ref           canvas.Ref
	before, after canvas.Board
	svg           []byte
	stream        *http.Response
}

func (s *sketchFeature) setup(marked bool) error {
	if err := s.reset(); err != nil {
		return err
	}
	s.cwd = filepath.Join(s.root, "work")
	if err := os.MkdirAll(s.cwd, 0700); err != nil {
		return err
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: filepath.Join(s.root, "home"), CWD: s.cwd},
		Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}},
		Models:    []config.ModelEntry{{Model: "fake/sketch", Multimodal: true, MaxContextTokens: 131072}},
		Agent:     config.Agent{Model: "fake/sketch", MaxTurns: 8},
	}
	cfg.Tools.PermissionMode = config.PermModeAsk
	log := slog.New(slog.DiscardHandler)
	factory := func(llm.ProviderInput) (llm.Provider, error) { return &s.script, nil }
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
		a := agent.NewAgent(cfg, st, snd, log)
		a.SetProviderFactory(factory)
		return a.Run(ctx, prompt)
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, log, s.cwd, &session.FileStore{Root: filepath.Join(s.root, "sessions")})
	s.srv = New(cfg, mgr, log, s.cwd)
	s.srv.agentProviderFactory = factory
	s.ts = httptest.NewServer(s.srv.Handler())
	res, err := mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: s.cwd})
	if err != nil {
		return err
	}
	s.sid = res.SessionID
	s.ref = canvas.Ref{Workspace: s.cwd, Bundle: canvas.BoardBundle(mgr.SessionByID(s.sid).GetPersistedSessionDir()), File: "board.canvas"}
	data := `{"nodes":[],"edges":[]}`
	req := canvas.SketchRequest{Shapes: []json.RawMessage{json.RawMessage(`{"kind":"arrow","color":"#101010","width":4,"a":{"x":0,"y":0},"b":{"x":500,"y":200}}`)}}
	if marked {
		data = fmt.Sprintf(`{"nodes":[
{"id":"diagram","type":"text","text":%q,"x":0,"y":0,"width":400,"height":80},
{"id":"a","type":"text","text":"A","x":0,"y":100,"width":100,"height":100},
{"id":"b","type":"text","text":"B","x":400,"y":100,"width":100,"height":100}],"edges":[
{"id":"crossed","fromNode":"a","toNode":"b","fromSide":"right","toSide":"left"}]}`, sourceDiagram)
		req.Over = []string{"diagram", "a", "b"}
		req.Shapes = append(req.Shapes, json.RawMessage(`{"kind":"pen","color":"#101010","width":4,"points":[{"x":225,"y":125},{"x":275,"y":175},{"x":275,"y":125},{"x":225,"y":175}]}`))
	}
	if err := os.WriteFile(filepath.Join(s.cwd, s.ref.File), []byte(data), 0600); err != nil {
		return err
	}
	saved, err := canvas.SaveSketch(s.ref, req)
	if err != nil {
		return err
	}
	s.before, err = canvas.Load(s.ref)
	if err != nil {
		return err
	}
	for _, n := range s.before.Items {
		if n.ID == saved.ID && n.Sketch {
			s.script = sketchModel{node: n, marked: marked, stamp: saved.Stamp}
			s.svg, err = os.ReadFile(filepath.Join(s.cwd, n.File))
			return err
		}
	}
	return fmt.Errorf("no saved sketch %s", saved.ID)
}

func (s *sketchFeature) send() error {
	n := s.script.node
	text := fmt.Sprintf("A flow on board.canvas, sketch %s %s at %d,%d %dx%d", n.ID, n.File, n.X, n.Y, n.Width, n.Height)
	if s.script.marked {
		text += "\ndiagram: " + sourceDiagram + "\na: A, b: B, crossed: a -> b"
	}
	body, err := json.Marshal(map[string]any{
		"model": "agent", "stream": true, "metadata": map[string]string{"surface": "webui"},
		"input": text, "inline_files": []any{map[string]string{"name": "sketch.png", "data_url": sketchPNG}},
	})
	if err != nil {
		return err
	}
	// This covers the entire turn, including the permission round trips and
	// the live page's write, show and two edits on a loaded Windows runner.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	s.cancel = func() {
		cancel()
		// Disconnecting the stream leaves a web turn waiting for its next reply.
		s.srv.mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: s.sid})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ts.URL+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Coddy-Session-ID", s.sid)
	s.stream, err = s.ts.Client().Do(req)
	return err
}

func (s *sketchFeature) post(route string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(s.stream.Request.Context(), http.MethodPost, s.ts.URL+"/coddy/sessions/"+s.sid+"/"+route, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.ts.Client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s: %s %s", route, resp.Status, raw)
	}
	return nil
}

func (s *sketchFeature) answer(choice string) error {
	return s.answerExpect(choice, "Sketch complete")
}

func (s *sketchFeature) answerExpect(choice, want string) error {
	defer func() { _ = s.stream.Body.Close() }()
	var asked, approved, done bool
	var err error
	var trace strings.Builder
	if s.stream.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(s.stream.Body)
		return fmt.Errorf("turn: %s %s", s.stream.Status, raw)
	}
	readSSEStream(s.stream.Body, func(f sseFrame) {
		defer func() {
			if err != nil {
				s.cancel()
			}
		}()
		if err != nil {
			return
		}
		if strings.Contains(f.data, `"choices"`) || strings.Contains(f.data, `"error"`) {
			trace.WriteString(f.data + "\n")
		}
		switch f.event {
		case "question":
			var q acp.QuestionRequestParams
			if err = json.Unmarshal([]byte(f.data), &q); err != nil {
				return
			}
			if asked || len(q.Questions) != 1 || len(q.Questions[0].Options) == 0 || (s.script.marked && q.Questions[0].Options[0].Label != changeMarks) {
				err = fmt.Errorf("unexpected question %s", f.data)
				return
			}
			for _, o := range q.Questions[0].Options {
				if o.Label == choice {
					asked = true
					err = s.post("question", map[string]any{"requestId": q.RequestID, "answers": [][]string{{choice}}})
					return
				}
			}
			err = fmt.Errorf("missing choice %q", choice)
		case "permission":
			var p struct{ ToolCall struct{ ToolCallID string } }
			if err = json.Unmarshal([]byte(f.data), &p); err != nil {
				return
			}
			approved = approved || p.ToolCall.ToolCallID == "apply"
			err = s.post("permission", map[string]string{"toolCallId": p.ToolCall.ToolCallID, "optionId": "allow"})
		default:
			done = done || strings.Contains(f.data, want)
		}
	})
	if err != nil {
		return err
	}
	if !asked || !done || (s.script.marked && !approved) {
		if cause := s.stream.Request.Context().Err(); cause != nil {
			return fmt.Errorf("sketch turn (asked=%v approved=%v): %w", asked, approved, cause)
		}
		return fmt.Errorf("incomplete interaction (asked=%v approved=%v): %.4500s", asked, approved, trace.String())
	}
	s.after, err = canvas.Load(s.ref)
	return err
}

func (s *sketchFeature) result(choice string) error {
	var box canvas.Item
	for _, n := range s.after.Items {
		if n.Type == "group" && n.Label == choice {
			box = n
		}
	}
	edge := func(a, b string) bool {
		return slices.ContainsFunc(s.after.Edges, func(e canvas.Edge) bool { return e.FromNode == a && e.ToNode == b })
	}
	if box.ID == "" || box.X < s.script.node.X+s.script.node.Width || !edge(s.script.node.ID, box.ID) {
		return fmt.Errorf("missing connected result group: %+v", s.after.Items)
	}
	inside := func(x, y, w, h int) bool {
		return x >= box.X && y >= box.Y && x+w <= box.X+box.Width && y+h <= box.Y+box.Height
	}
	cards := map[string]string{}
	for _, n := range s.after.Items {
		if !inside(n.X, n.Y, n.Width, n.Height) {
			continue
		}
		if n.Type == "text" {
			cards[n.Text] = n.ID
		}
		if choice == "SVG picture" && n.Type == "file" && n.File == "flow.svg" {
			_, err := os.Stat(filepath.Join(s.cwd, n.File))
			return err
		}
	}
	switch choice {
	case "Mermaid diagram":
		if cards[sourceDiagram] != "" {
			return nil
		}
	case "movable diagram":
		if edge(cards["A"], cards["B"]) {
			return nil
		}
	case "live page":
		for _, f := range s.after.Frames {
			if f.Path == "flow/index.html" && inside(f.X, f.Y, f.Width, f.Height) {
				return nil
			}
		}
	}
	return fmt.Errorf("missing %s inside group: %+v, %+v", choice, s.after.Items, s.after.Frames)
}

func (s *sketchFeature) unchanged() error {
	svg, err := os.ReadFile(filepath.Join(s.cwd, s.script.node.File))
	if err != nil {
		return err
	}
	if !bytes.Equal(svg, s.svg) || !slices.ContainsFunc(s.after.Items, func(n canvas.Item) bool { return reflect.DeepEqual(n, s.script.node) }) {
		return fmt.Errorf("sketch changed")
	}
	return nil
}

func (s *sketchFeature) changes() error {
	want := map[string]string{"diagram": revisedDiagram, "a": "Start", "b": "End"}
	for _, n := range s.after.Items {
		if n.Type == "text" && want[n.ID] == n.Text {
			delete(want, n.ID)
		}
	}
	if len(want) != 0 || len(s.after.Edges) != 0 || len(s.after.Items) != len(s.before.Items) || s.after.Revision != s.before.Revision+1 {
		return fmt.Errorf("expected one revision after %d, got %d: %+v %+v", s.before.Revision, s.after.Revision, s.after.Items, s.after.Edges)
	}
	return nil
}

func (s *sketchFeature) undo() error {
	resp, raw, err := s.get("/coddy/sessions/"+s.sid+"/canvas?file=board.canvas", nil)
	if err != nil {
		return err
	}
	var board canvasBoardJSON
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(raw), &board) != nil || board.AgentUndo == "" || board.Stamp != canvas.FileStamp(s.after) {
		return fmt.Errorf("missing agent undo")
	}
	if err := s.post("canvas/restore?file=board.canvas", map[string]string{"undo": board.AgentUndo}); err != nil {
		return err
	}
	b, err := canvas.Load(s.ref)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(b.Items, s.before.Items) || !reflect.DeepEqual(b.Edges, s.before.Edges) {
		return fmt.Errorf("undo left %+v %+v", b.Items, b.Edges)
	}
	return nil
}

func TestCanvasSketchStaleMarks(t *testing.T) {
	s := &sketchFeature{}
	defer s.close()
	if err := s.setup(true); err != nil {
		t.Fatal(err)
	}
	if err := s.send(); err != nil {
		t.Fatal(err)
	}
	// The person changes the diagram while the agent waits for the reply.
	_, err := canvas.Edit(s.ref, []canvas.EditOp{{"op": "patch_node", "id": "diagram", "text": "edited elsewhere", "expect": map[string]any{"text": sourceDiagram}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	current, err := canvas.Load(s.ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.answerExpect(changeMarks, "Conflict on diagram"); err != nil {
		t.Fatal(err)
	}
	if canvas.FileStamp(s.after) != canvas.FileStamp(current) {
		t.Fatal("a stale batch changed the board")
	}
}

func TestCanvasSketchFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "canvas sketch",
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/canvas_sketch.feature"}, TestingT: t, Strict: true},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			s := &sketchFeature{}
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				s.close()
				return ctx, nil
			})
			sc.Step(`^a saved sketch on an empty canvas$`, func() error { return s.setup(false) })
			sc.Step(`^a saved sketch marking a Mermaid card, two nodes and their edge$`, func() error { return s.setup(true) })
			sc.Step(`^the person sends the sketch with a description and a PNG$`, s.send)
			sc.Step(`^answers the agent's question with "([^"]*)"$`, s.answer)
			sc.Step(`^the board has a "([^"]*)" in a group right of the sketch with an edge from the sketch$`, s.result)
			sc.Step(`^the sketch node and its SVG are unchanged$`, s.unchanged)
			sc.Step(`^one canvas edit changes the Mermaid source and both nodes and removes the crossed edge$`, s.changes)
			sc.Step(`^one undo restores the entire marked diagram$`, s.undo)
		},
	}
	if suite.Run() != 0 {
		t.Fatal("canvas sketch feature failed")
	}
}
