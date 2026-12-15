//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestSignedChannelWebhookAndBlobPublication(t *testing.T) {
	home := t.TempDir()
	if err := os.Setenv("VIBER_AUTH_TOKEN", "test-secret"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv("VIBER_AUTH_TOKEN") })
	wasm, err := os.ReadFile(filepath.Join("..", "..", "internal", "extensions", "testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":3,"id":"viber","name":"Viber","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1,"secret_env":["VIBER_AUTH_TOKEN"]},"permissions":["channels.serve","channels.deliver","blobs"],"contributes":{"channels":[{"id":"main","driver":"messenger","webhook":{"algorithm":"hmac-sha256","secret_env":"VIBER_AUTH_TOKEN","signature_header":"X-Viber-Content-Signature"}}]}}`
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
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
	store := extensions.NewStore(home)
	entry, err := store.Install(archive.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Paths.Home = home
	cfg.HTTPServer.AuthToken = "coddy-token"
	server := &Server{mux: http.NewServeMux()}
	server.cfgAt.Store(cfg)
	server.registerExtensionRoutes()

	blobs := extensions.BlobStoreForHome(home)
	var occupied []*extensions.Blob
	for i := 0; i < 64; i++ {
		blob, err := blobs.Create("viber", "occupied", "application/octet-stream")
		if err != nil {
			t.Fatal(err)
		}
		occupied = append(occupied, blob)
	}
	t.Cleanup(func() {
		for _, blob := range occupied {
			_ = blob.Release()
		}
	})

	payload := []byte(`{"event":"message","message_token":1,"sender":{"id":"u1"},"message":{"type":"text","text":"hello"}}`)
	mac := hmac.New(sha256.New, []byte("test-secret"))
	_, _ = mac.Write(payload)
	signature := hex.EncodeToString(mac.Sum(nil))
	request := httptest.NewRequest("POST", "/coddy/channels/viber/main/webhook", bytes.NewReader(payload))
	request.Header.Set("X-Viber-Content-Signature", signature)
	recorder := httptest.NewRecorder()
	server.authGate(server.mux).ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		t.Fatalf("signed webhook: %d %s", recorder.Code, recorder.Body)
	}

	request = httptest.NewRequest("POST", "/coddy/channels/viber/main/webhook", bytes.NewReader(payload))
	request.Header.Set("X-Viber-Content-Signature", hex.EncodeToString(make([]byte, sha256.Size)))
	recorder = httptest.NewRecorder()
	server.authGate(server.mux).ServeHTTP(recorder, request)
	if recorder.Code != 401 {
		t.Fatalf("bad signature: %d %s", recorder.Code, recorder.Body)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request = httptest.NewRequest("POST", "/coddy/channels/viber/main/webhook", bytes.NewReader(payload)).WithContext(ctx)
	request.Header.Set("X-Viber-Content-Signature", hex.EncodeToString(mac.Sum(nil)))
	recorder = httptest.NewRecorder()
	server.authGate(server.mux).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadGateway || recorder.Body.String() != errorJSON("extension webhook backend failed")+"\n" {
		t.Fatalf("backend failure: %d %s", recorder.Code, recorder.Body)
	}

	for _, blob := range occupied {
		if err := blob.Release(); err != nil {
			t.Fatal(err)
		}
	}
	occupied = nil
	blob, err := blobs.Create("viber", "report.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blob.WriteAt([]byte("hello"), 0); err != nil {
		t.Fatal(err)
	}
	published, err := blobs.Publish("viber", blob.Handle, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := blob.Release(); err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	request = httptest.NewRequest("GET", published.Path, nil)
	server.authGate(server.mux).ServeHTTP(recorder, request)
	if recorder.Code != 200 || recorder.Body.String() != "hello" {
		t.Fatalf("publication: %d %q", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Content-Disposition") != "attachment" || recorder.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("publication headers: %+v", recorder.Header())
	}
}

func TestExtensionHTTPBodySmallWithoutBlobSlot(t *testing.T) {
	home := t.TempDir()
	store := extensions.BlobStoreForHome(home)
	for i := 0; i < 64; i++ {
		blob, err := store.Create("demo", "occupied", "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = blob.Release() })
	}
	request := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString("small"))
	body, err := readExtensionHTTPBody(httptest.NewRecorder(), request, home, "demo")
	if err != nil {
		t.Fatal(err)
	}
	defer body.cleanup()
	if body.base64 != "c21hbGw=" || body.handle != "" || body.size != 5 {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestWebhookBodyLimitUnknownLength(t *testing.T) {
	for _, size := range []int{2 << 20, (2 << 20) + 1} {
		request := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(bytes.Repeat([]byte("x"), size)))
		request.ContentLength = -1
		mac := hmac.New(sha256.New, []byte("secret"))
		body, err := readExtensionHTTPBodyMACLimit(httptest.NewRecorder(), request, t.TempDir(), "demo", mac, inlineExtensionAPIBody)
		if size > 2<<20 {
			if !errors.Is(err, errExtensionAPIBodyTooLarge) {
				t.Fatalf("size %d: expected limit error, got %v", size, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		body.cleanup()
		if body.size != int64(size) || body.handle != "" {
			t.Fatalf("size %d: unexpected body size %d handle %q", size, body.size, body.handle)
		}
	}
}

func TestExtensionHTTPBodyUsesBlobAndRefusesOversize(t *testing.T) {
	home := t.TempDir()
	data := bytes.Repeat([]byte("x"), 3<<20)
	request := httptest.NewRequest(http.MethodPost, "/coddy/extensions/demo/api/upload", bytes.NewReader(data))
	body, err := readExtensionHTTPBody(httptest.NewRecorder(), request, home, "demo")
	if err != nil {
		t.Fatal(err)
	}
	defer body.cleanup()
	if body.size != int64(len(data)) || body.handle == "" || body.base64 != "" {
		t.Fatalf("body %+v", body)
	}
	blob, err := extensions.BlobStoreForHome(home).Lookup("demo", body.handle)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := blob.Reader()
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %d bytes, %v, %v", len(got), readErr, closeErr)
	}

	request = httptest.NewRequest(http.MethodPost, "/coddy/extensions/demo/api/upload", nil)
	request.ContentLength = maxExtensionAPIBodyBytes + 1
	if _, err := readExtensionHTTPBody(httptest.NewRecorder(), request, home, "demo"); !errors.Is(err, errExtensionAPIBodyTooLarge) {
		t.Fatalf("oversize body: %v", err)
	}
}

func TestExtensionAPIResultStreamsBodyHandle(t *testing.T) {
	home := t.TempDir()
	store := extensions.BlobStoreForHome(home)
	blob, err := store.Create("demo", "large.bin", "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("x"), 3<<20)
	if _, err := blob.WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	if err := writeExtensionAPIResultBlob(recorder, extensionAPIResult{Status: 200, BodyHandle: blob.Handle}, blob); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != 200 || !bytes.Equal(recorder.Body.Bytes(), data) {
		t.Fatalf("streamed %d bytes", recorder.Body.Len())
	}
	if got := recorder.Header().Get("Content-Length"); got != "3145728" {
		t.Fatalf("Content-Length %q", got)
	}
	var decoded map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err == nil {
		t.Fatalf("binary body unexpectedly parsed as JSON: %+v", decoded)
	}
}

func TestExtensionRequestHeadersExcludeHostCredentials(t *testing.T) {
	headers := http.Header{
		"Authorization": {"secret"}, "Cookie": {"session=secret"},
		"X-Viber-Content-Signature": {"signature"}, "Content-Type": {"application/json"},
		"X-Request-Id": {"request-1"}, "Content-Encoding": {"gzip"},
	}
	got := extensionRequestHeaders(headers)
	if got.Get("Authorization") != "" || got.Get("Cookie") != "" || got.Get("X-Viber-Content-Signature") != "" {
		t.Fatalf("credential headers forwarded: %+v", got)
	}
	if got.Get("Content-Type") != "application/json" || got.Get("X-Request-Id") != "request-1" || got.Get("Content-Encoding") != "gzip" {
		t.Fatalf("content headers lost: %+v", got)
	}
}

func TestExtensionHTTPBodyV2KeepsInlineLimit(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/coddy/extensions/demo/api/upload", bytes.NewReader(bytes.Repeat([]byte("x"), int(inlineExtensionAPIBody)+1)))
	if _, err := readExtensionHTTPBodyForAPI(httptest.NewRecorder(), request, t.TempDir(), "demo", 2); !errors.Is(err, errExtensionAPIBodyTooLarge) {
		t.Fatalf("v2 oversize body: %v", err)
	}
}
