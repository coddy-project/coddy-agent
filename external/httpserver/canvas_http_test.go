//go:build http

package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/canvas"
)

// canvasRequest goes through the whole handler chain: CORS, the auth gate,
// the mux.
func canvasRequest(e *changesEnv, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

type addedFrame struct {
	Reason  string `json:"reason"`
	File    string `json:"file"`
	Created bool   `json:"created"`
	Frame   struct {
		ID    string `json:"id"`
		Path  string `json:"path"`
		Root  string `json:"root"`
		URL   string `json:"url"`
		Stamp string `json:"stamp"`
		Gen   int    `json:"gen"`
	} `json:"frame"`
}

// addCanvasFrame shows a page on the chat's canvas, made for it at first.
func addCanvasFrame(t *testing.T, e *changesEnv, path string, headers map[string]string) addedFrame {
	t.Helper()
	w := canvasRequest(e, "POST", "/coddy/sessions/"+e.id+"/canvas/frames", `{"path":"`+path+`"}`, headers)
	if w.Code != 200 {
		t.Fatalf("add frame: %d %s", w.Code, w.Body)
	}
	var out addedFrame
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func sitePage(t *testing.T, cwd string) {
	t.Helper()
	writeInWorkspace(t, cwd, "site/index.html", `<!doctype html><html><head><title>Shop</title><script type="module" src="app.js"></script></head><body><button id="add">Add</button></body></html>`)
	writeInWorkspace(t, cwd, "site/app.js", "document.getElementById('add').onclick = () => {};\n")
	writeInWorkspace(t, cwd, "site/.env", "SECRET=1")
	writeInWorkspace(t, cwd, "secret.txt", "outside the root")
}

func TestCanvasFrameRoundTrip(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	if added.Reason != canvas.ReasonAdded || added.File != "canvas/site.canvas" || !added.Created || added.Frame.Root != "site" || added.Frame.Gen != 1 || added.Frame.Stamp == "" {
		t.Fatalf("added %+v", added)
	}
	if !strings.HasPrefix(added.Frame.URL, "/coddy/canvas/") || !strings.HasSuffix(added.Frame.URL, "/index.html") {
		t.Fatalf("frame url %q", added.Frame.URL)
	}

	// Without a file the chat's current canvas answers.
	board := canvasRequest(e, "GET", "/coddy/sessions/"+e.id+"/canvas", "", nil)
	if board.Code != 200 || !strings.Contains(board.Body.String(), added.Frame.ID) || !strings.Contains(board.Body.String(), `"file":"canvas/site.canvas","current":true`) {
		t.Fatalf("board %d %s", board.Code, board.Body)
	}

	page := canvasRequest(e, "GET", added.Frame.URL, "", nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), `<script src=".coddy/bridge.js"></script>`) {
		t.Fatalf("page %d %s", page.Code, page.Body)
	}
	if csp := page.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox allow-scripts") || !strings.Contains(csp, "https://cdn.jsdelivr.net") {
		t.Fatalf("page CSP %q", csp)
	}
	base := strings.TrimSuffix(added.Frame.URL, "index.html")
	module := canvasRequest(e, "GET", base+"app.js", "", map[string]string{"Origin": "null"})
	if module.Code != 200 || module.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("module script from an opaque origin: %d %v", module.Code, module.Header())
	}
	bridge := canvasRequest(e, "GET", base+".coddy/bridge.js", "", map[string]string{"Origin": "null"})
	if bridge.Code != 200 || !strings.Contains(bridge.Body.String(), canvas.BridgeProtocol) {
		t.Fatalf("bridge %d", bridge.Code)
	}
	for _, rel := range []string{".env", "../secret.txt"} {
		if w := canvasRequest(e, "GET", base+rel, "", nil); w.Code == 200 {
			t.Fatalf("%s served: %s", rel, w.Body)
		}
	}

	if w := canvasRequest(e, "DELETE", "/coddy/sessions/"+e.id+"/canvas/frames/"+added.Frame.ID, "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("a removal naming no file answered %d", w.Code)
	}
	del := canvasRequest(e, "DELETE", "/coddy/sessions/"+e.id+"/canvas/frames/"+added.Frame.ID+"?file=canvas/site.canvas", "", nil)
	if del.Code != 200 {
		t.Fatalf("remove %d %s", del.Code, del.Body)
	}
	if w := canvasRequest(e, "GET", added.Frame.URL, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("a removed frame's address answered %d", w.Code)
	}
}

func TestCanvasRotateRevokesTheOldAddress(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	w := canvasRequest(e, "POST", "/coddy/sessions/"+e.id+"/canvas/frames/"+added.Frame.ID+"/rotate?file="+added.File, "", nil)
	if w.Code != 200 {
		t.Fatalf("rotate %d %s", w.Code, w.Body)
	}
	var rotated addedFrame
	_ = json.Unmarshal(w.Body.Bytes(), &rotated)
	if rotated.Frame.Gen != 2 || rotated.Frame.URL == added.Frame.URL {
		t.Fatalf("rotated %+v", rotated)
	}
	if w := canvasRequest(e, "GET", added.Frame.URL, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("the old address answered %d after a rotate", w.Code)
	}
	if w := canvasRequest(e, "GET", rotated.Frame.URL, "", nil); w.Code != 200 {
		t.Fatalf("the new address answered %d", w.Code)
	}
}

func TestCanvasAddressRefusals(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	claim := func(c canvas.Claim) canvas.Claim {
		c.Session, c.Workspace = e.id, workspaceIdentity(e.cwd)
		if c.File == "" {
			c.File = added.File
		}
		if c.Frame == "" {
			c.Frame = added.Frame.ID
		}
		return c
	}
	sign := func(c canvas.Claim, at time.Time) string {
		return canvas.SignCapability(e.srv.canvasKey(), claim(c), at)
	}
	cases := map[string]string{
		"garbage":     "/coddy/canvas/not-a-token/index.html",
		"other key":   "/coddy/canvas/" + canvas.SignCapability([]byte("other"), claim(canvas.Claim{Root: "site", Gen: 1}), time.Now()) + "/index.html",
		"other root":  "/coddy/canvas/" + sign(canvas.Claim{Root: "", Gen: 1}, time.Now()) + "/secret.txt",
		"other gen":   "/coddy/canvas/" + sign(canvas.Claim{Root: "site", Gen: 7}, time.Now()) + "/index.html",
		"expired":     "/coddy/canvas/" + sign(canvas.Claim{Root: "site", Gen: 1}, time.Now().Add(-13*time.Hour)) + "/index.html",
		"other frame": "/coddy/canvas/" + sign(canvas.Claim{Frame: "ffffffffffffffff", Root: "site", Gen: 1}, time.Now()) + "/index.html",
		"other file":  "/coddy/canvas/" + sign(canvas.Claim{File: "canvas/other.canvas", Root: "site", Gen: 1}, time.Now()) + "/index.html",
		"other workspace": "/coddy/canvas/" + canvas.SignCapability(e.srv.canvasKey(), canvas.Claim{
			Session: e.id, File: added.File, Frame: added.Frame.ID, Workspace: workspaceIdentity(t.TempDir()), Root: "site", Gen: 1,
		}, time.Now()) + "/index.html",
	}
	for name, target := range cases {
		if w := canvasRequest(e, "GET", target, "", nil); w.Code != http.StatusUnauthorized && w.Code != http.StatusNotFound {
			t.Errorf("%s answered %d: %s", name, w.Code, w.Body)
		}
	}
	if w := canvasRequest(e, "POST", added.Frame.URL, "", nil); w.Code == 200 {
		t.Fatal("POST to a frame's address succeeded")
	}
}

