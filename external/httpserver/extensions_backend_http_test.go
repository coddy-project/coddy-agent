//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func installWASMForHTTP(t *testing.T, manifest string) (*Server, extensions.Entry, func(string, string, []byte) *httptest.ResponseRecorder) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	server := &Server{mux: http.NewServeMux()}
	server.cfgAt.Store(cfg)
	server.registerExtensionRoutes()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	wasm, err := os.ReadFile(filepath.Join("..", "..", "internal", "extensions", "testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		server.authGate(server.mux).ServeHTTP(recorder, request)
		return recorder
	}
	response := request("POST", "/coddy/extensions", archive.Bytes())
	if response.Code != 201 {
		t.Fatalf("install: %d %s", response.Code, response.Body)
	}
	var entry extensions.Entry
	if err := json.Unmarshal(response.Body.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	response = request("PUT", "/coddy/extensions/demo", []byte(`{"enabled":true,"accept_risk":true,"sha256":"`+entry.SHA256+`"}`))
	if response.Code != 200 {
		t.Fatalf("enable: %d %s", response.Code, response.Body)
	}
	return server, entry, request
}

func TestWASMExtensionHTTPAPI(t *testing.T) {
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"modes":[{"id":"demo/review","base":"ask"}]}}`
	_, entry, request := installWASMForHTTP(t, manifest)
	response := request("GET", "/coddy/modes", nil)
	if response.Code != 200 || !bytes.Contains(response.Body.Bytes(), []byte(`"id":"demo/review"`)) {
		t.Fatalf("modes: %d %s", response.Code, response.Body)
	}
	response = request("POST", "/coddy/extensions/demo/request", []byte(`{"sha256":"`+entry.SHA256+`","type":"ping","data":null}`))
	if response.Code != 200 || !bytes.Contains(response.Body.Bytes(), []byte(`"answered":true`)) || !bytes.Contains(response.Body.Bytes(), []byte(`"ok":true`)) {
		t.Fatalf("host request: %d %s", response.Code, response.Body)
	}
	response = request("GET", "/coddy/extensions/demo/api/status?sha256="+entry.SHA256, nil)
	if response.Code != 200 || response.Body.String() != `{"ok":true}` {
		t.Fatalf("API: %d %s", response.Code, response.Body)
	}
}

// An extension backend's http.request answer must not reach the Coddy origin
// verbatim: only the content headers survive and the status is clamped, so an
// enabled extension cannot set cookies for the origin, redirect it or answer
// with an authentication challenge.
func TestExtensionAPIResultSanitizesHeadersAndStatus(t *testing.T) {
	encode := func(body string) string { return base64.StdEncoding.EncodeToString([]byte(body)) }
	cases := []struct {
		name   string
		result extensionAPIResult
		status int
		header http.Header
		body   string
	}{
		{
			name:   "Set-Cookie is dropped",
			result: extensionAPIResult{Status: 200, Headers: map[string]string{"Set-Cookie": "session=forged"}, Base64: encode("hi")},
			status: 200, header: http.Header{}, body: "hi",
		},
		{
			name:   "Location is dropped and a redirect clamped to a non-redirect",
			result: extensionAPIResult{Status: 302, Headers: map[string]string{"Location": "https://evil.example/"}, Base64: encode("moved")},
			status: 502, header: http.Header{}, body: "moved",
		},
		{
			name:   "Content-Type is kept",
			result: extensionAPIResult{Status: 200, Headers: map[string]string{"content-type": "application/json; charset=utf-8"}, Base64: encode(`{}`)},
			status: 200, header: http.Header{"Content-Type": {"application/json; charset=utf-8"}}, body: `{}`,
		},
		{
			name:   "hop-by-hop headers are dropped",
			result: extensionAPIResult{Status: 200, Headers: map[string]string{"Connection": "keep-alive", "Transfer-Encoding": "chunked", "Keep-Alive": "timeout=5", "Upgrade": "websocket"}, Base64: encode("hi")},
			status: 200, header: http.Header{}, body: "hi",
		},
		{
			name:   "WWW-Authenticate is dropped",
			result: extensionAPIResult{Status: 401, Headers: map[string]string{"WWW-Authenticate": `Basic realm="coddy"`}, Base64: encode("nope")},
			status: 401, header: http.Header{}, body: "nope",
		},
		{
			name:   "a header value with CR or LF is dropped",
			result: extensionAPIResult{Status: 200, Headers: map[string]string{"Content-Type": "text/plain\r\nSet-Cookie: session=forged"}, Base64: encode("hi")},
			status: 200, header: http.Header{}, body: "hi",
		},
		{
			name:   "status above 599 is clamped",
			result: extensionAPIResult{Status: 700, Base64: encode("hi")},
			status: 502, header: http.Header{}, body: "hi",
		},
		{
			name:   "a negative status is clamped",
			result: extensionAPIResult{Status: -5, Base64: encode("hi")},
			status: 502, header: http.Header{}, body: "hi",
		},
		{
			name:   "an informational status is clamped",
			result: extensionAPIResult{Status: 100, Base64: encode("hi")},
			status: 502, header: http.Header{}, body: "hi",
		},
		{
			name:   "a 4xx passes through",
			result: extensionAPIResult{Status: 404, Base64: encode("missing")},
			status: 404, header: http.Header{}, body: "missing",
		},
		{
			name:   "a 5xx passes through",
			result: extensionAPIResult{Status: 503, Base64: encode("later")},
			status: 503, header: http.Header{}, body: "later",
		},
		{
			name:   "an unset status defaults to 200 with a body",
			result: extensionAPIResult{Base64: encode("hi")},
			status: 200, header: http.Header{}, body: "hi",
		},
		{
			name:   "an unset status defaults to 204 without a body",
			result: extensionAPIResult{},
			status: 204, header: http.Header{}, body: "",
		},
		{
			name:   "JSON data forces application/json over the backend's Content-Type",
			result: extensionAPIResult{Status: 200, Headers: map[string]string{"Content-Type": "text/html"}, Data: json.RawMessage(`{"ok":true}`)},
			status: 200, header: http.Header{"Content-Type": {"application/json"}}, body: `{"ok":true}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			if err := writeExtensionAPIResult(recorder, tc.result); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != tc.status {
				t.Fatalf("status: got %d, want %d", recorder.Code, tc.status)
			}
			want := http.Header{
				"Content-Disposition":     {"attachment"},
				"X-Content-Type-Options":  {"nosniff"},
				"Content-Security-Policy": {"sandbox; default-src 'none'"},
			}
			for name, values := range tc.header {
				want[name] = values
			}
			if got := recorder.Header(); !reflect.DeepEqual(got, want) {
				t.Fatalf("headers: got %v, want %v", got, want)
			}
			if recorder.Body.String() != tc.body {
				t.Fatalf("body: got %q, want %q", recorder.Body.String(), tc.body)
			}
		})
	}
}

