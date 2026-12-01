//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestWASMExtensionHTTPAPI(t *testing.T) {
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
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"modes":[{"id":"demo/review","base":"ask"}]}}`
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
	response = request("GET", "/coddy/modes", nil)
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