func TestCanvasAddressNeedsNoAPICredential(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	e.srv.SetExtraAuthTokens([]string{"test-secret"})
	bearer := map[string]string{"Authorization": "Bearer test-secret"}
	if w := canvasRequest(e, "GET", "/coddy/sessions/"+e.id+"/canvas", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("the board answered %d without a token", w.Code)
	}
	added := addCanvasFrame(t, e, "site/index.html", bearer)
	if w := canvasRequest(e, "GET", added.Frame.URL, "", nil); w.Code != 200 {
		t.Fatalf("a frame's address answered %d without an API token", w.Code)
	}
}

func TestOpaqueOriginsNeverReachTheAPI(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	null := map[string]string{"Origin": "null"}
	for _, target := range []string{"/coddy/sessions", "/v1/models", "/coddy/sessions/" + e.id + "/canvas"} {
		if w := canvasRequest(e, "GET", target, "", null); w.Code != http.StatusForbidden {
			t.Errorf("GET %s from an opaque origin answered %d", target, w.Code)
		}
	}
	if w := canvasRequest(e, "POST", "/v1/responses", `{"input":"hi"}`, null); w.Code != http.StatusForbidden {
		t.Errorf("POST /v1/responses from an opaque origin answered %d", w.Code)
	}
	// Whatever credential it carries: a relay forwards its own node token.
	e.srv.SetExtraAuthTokens([]string{"test-secret"})
	if w := canvasRequest(e, "GET", "/coddy/sessions", "", map[string]string{"Origin": "null", "Authorization": "Bearer test-secret"}); w.Code != http.StatusForbidden {
		t.Errorf("an opaque origin with a valid bearer answered %d", w.Code)
	}
	if w := canvasRequest(e, "GET", "/coddy/sessions", "", map[string]string{"Authorization": "Bearer test-secret"}); w.Code != 200 {
		t.Errorf("a plain bearer client answered %d", w.Code)
	}
	// A new token signs new addresses: read the board again for the frame's.
	board := canvasRequest(e, "GET", "/coddy/sessions/"+e.id+"/canvas", "", map[string]string{"Authorization": "Bearer test-secret"})
	var b struct {
		Frames []struct {
			URL string `json:"url"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(board.Body.Bytes(), &b); err != nil || len(b.Frames) != 1 {
		t.Fatalf("board %d %s", board.Code, board.Body)
	}
	if b.Frames[0].URL == added.Frame.URL {
		t.Fatal("a new token kept the old address valid")
	}
	if w := canvasRequest(e, "GET", b.Frames[0].URL, "", null); w.Code != 200 {
		t.Errorf("a frame's own address from its opaque origin answered %d", w.Code)
	}
}

func TestCanvasPreflightAnswersAnyOrigin(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	w := canvasRequest(e, "OPTIONS", added.Frame.URL, "", map[string]string{"Origin": "null", "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "x-app"})
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Headers") != "x-app" || !strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), "GET") {
		t.Fatalf("preflight %d %v", w.Code, w.Header())
	}
}

func TestCanvasReportReachesTheStore(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	body := `{"stamp":"` + added.Frame.Stamp + `","loaded":true,"title":"Shop","console":[{"level":"error","message":"boom","source":"app.js","line":3}]}`
	if w := canvasRequest(e, "POST", "/coddy/sessions/"+e.id+"/canvas/frames/"+added.Frame.ID+"/report?file="+added.File, body, nil); w.Code != http.StatusNoContent {
		t.Fatalf("report %d %s", w.Code, w.Body)
	}
	key := canvas.NodeKey(added.File, added.Frame.ID)
	defer canvas.DefaultReports().Forget(e.id, key)
	rep, ok := canvas.DefaultReports().Get(e.id, key)
	if !ok || rep.Stamp != added.Frame.Stamp || len(rep.Console) != 1 || rep.Console[0].Line != 3 {
		t.Fatalf("stored report %+v", rep)
	}
	board := canvasRequest(e, "GET", "/coddy/sessions/"+e.id+"/canvas", "", nil)
	if !strings.Contains(board.Body.String(), `"errors":1`) {
		t.Fatalf("the board does not count the error: %s", board.Body)
	}
	if w := canvasRequest(e, "POST", "/coddy/sessions/"+e.id+"/canvas/frames/nope/report?file="+added.File, body, nil); w.Code != http.StatusNotFound {
		t.Fatalf("a report for an unknown frame answered %d", w.Code)
	}
}

func TestCanvasChangesAreAnnouncedOnTheEventsStream(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	frames, stop := e.srv.events.subscribe()
	defer stop()
	added := addCanvasFrame(t, e, "site/index.html", nil)
	deadline := time.After(2 * time.Second)
	for {
		select {
		case f := <-frames:
			s := string(f)
			if strings.HasPrefix(s, "event: canvas_changed\n") && strings.Contains(s, added.Frame.ID) && strings.Contains(s, `"reason":"added"`) && strings.Contains(s, e.id) && strings.Contains(s, `"file":"canvas/site.canvas"`) {
				return
			}
		case <-deadline:
			t.Fatal("no canvas_changed frame")
		}
	}
}

func TestCanvasOffAnswersNotFound(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	off := false
	e.srv.activeCfg().Tools.Canvas.Enabled = &off
	if w := canvasRequest(e, "GET", "/coddy/sessions/"+e.id+"/canvas", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("the board answered %d with the canvas off", w.Code)
	}
	if w := canvasRequest(e, "GET", added.Frame.URL, "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("a frame answered %d with the canvas off", w.Code)
	}
}

func TestCanvasOpenAPIListsTheRoutes(t *testing.T) {
	paths := openAPISpec()["paths"].(map[string]interface{})
	for _, p := range []string{
		"/coddy/sessions/{id}/canvas",
		"/coddy/sessions/{id}/canvas/open",
		"/coddy/sessions/{id}/canvas/nodes",
		"/coddy/sessions/{id}/canvas/edges",
		"/coddy/sessions/{id}/canvas/delete",
		"/coddy/sessions/{id}/canvas/restore",
		"/coddy/sessions/{id}/canvas/sketches",
		"/coddy/sessions/{id}/canvas/links",
		"/coddy/sessions/{id}/canvas/frames",
		"/coddy/sessions/{id}/canvas/frames/{frame}",
		"/coddy/sessions/{id}/canvas/frames/{frame}/rotate",
		"/coddy/sessions/{id}/canvas/frames/{frame}/report",
		"/coddy/sessions/{id}/canvas/trust",
		"/coddy/sessions/{id}/canvas/untrust",
		"/coddy/canvas/{capability}/{path}",
	} {
		if _, ok := paths[p]; !ok {
			t.Errorf("OpenAPI lacks %s", p)
		}
	}
	nodes := paths["/coddy/sessions/{id}/canvas/nodes"].(map[string]interface{})
	if _, ok := nodes["post"]; !ok {
		t.Error("OpenAPI lacks POST /canvas/nodes")
	}
	edgePatch := paths["/coddy/sessions/{id}/canvas/edges"].(map[string]interface{})["patch"].(map[string]interface{})
	edgeBody := edgePatch["requestBody"].(map[string]interface{})["content"].(map[string]interface{})["application/json"].(map[string]interface{})["schema"].(map[string]interface{})
	edgeFields := edgeBody["properties"].(map[string]interface{})["edges"].(map[string]interface{})["items"].(map[string]interface{})["properties"].(map[string]interface{})
	for _, field := range []string{"fromEnd", "toEnd"} {
		if _, ok := edgeFields[field]; !ok {
			t.Errorf("the edge patch schema lacks %s", field)
		}
	}
	board := paths["/coddy/sessions/{id}/canvas"].(map[string]interface{})["get"].(map[string]interface{})
	props := board["responses"].(map[string]interface{})["200"].(map[string]interface{})["content"].(map[string]interface{})["application/json"].(map[string]interface{})["schema"].(map[string]interface{})["properties"].(map[string]interface{})
	if _, ok := props["agentUndo"]; !ok {
		t.Error("the board schema lacks agentUndo")
	}
	items := props["items"].(map[string]interface{})["items"].(map[string]interface{})["properties"].(map[string]interface{})
	for _, field := range []string{"truncated", "styleAttributes"} {
		if _, ok := items[field]; !ok {
			t.Errorf("the item schema lacks %s", field)
		}
	}
	if sketch, ok := items["sketch"].(map[string]interface{}); !ok || sketch["type"] != "boolean" {
		t.Error("the item schema lacks a boolean sketch marker")
	}
}

func TestCanvasOpenAPIWriteContracts(t *testing.T) {
	paths := openAPISpec()["paths"].(map[string]interface{})
	op := func(route, method string) map[string]interface{} {
		return paths["/coddy/sessions/{id}/canvas/"+route].(map[string]interface{})[method].(map[string]interface{})
	}
	schema := func(body map[string]interface{}) map[string]interface{} {
		return body["content"].(map[string]interface{})["application/json"].(map[string]interface{})["schema"].(map[string]interface{})
	}
	checkRequired := func(where string, s map[string]interface{}, want ...string) {
		t.Helper()
		got, _ := s["required"].([]string)
		if !slices.Equal(got, want) {
			t.Errorf("%s requires %v, want %v", where, got, want)
		}
	}
	for _, key := range []string{"nodes", "edges"} {
		body := schema(op(key, "patch")["requestBody"].(map[string]interface{}))
		checkRequired(key+" patch", body, key)
		items := body["properties"].(map[string]interface{})[key].(map[string]interface{})["items"].(map[string]interface{})
		checkRequired(key+" patch item", items, "id")
	}
	links := op("links", "post")
	checkRequired("link pull", schema(links["requestBody"].(map[string]interface{})), "node", "dir")
	description := links["description"].(string)
	for _, text := range []string{"filesystem scan budget", "400", "no links were added", "partial", "in skipped"} {
		if !strings.Contains(description, text) {
			t.Errorf("link pull description lacks %q", text)
		}
	}
	sketch := op("sketches", "post")
	if !strings.Contains(sketch["description"].(string), "retains the existing node ID") {
		t.Error("sketch description does not specify that replacement retains the node ID")
	}
	result := schema(sketch["responses"].(map[string]interface{})["200"].(map[string]interface{}))
	added := result["properties"].(map[string]interface{})["added"].(map[string]interface{})["description"].(string)
	if !strings.Contains(added, "edge") || !strings.Contains(added, "replacement") {
		t.Errorf("added description does not cover edges and sketch replacement: %q", added)
	}
}

const obsidianShopCanvas = `{
	"nodes":[
		{"id":"5c0b1f2e3d4a5b6c","type":"text","text":"## Checkout","x":-400,"y":0,"width":300,"height":120,"styleAttributes":{}},
		{"id":"9a8b7c6d5e4f3a2b","type":"file","file":"site/index.html","x":0,"y":0,"width":1280,"height":800}
	],
	"edges":[{"id":"0f1e2d3c4b5a6978","fromNode":"5c0b1f2e3d4a5b6c","fromSide":"right","toNode":"9a8b7c6d5e4f3a2b","toSide":"left"}]
}
`

func TestCanvasFileRoutes(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"

	// A chat with no canvas yet answers with no file.
	if w := canvasRequest(e, "GET", sess, "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"file":""`) {
		t.Fatalf("no canvas %d %s", w.Code, w.Body)
	}
	w := canvasRequest(e, "POST", sess+"/open?file=design/shop.canvas", "", nil)
	if w.Code != 200 {
		t.Fatalf("open %d %s", w.Code, w.Body)
	}
	var b canvasBoardJSON
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b.File != "design/shop.canvas" || !b.Current || b.Stamp == "" || len(b.Frames) != 1 || len(b.Items) != 1 || len(b.Edges) != 1 {
		t.Fatalf("opened board %s", w.Body)
	}
	// The board came with the workspace: its page waits for the person.
	if !b.Frames[0].Held || b.Frames[0].URL != "" || b.Trust == nil || b.Trust.Trusted {
		t.Fatalf("a checkout's board ran its page: %s", w.Body)
	}
	b = trustCanvas(t, e, "design/shop.canvas", b.Trust.Digest)
	if page := canvasRequest(e, "GET", b.Frames[0].URL, "", nil); page.Code != 200 || !strings.Contains(page.Body.String(), "bridge.js") {
		t.Fatalf("a frame of the file did not serve: %d", page.Code)
	}

	if w := canvasRequest(e, "PATCH", sess+"/nodes?file=design/shop.canvas", `{"nodes":[{"id":"5c0b1f2e3d4a5b6c","x":-500,"y":40},{"id":"9a8b7c6d5e4f3a2b","device":"phone"}]}`, nil); w.Code != 200 {
		t.Fatalf("move a card %d %s", w.Code, w.Body)
	}
	file := readInWorkspace(t, e.cwd, "design/shop.canvas")
	if !strings.Contains(file, "\t\t\t\"x\":-500,\n\t\t\t\"y\":40,") || !strings.Contains(file, `"styleAttributes":{}`) || !strings.Contains(file, `"width":390,"height":844`) {
		t.Fatalf("the file after the move:\n%s", file)
	}
	if w := canvasRequest(e, "PATCH", sess+"/nodes?file=design/shop.canvas", `{"nodes":[{"id":"nope","x":1}]}`, nil); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown node answered %d", w.Code)
	}
	// A page shown without a file goes on the file the chat opened.
	if added := addCanvasFrame(t, e, "site/index.html", nil); added.File != "design/shop.canvas" || added.Created {
		t.Fatalf("a page after the open %+v", added)
	}
	if w := canvasRequest(e, "POST", sess+"/frames?file=boards/mine.canvas", `{"path":"site/index.html"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("a page onto a missing file answered %d", w.Code)
	}
	for _, q := range []string{"../x.canvas", "/etc/x.canvas", "site/index.html", "missing.canvas"} {
		if w := canvasRequest(e, "POST", sess+"/open?file="+q, "", nil); w.Code != http.StatusBadRequest {
			t.Errorf("open %s answered %d", q, w.Code)
		}
	}
}

func TestCanvasFrameAnswersHEADWithoutACredential(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	e.srv.SetExtraAuthTokens([]string{"test-secret"})
	added := addCanvasFrame(t, e, "site/index.html", map[string]string{"Authorization": "Bearer test-secret"})
	head := canvasRequest(e, http.MethodHead, added.Frame.URL, "", nil)
	if head.Code != http.StatusOK || head.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("HEAD of a frame's address answered %d %v", head.Code, head.Header())
	}
}

// trustCanvas approves the pages of a board as the dialog does.
func trustCanvas(t *testing.T, e *changesEnv, file, digest string) canvasBoardJSON {
	t.Helper()
	w := canvasRequest(e, "POST", "/coddy/sessions/"+e.id+"/canvas/trust?file="+file, `{"digest":"`+digest+`"}`, nil)
	if w.Code != 200 {
		t.Fatalf("trust %d %s", w.Code, w.Body)
	}
	var b canvasBoardJSON
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b.Trust == nil || !b.Trust.Trusted || len(b.Frames) == 0 || b.Frames[0].Held || b.Frames[0].URL == "" {
		t.Fatalf("the trusted board %s", w.Body)
	}
	return b
}

func TestCanvasTrustRoutes(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "site/about.html", "<!doctype html><title>About</title>")
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	var b canvasBoardJSON
	w := canvasRequest(e, "POST", sess+"/open?file=design/shop.canvas", "", nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &b) != nil || b.Trust == nil {
		t.Fatalf("open %d %s", w.Code, w.Body)
	}
	if b.Trust.Policy != "ask" || b.Trust.Digest != canvas.PagesDigest([]string{"site/index.html"}) {
		t.Fatalf("trust %+v", b.Trust)
	}

	// No digest, or the digest of a list the board no longer holds.
	if w := canvasRequest(e, "POST", sess+"/trust?file=design/shop.canvas", `{}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("trust without a digest answered %d", w.Code)
	}
	if w := canvasRequest(e, "POST", sess+"/trust", `{"digest":"`+b.Trust.Digest+`"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("trust naming no file answered %d", w.Code)
	}
	shown := b.Trust.Digest
	writeInWorkspace(t, e.cwd, "design/shop.canvas", strings.Replace(obsidianShopCanvas, `"file":"site/index.html"`, `"file":"site/about.html"`, 1))
	if w := canvasRequest(e, "POST", sess+"/trust?file=design/shop.canvas", `{"digest":"`+shown+`"}`, nil); w.Code != http.StatusConflict {
		t.Fatalf("trust with a stale digest answered %d %s", w.Code, w.Body)
	}
	if w := canvasRequest(e, "GET", sess+"?file=design/shop.canvas", "", nil); !strings.Contains(w.Body.String(), `"held":true`) {
		t.Fatalf("a refused approval let the page run: %s", w.Body)
	}
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	b = trustCanvas(t, e, "design/shop.canvas", shown)
	url := b.Frames[0].URL
	if w := canvasRequest(e, "GET", url, "", nil); w.Code != 200 {
		t.Fatalf("the trusted page answered %d", w.Code)
	}

	// Untrust holds it again, and the address handed out before is refused.
	w = canvasRequest(e, "POST", sess+"/untrust?file=design/shop.canvas", "", nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &b) != nil || !b.Frames[0].Held || b.Trust.Trusted {
		t.Fatalf("untrust %d %s", w.Code, w.Body)
	}
	if w := canvasRequest(e, "GET", url, "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("the address of a held frame answered %d", w.Code)
	}

	// Under deny the person cannot approve, and no page of the board runs.
	e.srv.activeCfg().Tools.Canvas.ProjectTrust = "deny"
	if w := canvasRequest(e, "POST", sess+"/trust?file=design/shop.canvas", `{"digest":"`+shown+`"}`, nil); w.Code != http.StatusForbidden {
		t.Fatalf("trust under deny answered %d", w.Code)
	}
	w = canvasRequest(e, "GET", sess+"?file=design/shop.canvas", "", nil)
	if !strings.Contains(w.Body.String(), `"policy":"deny"`) || !strings.Contains(w.Body.String(), `"held":true`) {
		t.Fatalf("the board under deny: %s", w.Body)
	}
}

// openCanvasBoard opens a .canvas file and answers its board JSON.
func openCanvasBoard(t *testing.T, e *changesEnv, file string) canvasBoardJSON {
	t.Helper()
	w := canvasRequest(e, "POST", "/coddy/sessions/"+e.id+"/canvas/open?file="+file, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("open %s: %d %s", file, w.Code, w.Body)
	}
	var b canvasBoardJSON
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCanvasNodeWriteRoutes(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	openCanvasBoard(t, e, "design/shop.canvas")

	// A card goes on through POST nodes and lands in the file; an op the
	// caller names is never trusted.
	w := canvasRequest(e, "POST", sess+"/nodes?file=design/shop.canvas",
		`{"op":"delete","type":"text","text":"## Stock","x":-760,"y":200,"width":280,"height":120}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("add card %d %s", w.Code, w.Body)
	}
	var res canvas.EditResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.ID == "" || res.Stamp == "" || res.Undo == "" || res.Revision == 0 {
		t.Fatalf("add card result %s", w.Body)
	}
	file := readInWorkspace(t, e.cwd, "design/shop.canvas")
	if !strings.Contains(file, `"id":"`+res.ID+`"`) || !strings.Contains(file, `"text":"## Stock"`) {
		t.Fatalf("the file after the add:\n%s", file)
	}

	// A page is refused and the answer names canvas_show.
	w = canvasRequest(e, "POST", sess+"/nodes?file=design/shop.canvas",
		`{"type":"file","file":"site/index.html","x":0,"y":0,"width":390,"height":844}`, nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "canvas_show") {
		t.Fatalf("a page node answered %d %s", w.Code, w.Body)
	}

	// Missing and malformed bodies are refused.
	for _, body := range []string{
		`{"text":"no type","x":0,"y":0}`,
		`{"type":"link","x":0,"y":0}`,
		``,
		`"text"`,
	} {
		if w := canvasRequest(e, "POST", sess+"/nodes?file=design/shop.canvas", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("add node %q answered %d", body, w.Code)
		}
	}
	if w := canvasRequest(e, "POST", sess+"/nodes", `{"type":"text","x":0,"y":0}`, nil); w.Code != http.StatusBadRequest {
		t.Errorf("add node naming no file answered %d", w.Code)
	}

	// Clone copies the card and answers the new id by the old one.
	w = canvasRequest(e, "POST", sess+"/nodes?file=design/shop.canvas",
		`{"clone":["`+res.ID+`"],"dx":40,"dy":60}`, nil)
	var cl canvas.EditResult
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &cl) != nil || cl.IDs[res.ID] == "" || cl.IDs[res.ID] == res.ID {
		t.Fatalf("clone %d %s", w.Code, w.Body)
	}
	if file = readInWorkspace(t, e.cwd, "design/shop.canvas"); !strings.Contains(file, `"id":"`+cl.IDs[res.ID]+`"`) {
		t.Fatalf("the clone is not in the file:\n%s", file)
	}
}

