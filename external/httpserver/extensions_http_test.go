//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/configapi"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestExtensionRejectsFutureManifestBeforeDecodingUI(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	s := &Server{mux: http.NewServeMux()}
	s.cfgAt.Store(cfg)
	s.registerExtensionRoutes()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, err := z.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte(`{"ui":["future.js"],"id":"demo","version":"1","name":"Demo","api":5}`)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/coddy/extensions", &b))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "extension api 5 is not supported; this Coddy supports api 1 to 4") {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	if entries, err := extensions.NewStore(cfg.Paths.Home).List(); err != nil || len(entries) != 0 {
		t.Fatalf("installed entries = %v, error = %v", entries, err)
	}
}

func TestUIExtensionRoutes(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	s := &Server{mux: http.NewServeMux()}
	s.cfgAt.Store(cfg)
	s.registerExtensionRoutes()
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		w := httptest.NewRecorder()
		s.authGate(s.mux).ServeHTTP(w, r)
		return w
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1","permissions":["ui.page"],"ui":{"entry":"main.js","compat_styles":["legacy.css"]}}`, "main.js": "export function activate() {}", "legacy.css": ".legacy {}"} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	w := request("POST", "/coddy/extensions", b.Bytes())
	if w.Code != 201 {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	var row extensions.Entry
	if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row.Enabled {
		t.Fatal("installed enabled")
	}
	url := "/coddy/extensions/demo/assets/main.js?sha256=" + row.SHA256
	if w = request("GET", url, nil); w.Code != 409 {
		t.Fatalf("disabled: %d", w.Code)
	}
	if w = request("PUT", "/coddy/extensions/demo", []byte(`{"enabled":true,"sha256":"`+row.SHA256+`"}`)); w.Code != 400 {
		t.Fatalf("risk not required: %d", w.Code)
	}
	if w = request("PUT", "/coddy/extensions/demo", []byte(`{"enabled":true,"accept_risk":true,"sha256":"`+row.SHA256+`"}`)); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	if w = request("GET", url, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "activate") || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("asset: %d %s", w.Code, w.Body)
	}
	if w = request("GET", "/coddy/extensions", nil); w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	var catalog struct {
		Items []extensions.Entry `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Items) != 1 || strings.Join(catalog.Items[0].Permissions, ",") != "ui.page" || strings.Join(catalog.Items[0].UI.CompatStyles, ",") != "legacy.css" {
		t.Fatalf("catalog item: %s", w.Body)
	}
	s.SetExtraAuthTokens([]string{"secret"})
	if w = request("GET", "/coddy/extensions", nil); w.Code != 401 {
		t.Fatalf("unprotected catalog: %d", w.Code)
	}
	if w = request("GET", url, nil); w.Code != 401 {
		t.Fatalf("unprotected asset: %d", w.Code)
	}
}

func TestUIExtensionEvents(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	s := &Server{mux: http.NewServeMux()}
	s.cfgAt.Store(cfg)
	s.events = newServerEventsHub()
	s.registerExtensionRoutes()
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		w := httptest.NewRecorder()
		s.authGate(s.mux).ServeHTTP(w, r)
		return w
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`, "main.js": "export function activate() {}"} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	w := request("POST", "/coddy/extensions", b.Bytes())
	if w.Code != 201 {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	var row extensions.Entry
	if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	eventBody := []byte(`{"sha256":"` + row.SHA256 + `","type":"open-file","data":{"path":"a.ts"}}`)
	// A disabled package publishes nothing.
	if w = request("POST", "/coddy/extensions/demo/events", eventBody); w.Code != 409 {
		t.Fatalf("disabled publish: %d %s", w.Code, w.Body)
	}
	if w = request("PUT", "/coddy/extensions/demo", []byte(`{"enabled":true,"sha256":"`+row.SHA256+`","accept_risk":true}`)); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	frames, unsubscribe := s.events.subscribe()
	defer unsubscribe()
	if w = request("POST", "/coddy/extensions/demo/events", eventBody); w.Code != 204 {
		t.Fatalf("publish: %d %s", w.Code, w.Body)
	}
	var frame []byte
	select {
	case frame = <-frames:
	default:
		t.Fatal("no frame published")
	}
	if !bytes.HasPrefix(frame, []byte("event: extension_event\ndata: ")) || !bytes.HasSuffix(frame, []byte("\n\n")) {
		t.Fatalf("frame shape: %q", frame)
	}
	var payload struct {
		Object    string `json:"object"`
		Extension string `json:"extension"`
		Type      string `json:"type"`
		Data      struct {
			Path string `json:"path"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bytes.TrimSuffix(bytes.TrimPrefix(frame, []byte("event: extension_event\ndata: ")), []byte("\n\n")), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Object != "coddy.extension_event" || payload.Extension != "demo" || payload.Type != "open-file" || payload.Data.Path != "a.ts" {
		t.Fatalf("payload: %+v", payload)
	}
	// Event types follow the contribution id shape; a type that breaks it is a 400.
	if w = request("POST", "/coddy/extensions/demo/events", []byte(`{"sha256":"`+row.SHA256+`","type":"Open File"}`)); w.Code != 400 {
		t.Fatalf("bad type: %d %s", w.Code, w.Body)
	}
	// The digest gate applies: a wrong digest is unavailable.
	if w = request("POST", "/coddy/extensions/demo/events", []byte(`{"sha256":"deadbeef","type":"ping"}`)); w.Code != 409 {
		t.Fatalf("wrong digest: %d %s", w.Code, w.Body)
	}
}

func TestUIExtensionRequest(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	s := &Server{mux: http.NewServeMux()}
	s.cfgAt.Store(cfg)
	s.events = newServerEventsHub()
	s.registerExtensionRoutes()
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		w := httptest.NewRecorder()
		s.authGate(s.mux).ServeHTTP(w, r)
		return w
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`, "main.js": "export function activate() {}"} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	w := request("POST", "/coddy/extensions", b.Bytes())
	if w.Code != 201 {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	var row extensions.Entry
	if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if w = request("PUT", "/coddy/extensions/demo", []byte(`{"enabled":true,"sha256":"`+row.SHA256+`","accept_risk":true}`)); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	frames, unsubscribe := s.events.subscribe()
	defer unsubscribe()
	// A responder that has seen the frame answers with its nonce.
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		frame := <-frames
		body := bytes.TrimSuffix(bytes.TrimPrefix(frame, []byte("event: extension_request\ndata: ")), []byte("\n\n"))
		var published struct {
			RequestID string `json:"request_id"`
			Nonce     string `json:"nonce"`
			Type      string `json:"type"`
		}
		if err := json.Unmarshal(body, &published); err != nil {
			t.Error(err)
			return
		}
		if published.Type != "open-file" {
			t.Errorf("type: %q", published.Type)
		}
		// A wrong nonce is refused before the real answer lands.
		if w := request("POST", "/coddy/extensions/demo/requests/"+published.RequestID, []byte(`{"nonce":"nope","data":null}`)); w.Code != 403 {
			t.Errorf("wrong nonce: %d", w.Code)
		}
		w := request("POST", "/coddy/extensions/demo/requests/"+published.RequestID, []byte(`{"nonce":"`+published.Nonce+`","data":{"opened":true}}`))
		if w.Code != 204 {
			t.Errorf("answer: %d %s", w.Code, w.Body)
		}
	}()
	w = request("POST", "/coddy/extensions/demo/request", []byte(`{"sha256":"`+row.SHA256+`","type":"open-file","data":{"path":"a.ts"},"timeout_ms":5000}`))
	<-answered
	if w.Code != 200 {
		t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	var got struct {
		Answered bool `json:"answered"`
		Data     struct {
			Opened bool `json:"opened"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Answered || !got.Data.Opened {
		t.Fatalf("answer round trip: %s", w.Body)
	}
	// Nobody answers: the request resolves unanswered at its timeout.
	w = request("POST", "/coddy/extensions/demo/request", []byte(`{"sha256":"`+row.SHA256+`","type":"ping","timeout_ms":1}`))
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"answered":false`)) {
		t.Fatalf("timeout: %d %s", w.Code, w.Body)
	}
	// A request id nothing knows is a 404.
	if w = request("POST", "/coddy/extensions/demo/requests/deadbeef", []byte(`{"nonce":"x","data":null}`)); w.Code != 404 {
		t.Fatalf("unknown request: %d %s", w.Code, w.Body)
	}
}

func TestUIExtensionConfigRoute(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	s := &Server{mux: http.NewServeMux()}
	s.cfgAt.Store(cfg)
	s.registerExtensionRoutes()
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		w := httptest.NewRecorder()
		s.authGate(s.mux).ServeHTTP(w, r)
		return w
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`, "main.js": "export function activate() {}"} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	w := request("POST", "/coddy/extensions", b.Bytes())
	if w.Code != 201 {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	var row extensions.Entry
	if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"sha256":"` + row.SHA256 + `","path":"providers.+","value":{"name":"neuraldeep"}}`)
	// A disabled package writes nothing.
	if w = request("POST", "/coddy/extensions/demo/config", body); w.Code != 409 {
		t.Fatalf("disabled write: %d %s", w.Code, w.Body)
	}
	if w = request("PUT", "/coddy/extensions/demo", []byte(`{"enabled":true,"sha256":"`+row.SHA256+`","accept_risk":true}`)); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	// Without the configuration editor the route says so.
	if w = request("POST", "/coddy/extensions/demo/config", body); w.Code != 503 {
		t.Fatalf("no editor: %d %s", w.Code, w.Body)
	}
	var applied []string
	s.configApplyPath = func(path string, value json.RawMessage) error {
		applied = append(applied, path+"="+string(value))
		return nil
	}
	if w = request("POST", "/coddy/extensions/demo/config", body); w.Code != 204 {
		t.Fatalf("write: %d %s", w.Code, w.Body)
	}
	if len(applied) != 1 || applied[0] != `providers.+={"name":"neuraldeep"}` {
		t.Fatalf("applied: %#v", applied)
	}
	s.configApplyPath = func(string, json.RawMessage) error {
		return errors.New("parse failed: bad path")
	}
	if w = request("POST", "/coddy/extensions/demo/config", body); w.Code != 500 {
		t.Fatalf("editor failure: %d %s", w.Code, w.Body)
	}
}

func TestUIExtensionProviderUpsert(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	s := &Server{mux: http.NewServeMux()}
	s.cfgAt.Store(cfg)
	s.registerExtensionRoutes()
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		w := httptest.NewRecorder()
		s.authGate(s.mux).ServeHTTP(w, r)
		return w
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`, "main.js": "export {}"} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	w := request("POST", "/coddy/extensions", b.Bytes())
	if w.Code != 201 {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	var row extensions.Entry
	if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if w := request("PUT", "/coddy/extensions/demo", []byte(`{"enabled":true,"sha256":"`+row.SHA256+`","accept_risk":true}`)); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	var provider configapi.NamedProvider
	var models []configapi.NamedModel
	s.configUpsertProvider = func(got configapi.NamedProvider, gotModels []configapi.NamedModel) error {
		provider, models = got, gotModels
		return nil
	}
	body := []byte(`{"sha256":"` + row.SHA256 + `","provider":{"name":"neuraldeep","type":"neuraldeep"},"models":[{"model":"neuraldeep/qwen"}]}`)
	if w := request("POST", "/coddy/extensions/demo/providers/upsert", body); w.Code != 204 {
		t.Fatalf("upsert: %d %s", w.Code, w.Body)
	}
	if provider.Name != "neuraldeep" || len(models) != 1 || models[0].Model != "neuraldeep/qwen" {
		t.Fatalf("applied: %#v %#v", provider, models)
	}
}