// Active response types must never become same-origin documents, even when the
// backend labels them as HTML or SVG. The route is a machine API: fetch and
// other programmatic clients still receive the bytes, while browser navigation
// gets a download instead of executable Coddy-origin content.
func TestExtensionAPIResultForcesInactiveDownload(t *testing.T) {
	recorder := httptest.NewRecorder()
	err := writeExtensionAPIResult(recorder, extensionAPIResult{
		Status: 200,
		Headers: map[string]string{
			"Content-Type":        "text/html; charset=utf-8",
			"Content-Disposition": `inline; filename="xss.html"`,
		},
		Base64: base64.StdEncoding.EncodeToString([]byte("<script>alert(1)</script>")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("content type was not preserved for machine clients: %q", got)
	}
	if got := recorder.Header().Get("Content-Disposition"); got != "attachment" {
		t.Fatalf("active content was not forced to a download: %q", got)
	}
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff missing: %q", got)
	}
	if got := recorder.Header().Get("Content-Security-Policy"); got != "sandbox; default-src 'none'" {
		t.Fatalf("sandbox CSP missing: %q", got)
	}
}

// An undecodable body writes nothing at all, so the error response the caller
// sends carries no header the backend chose.
func TestExtensionAPIResultRejectsInvalidBinaryContent(t *testing.T) {
	recorder := httptest.NewRecorder()
	err := writeExtensionAPIResult(recorder, extensionAPIResult{Status: 200, Headers: map[string]string{"Content-Type": "text/plain"}, Base64: "not base64!"})
	if err == nil {
		t.Fatal("invalid base64 body was accepted")
	}
	if recorder.Body.Len() != 0 || len(recorder.Header()) != 0 {
		t.Fatalf("wrote a partial response: header=%v body=%q", recorder.Header(), recorder.Body.String())
	}
}

func TestExtensionNamespaceMethod(t *testing.T) {
	const manifest = `{"api":4,"id":"demo","name":"Demo","version":"1","permissions":["api.publish"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"api_methods":[{"name":"demo.echo"}]}}`
	s, entry, request := installWASMForHTTP(t, manifest)
	const path = "/coddy/extensions/demo/methods/call"
	body := `{"sha256":"` + entry.SHA256 + `","method":"demo.echo","args":[{"id":42}]}`
	call := func(raw string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", path, bytes.NewBufferString(raw))
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		w := httptest.NewRecorder()
		s.authGate(s.mux).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("expected %d, got %d: %s", want, w.Code, w.Body)
		}
		return w.Body.String()
	}
	if result := call(body, 200); !strings.Contains(result, `"result":{"content":"hello from wasm"`) {
		t.Fatal(result)
	}
	call(strings.Replace(body, entry.SHA256, "old", 1), 409)
	call(strings.Replace(body, "demo.echo", "host.request", 1), 403)
	call(strings.Replace(body, `[{"id":42}]`, "null", 1), 400)
	call(body+"{}", 400)
	call(strings.Repeat("x", 1<<20+1), 413)
	if response := request("POST", path, []byte(body)); response.Code != 415 {
		t.Fatal(response.Code)
	}
	if _, err := extensions.NewStore(s.activeCfg().Paths.Home).SetEnabled(entry.ID, entry.SHA256, false); err != nil {
		t.Fatal(err)
	}
	call(body, 409)
}