func TestCanvasPatchAndEdgeRoutes(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	openCanvasBoard(t, e, "design/shop.canvas")
	const note = "5c0b1f2e3d4a5b6c"

	// The card's text changes through PATCH against the value it sent.
	w := canvasRequest(e, "PATCH", sess+"/nodes?file=design/shop.canvas",
		`{"nodes":[{"id":"`+note+`","text":"## Checkout, take two","expect":{"text":"## Checkout"}}]}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("patch text %d %s", w.Code, w.Body)
	}
	var res canvas.EditResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Undo == "" || res.Revision == 0 {
		t.Fatalf("patch result %s", w.Body)
	}
	if file := readInWorkspace(t, e.cwd, "design/shop.canvas"); !strings.Contains(file, `"text":"## Checkout, take two"`) {
		t.Fatalf("the file after the patch:\n%s", file)
	}

	// A content field needs the value it was read with, in expect.
	if w := canvasRequest(e, "PATCH", sess+"/nodes?file=design/shop.canvas",
		`{"nodes":[{"id":"`+note+`","text":"x"}]}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("patch without expect answered %d %s", w.Code, w.Body)
	}
	if w := canvasRequest(e, "PATCH", sess+"/nodes?file=design/shop.canvas",
		`{"nodes":[{"id":"`+note+`","text":"x","expect":{"text":"stale"}}]}`, nil); w.Code != http.StatusConflict {
		t.Fatalf("patch with a stale expect answered %d %s", w.Code, w.Body)
	}

	// Geometry keeps working without expect, as the drag has always sent it.
	if w := canvasRequest(e, "PATCH", sess+"/nodes?file=design/shop.canvas",
		`{"nodes":[{"id":"`+note+`","x":-420}]}`, nil); w.Code != http.StatusOK {
		t.Fatalf("geometry patch %d %s", w.Code, w.Body)
	}

	// An edge goes on through POST edges and is patched through PATCH edges.
	w = canvasRequest(e, "POST", sess+"/edges?file=design/shop.canvas",
		`{"fromNode":"`+note+`","fromSide":"right","toNode":"9a8b7c6d5e4f3a2b","toSide":"bottom","label":"review"}`, nil)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.ID == "" {
		t.Fatalf("add edge %d %s", w.Code, w.Body)
	}
	edge := res.ID
	if file := readInWorkspace(t, e.cwd, "design/shop.canvas"); !strings.Contains(file, `"id":"`+edge+`"`) || !strings.Contains(file, `"fromNode":"`+note+`"`) {
		t.Fatalf("the edge is not in the file:\n%s", file)
	}
	w = canvasRequest(e, "PATCH", sess+"/edges?file=design/shop.canvas",
		`{"edges":[{"id":"`+edge+`","label":"reviewed","fromEnd":"arrow","toEnd":"none","expect":{"label":"review","fromEnd":null,"toEnd":null}}]}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("patch edge %d %s", w.Code, w.Body)
	}
	if file := readInWorkspace(t, e.cwd, "design/shop.canvas"); !strings.Contains(file, `"label":"reviewed"`) || !strings.Contains(file, `"fromEnd":"arrow"`) || !strings.Contains(file, `"toEnd":"none"`) {
		t.Fatalf("the file after the edge patch:\n%s", file)
	}
	if w := canvasRequest(e, "PATCH", sess+"/edges?file=design/shop.canvas",
		`{"edges":[{"id":"`+edge+`","label":"x"}]}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("edge patch without expect answered %d", w.Code)
	}
	if w := canvasRequest(e, "PATCH", sess+"/edges?file=design/shop.canvas",
		`{"edges":[{"id":"missing","label":"x","expect":{"label":""}}]}`, nil); w.Code != http.StatusConflict {
		t.Fatalf("edge patch of a missing edge answered %d", w.Code)
	}
	for _, body := range []string{
		`{"fromSide":"right","toNode":"9a8b7c6d5e4f3a2b","toSide":"left"}`,
		`{"fromNode":"` + note + `","fromSide":"nowhere","toNode":"9a8b7c6d5e4f3a2b","toSide":"left"}`,
		`{"fromNode":"` + note + `","fromSide":"right","toNode":"missing","toSide":"left"}`,
		`{"fromNode":"` + note + `","fromSide":"right","toNode":null,"toSide":"left"}`,
	} {
		if w := canvasRequest(e, "POST", sess+"/edges?file=design/shop.canvas", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("add edge %s answered %d", body, w.Code)
		}
	}
}

func TestCanvasDeleteAndRestore(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	board := openCanvasBoard(t, e, "design/shop.canvas")
	const note, edge = "5c0b1f2e3d4a5b6c", "0f1e2d3c4b5a6978"

	// A removal is one write; the stamp names the file the person saw.
	w := canvasRequest(e, "POST", sess+"/delete?file=design/shop.canvas",
		`{"nodes":[{"id":"`+note+`","expect":{"type":"text","text":"## Checkout"},"edges":["`+edge+`"]}],"stamp":"`+board.Stamp+`"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete %d %s", w.Code, w.Body)
	}
	var res canvas.EditResult
	deleted := w.Body.String()
	if json.Unmarshal([]byte(deleted), &res) != nil || res.Undo == "" {
		t.Fatalf("delete result %s", deleted)
	}
	if file := readInWorkspace(t, e.cwd, "design/shop.canvas"); strings.Contains(file, note) || strings.Contains(file, edge) {
		t.Fatalf("the note and its edge are still in the file:\n%s", file)
	}

	// The answer restores it, whole, posted back unchanged.
	w = canvasRequest(e, "POST", sess+"/restore?file=design/shop.canvas", deleted, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("restore %d %s", w.Code, w.Body)
	}
	if file := readInWorkspace(t, e.cwd, "design/shop.canvas"); !strings.Contains(file, note) || !strings.Contains(file, edge) || !strings.Contains(file, `"text":"## Checkout"`) {
		t.Fatalf("the file after the restore:\n%s", file)
	}
	// A used token does not apply twice.
	if w := canvasRequest(e, "POST", sess+"/restore?file=design/shop.canvas", `{"undo":"`+res.Undo+`"}`, nil); w.Code != http.StatusConflict {
		t.Fatalf("a used restore answered %d", w.Code)
	}

	// Missing and forged restores, a stale stamp and a page are refused.
	if w := canvasRequest(e, "POST", sess+"/restore?file=design/shop.canvas", `{}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("restore without undo answered %d", w.Code)
	}
	if w := canvasRequest(e, "POST", sess+"/restore?file=design/shop.canvas", `{"undo":"bogus"}`, nil); w.Code != http.StatusConflict {
		t.Fatalf("a forged restore answered %d", w.Code)
	}
	w = canvasRequest(e, "POST", sess+"/delete?file=design/shop.canvas",
		`{"nodes":[{"id":"`+note+`","edges":["`+edge+`"]}],"stamp":"stale"}`, nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("delete with a stale stamp answered %d %s", w.Code, w.Body)
	}
	board = openCanvasBoard(t, e, "design/shop.canvas")
	w = canvasRequest(e, "POST", sess+"/delete?file=design/shop.canvas",
		`{"nodes":[{"id":"9a8b7c6d5e4f3a2b","edges":[]}],"stamp":"`+board.Stamp+`"}`, nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "frame") {
		t.Fatalf("deleting a page node answered %d %s", w.Code, w.Body)
	}
}

func TestCanvasDeleteIncidentEdgeExpectations(t *testing.T) {
	e := newChangesEnv(t)
	const file = "design/shop.canvas"
	const source = `{"nodes":[{"id":"card","type":"text","text":"old","x":0,"y":0,"width":260,"height":140},{"id":"other","type":"text"}],"edges":[{"id":"line","fromNode":"card","toNode":"other","label":"new","plugin":42}]}`
	const body = `{"nodes":[{"id":"card","expect":{"type":"text","text":"old","x":0,"y":0,"width":260,"height":140},"edges":["line"]}]`
	writeInWorkspace(t, e.cwd, file, source)
	openCanvasBoard(t, e, file)
	target := "/coddy/sessions/" + e.id + "/canvas/delete?file=" + file
	for _, tc := range []struct {
		name, edges string
		status      int
	}{
		{"incident ID alone", ``, http.StatusBadRequest},
		{"missing extension expectation", `,"edges":[{"id":"line","expect":{"fromNode":"card","toNode":"other","label":"new"}}]`, http.StatusBadRequest},
		{"changed label", `,"edges":[{"id":"line","expect":{"fromNode":"card","toNode":"other","label":"old","plugin":42}}]`, http.StatusConflict},
		{"complete expectations", `,"edges":[{"id":"line","expect":{"fromNode":"card","toNode":"other","label":"new","plugin":42}}]`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := canvasRequest(e, http.MethodPost, target, body+tc.edges+"}", nil)
			if w.Code != tc.status {
				t.Fatalf("delete answered %d, want %d: %s", w.Code, tc.status, w.Body)
			}
			got := readInWorkspace(t, e.cwd, file)
			if tc.status != http.StatusOK {
				if got != source {
					t.Fatalf("a refused delete changed the board: %s", got)
				}
				return
			}
			if strings.Contains(got, `"id":"card"`) || strings.Contains(got, `"id":"line"`) || !strings.Contains(got, `"id":"other"`) {
				t.Fatalf("the delete did not remove only the node and its edge: %s", got)
			}
		})
	}
}

func TestCanvasSketchRoute(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	board := openCanvasBoard(t, e, "design/shop.canvas")

	w := canvasRequest(e, "POST", sess+"/sketches?file=design/shop.canvas",
		`{"shapes":[{"kind":"rect","color":"#ff0000","width":4,"a":{"x":-390,"y":150},"b":{"x":-140,"y":240}}],"over":["5c0b1f2e3d4a5b6c"],"stamp":"`+board.Stamp+`"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("sketch %d %s", w.Code, w.Body)
	}
	var res canvas.EditResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.ID == "" || !strings.HasSuffix(res.File, ".svg") || res.Undo == "" {
		t.Fatalf("sketch result %s", w.Body)
	}
	if len(res.Over) != 1 || res.Over[0] != "5c0b1f2e3d4a5b6c" {
		t.Fatalf("sketch over %+v", res.Over)
	}
	if _, err := os.Stat(filepath.Join(e.cwd, filepath.FromSlash(res.File))); err != nil {
		t.Fatalf("the sketch's svg is missing: %v", err)
	}
	if file := readInWorkspace(t, e.cwd, "design/shop.canvas"); !strings.Contains(file, `"id":"`+res.ID+`"`) || !strings.Contains(file, res.File) {
		t.Fatalf("the sketch node is not in the file:\n%s", file)
	}
	w = canvasRequest(e, "GET", sess+"?file=design/shop.canvas", "", nil)
	var shown canvasBoardJSON
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &shown) != nil {
		t.Fatalf("read sketch board %d %s", w.Code, w.Body)
	}
	marked := false
	for _, item := range shown.Items {
		if item.Sketch {
			if item.ID != res.ID || item.Type != "file" || item.File != res.File {
				t.Fatalf("unexpected sketch item: %+v", item)
			}
			marked = true
		}
	}
	if !marked {
		t.Fatalf("the board did not mark the sketch: %s", w.Body)
	}

	if w := canvasRequest(e, "POST", sess+"/sketches?file=design/shop.canvas",
		`{"shapes":[{"kind":"rect","a":{"x":0,"y":0},"b":{"x":10,"y":10}}],"stamp":"stale"}`, nil); w.Code != http.StatusConflict {
		t.Fatalf("sketch with a stale stamp answered %d", w.Code)
	}
	if w := canvasRequest(e, "POST", sess+"/sketches?file=design/shop.canvas",
		`{"shapes":[],"replace":"`+res.ID+`"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("replace without a stamp answered %d", w.Code)
	}
	if w := canvasRequest(e, "POST", sess+"/sketches?file=design/shop.canvas", `"shapes"`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("a malformed sketch answered %d", w.Code)
	}

	w = canvasRequest(e, "POST", sess+"/sketches?file=design/shop.canvas",
		`{"shapes":[{"kind":"rect","a":{"x":0,"y":0},"b":{"x":10,"y":10},"color":"#123456","width":2}],"replace":"`+res.ID+`","stamp":"`+res.Stamp+`"}`, nil)
	var replaced canvas.EditResult
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &replaced) != nil || replaced.ID != res.ID || !slices.Equal(replaced.Added, []string{res.ID}) || replaced.File == "" || replaced.File == res.File {
		t.Fatalf("replacement did not retain the node ID and write a new SVG: %d %s", w.Code, w.Body)
	}
}

func TestCanvasLinksRoute(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "notes/a.md", "# A\n\nSee [[b]].\n")
	writeInWorkspace(t, e.cwd, "notes/b.md", "# B\n")
	writeInWorkspace(t, e.cwd, "notes/c.md", "# C\n\nBack to [[a]].\n")
	writeInWorkspace(t, e.cwd, "design/notes.canvas", `{"nodes":[{"id":"aa","type":"file","file":"notes/a.md","x":0,"y":0,"width":400,"height":300}],"edges":[]}`)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	openCanvasBoard(t, e, "design/notes.canvas")

	w := canvasRequest(e, "POST", sess+"/links?file=design/notes.canvas", `{"node":"aa","dir":"out"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("links out %d %s", w.Code, w.Body)
	}
	var res canvas.EditResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Added) != 1 {
		t.Fatalf("links out result %s", w.Body)
	}
	if file := readInWorkspace(t, e.cwd, "design/notes.canvas"); !strings.Contains(file, `"file":"notes/b.md"`) {
		t.Fatalf("the linked note is not on the board:\n%s", file)
	}
	w = canvasRequest(e, "POST", sess+"/links?file=design/notes.canvas", `{"node":"aa","dir":"in"}`, nil)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil || len(res.Added) != 1 {
		t.Fatalf("links in %d %s", w.Code, w.Body)
	}
	if file := readInWorkspace(t, e.cwd, "design/notes.canvas"); !strings.Contains(file, `"file":"notes/c.md"`) {
		t.Fatalf("the linking note is not on the board:\n%s", file)
	}
	for _, body := range []string{
		`{"node":"aa","dir":"sideways"}`, `{"node":"missing","dir":"out"}`, `{}`,
	} {
		if w := canvasRequest(e, "POST", sess+"/links?file=design/notes.canvas", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("links %s answered %d", body, w.Code)
		}
	}
}

func TestCanvasBoardAgentUndo(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	openCanvasBoard(t, e, "design/shop.canvas")

	w := canvasRequest(e, "GET", sess+"?file=design/shop.canvas", "", nil)
	if strings.Contains(w.Body.String(), "agentUndo") {
		t.Fatalf("a board without an agent edit offers one: %s", w.Body)
	}
	st := e.srv.mgr.SessionByID(e.id)
	if st == nil {
		t.Fatal("no session")
	}
	ref := canvas.Ref{Bundle: canvas.BoardBundle(st.GetPersistedSessionDir()), Workspace: e.cwd, File: "design/shop.canvas"}
	if _, err := canvas.Edit(ref, []canvas.EditOp{{"op": "add_node", "type": "text", "text": "from the agent", "x": -700, "y": 200, "width": 260, "height": 140}}, true); err != nil {
		t.Fatalf("agent edit: %v", err)
	}
	var b canvasBoardJSON
	w = canvasRequest(e, "GET", sess+"?file=design/shop.canvas", "", nil)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &b) != nil || b.AgentUndo == "" {
		t.Fatalf("the board does not offer the agent's edit: %d %s", w.Code, w.Body)
	}
	// The person's own write is not offered as the agent's.
	w = canvasRequest(e, "PATCH", sess+"/nodes?file=design/shop.canvas", `{"nodes":[{"id":"5c0b1f2e3d4a5b6c","x":-500}]}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("patch %d %s", w.Code, w.Body)
	}
	w = canvasRequest(e, "GET", sess+"?file=design/shop.canvas", "", nil)
	b = canvasBoardJSON{}
	if json.Unmarshal(w.Body.Bytes(), &b) == nil && b.AgentUndo != "" {
		t.Fatalf("the board still offers the stale agent undo: %s", w.Body)
	}
}

// A write's body must hold nothing past its JSON and stay under the limit: a
// stream decoder would happily take a valid prefix.
func TestCanvasEditBodyLimit(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "design/shop.canvas", obsidianShopCanvas)
	sess := "/coddy/sessions/" + e.id + "/canvas"
	openCanvasBoard(t, e, "design/shop.canvas")

	for _, tc := range []struct{ target, body string }{
		{"/nodes?file=design/shop.canvas", `{"type":"text","x":0,"y":0} {"type":"text"}`},
		{"/nodes?file=design/shop.canvas", `{"type":"text","x":0,"y":0} trailing`},
		{"/nodes?file=design/shop.canvas", `{"type":"text","x":0,"y":0,"text":"` + strings.Repeat("a", 1<<20) + `"}`},
		{"/edges?file=design/shop.canvas", `{"fromNode":"a","toNode":"b"} extra`},
		{"/nodes?file=design/shop.canvas", `{"nodes":[{"id":"5c0b1f2e3d4a5b6c","x":1}]} junk`},
		{"/delete?file=design/shop.canvas", `{"nodes":[]} {"extra":true}`},
		{"/restore?file=design/shop.canvas", `{"undo":"x"} {}`},
		{"/sketches?file=design/shop.canvas", `{"shapes":[{"kind":"rect","width":2,"a":{"x":0,"y":0},"b":{"x":1,"y":1}}]} {}`},
		{"/links?file=design/shop.canvas", `{"node":"a","dir":"out"} {}`},
	} {
		method := http.MethodPost
		if strings.HasPrefix(tc.target, "/nodes") && strings.HasPrefix(tc.body, `{"nodes"`) {
			method = http.MethodPatch
		}
		if w := canvasRequest(e, method, sess+tc.target, tc.body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s answered %d %s", method, tc.target, w.Code, w.Body)
		}
	}
	// The file is untouched.
	if file := readInWorkspace(t, e.cwd, "design/shop.canvas"); file != obsidianShopCanvas {
		t.Fatalf("a refused write touched the file:\n%s", file[:300])
	}
}

func TestCanvasBoardTruncatedFields(t *testing.T) {
	e := newChangesEnv(t)
	long := strings.Repeat("x", 21000)
	writeInWorkspace(t, e.cwd, "design/big.canvas",
		`{"nodes":[{"id":"n1","type":"text","text":"`+long+`","x":0,"y":0,"width":300,"height":120,"styleAttributes":{"textAlign":"center"}}],`+
			`"edges":[{"id":"e1","fromNode":"n1","fromSide":"right","toNode":"n1","toSide":"left","label":"`+strings.Repeat("y", 400)+`"}]}`)
	openCanvasBoard(t, e, "design/big.canvas")
	w := canvasRequest(e, "GET", "/coddy/sessions/"+e.id+"/canvas?file=design/big.canvas", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("board %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if strings.Count(body, `"truncated":true`) != 2 {
		t.Fatalf("the board does not mark the long text and label: %s", body[:200])
	}
	if !strings.Contains(body, `"styleAttributes":{"textAlign":"center"}`) {
		t.Fatalf("the board drops styleAttributes: %s", body[:200])
	}
}

func TestCanvasAdvancedMutationRoutes(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "design/advanced.canvas", `{"nodes":[{"id":"a","type":"text","text":"A","x":0,"y":0,"width":100,"height":100},{"id":"b","type":"text","text":"B","x":200,"y":0,"width":100,"height":100}],"edges":[{"id":"e","fromNode":"a","toNode":"b"}]}`)
	base := "/coddy/sessions/" + e.id + "/canvas"
	file := "?file=design/advanced.canvas"
	w := canvasRequest(e, "PATCH", base+"/metadata"+file, `{"startNode":"a","expect":{"startNode":null}}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("metadata: %d %s", w.Code, w.Body)
	}
	w = canvasRequest(e, "PATCH", base+"/metadata"+file, `{"startNode":"b","expect":{"startNode":null}}`, nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale metadata: %d %s", w.Code, w.Body)
	}
	b := openCanvasBoard(t, e, "design/advanced.canvas")
	body, _ := json.Marshal(map[string]any{"action": "reverse", "ids": []string{"e"}, "stamp": b.Stamp})
	w = canvasRequest(e, "POST", base+"/organize"+file, string(body), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("organize: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(readInWorkspace(t, e.cwd, "design/advanced.canvas"), `"fromNode":"b"`) {
		t.Fatal("edge not reversed")
	}
	w = canvasRequest(e, "POST", base+"/encapsulate"+file, `{"ids":["a"],"stamp":"stale"}`, nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale encapsulation: %d %s", w.Code, w.Body)
	}
}

func TestCanvasReportRejectsUnknownHiddenReason(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	target := "/coddy/sessions/" + e.id + "/canvas/frames/" + added.Frame.ID + "/report?file=" + added.File
	for _, reason := range []string{"collapsed", "zoom", "bad"} {
		w := canvasRequest(e, "POST", target, `{"hidden":"`+reason+`"}`, nil)
		want := http.StatusNoContent
		if reason == "bad" {
			want = http.StatusBadRequest
		}
		if w.Code != want {
			t.Fatalf("%s: %d %s", reason, w.Code, w.Body)
		}
	}
}

func TestCanvasAdvancedProjection(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	writeInWorkspace(t, e.cwd, "design/advanced.canvas", `{"metadata":{"version":"1.0-1.0","startNode":"f","extra":7},"nodes":[{"id":"g","type":"group","collapsed":true,"x":0,"y":0,"width":300,"height":300,"zIndex":5,"background":"x.png","backgroundStyle":"cover"},{"id":"f","type":"file","file":"site/index.html","x":10,"y":10,"width":100,"height":100,"zIndex":7,"color":"2"}],"edges":[]}`)
	w := canvasRequest(e, "GET", "/coddy/sessions/"+e.id+"/canvas?file=design/advanced.canvas", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("board: %d %s", w.Code, w.Body)
	}
	var got struct {
		Metadata map[string]any   `json:"metadata"`
		Frames   []map[string]any `json:"frames"`
		Items    []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Metadata["startNode"] != "f" || got.Metadata["extra"] != float64(7) || len(got.Frames) != 1 || got.Frames[0]["zIndex"] != float64(7) || got.Frames[0]["color"] != "2" || got.Frames[0]["rank"] == nil || len(got.Items) != 1 || got.Items[0]["collapsed"] != true || got.Items[0]["backgroundStyle"] != "cover" {
		t.Fatalf("projection: %s", w.Body)
	}
}

func TestCanvasCollapseNodeRoute(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "design/group.canvas", `{"nodes":[{"id":"g","type":"group","x":0,"y":0,"width":300,"height":300}],"edges":[]}`)
	target := "/coddy/sessions/" + e.id + "/canvas/nodes?file=design/group.canvas"
	for _, body := range []string{`{"nodes":[{"id":"g","collapsed":true,"expect":{"collapsed":null}}]}`, `{"nodes":[{"id":"g","collapsed":null,"expect":{"collapsed":true}}]}`} {
		w := canvasRequest(e, "PATCH", target, body, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("collapse patch: %d %s", w.Code, w.Body)
		}
	}
	if strings.Contains(readInWorkspace(t, e.cwd, "design/group.canvas"), `"collapsed"`) {
		t.Fatal("expansion retained collapsed key")
	}
}

func TestCanvasReportRejectsMixedHiddenStates(t *testing.T) {
	e := newChangesEnv(t)
	sitePage(t, e.cwd)
	added := addCanvasFrame(t, e, "site/index.html", nil)
	target := "/coddy/sessions/" + e.id + "/canvas/frames/" + added.Frame.ID + "/report?file=" + added.File
	for _, body := range []string{`{"hidden":"zoom","loaded":true}`, `{"hidden":"collapsed","closed":true}`} {
		w := canvasRequest(e, "POST", target, body, nil)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
}

func TestCanvasOpenAPICollapsedPatchConstraint(t *testing.T) {
	doc := openAPISpec()
	paths := doc["paths"].(map[string]interface{})
	route := paths["/coddy/sessions/{id}/canvas/nodes"].(map[string]interface{})
	patch := route["patch"].(map[string]interface{})
	body := patch["requestBody"].(map[string]interface{})
	content := body["content"].(map[string]interface{})
	media := content["application/json"].(map[string]interface{})
	schema := media["schema"].(map[string]interface{})
	props := schema["properties"].(map[string]interface{})
	nodes := props["nodes"].(map[string]interface{})
	item := nodes["items"].(map[string]interface{})
	fields := item["properties"].(map[string]interface{})
	collapsed := fields["collapsed"].(map[string]interface{})
	values, ok := collapsed["enum"].([]interface{})
	if !ok || len(values) != 2 || values[0] != true || values[1] != nil || collapsed["nullable"] != true {
		t.Fatalf("collapsed schema: %#v", collapsed)
	}
	expect := fields["expect"].(map[string]interface{})
	ep, ok := expect["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("expect schema: %#v", expect)
	}
	c, ok := ep["collapsed"].(map[string]interface{})
	if !ok || c["nullable"] != true {
		t.Fatalf("expect collapsed: %#v", ep)
	}
	if !strings.Contains(strings.ToLower(patch["description"].(string)), "group") {
		t.Fatal("group-only rule missing")
	}
}
