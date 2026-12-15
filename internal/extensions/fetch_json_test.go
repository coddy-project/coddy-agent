package extensions

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestFetchJSONBodyAndBlobAreAssembledOnHost(t *testing.T) {
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, `{"type":"wazero","entry":"backend.wasm","abi":1,"secret_env":["TOKEN"]}`, `["net.fetch","blobs"]`, selfSigned(t))
	secret := "secret\"\\token"
	if err := os.Setenv("TOKEN", secret); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv("TOKEN") })
	type seen struct {
		ContentType string
		Body        map[string]any
		Raw         string
	}
	requests := make(chan seen, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		requests <- seen{ContentType: r.Header.Get("Content-Type"), Body: decoded, Raw: string(body)}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	host := &LocalHost{Home: home}
	_, err := hostCall(t, host, entry, "net.fetch", map[string]any{
		"url": server.URL, "method": "POST", "json_body": `{"botToken":"${TOKEN}"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	store := BlobStoreForHome(home)
	blob, err := store.Create(entry.ID, "report.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blob.WriteAt([]byte("hello"), 0); err != nil {
		t.Fatal(err)
	}
	_, err = hostCall(t, host, entry, "net.fetch", map[string]any{
		"url": server.URL, "method": "POST",
		"json_blob": map[string]any{"template": `{"botToken":"${TOKEN}","fields":{"content":"${BLOB_BASE64}"}}`, "handle": blob.Handle},
	})
	if err != nil {
		t.Fatal(err)
	}
	first := <-requests
	if first.ContentType != "application/json" || first.Body["botToken"] != secret {
		t.Fatalf("first request %+v", first)
	}
	second := <-requests
	fields, ok := second.Body["fields"].(map[string]any)
	if !ok || fields["content"] != "aGVsbG8=" || second.Body["botToken"] != secret {
		t.Fatalf("second request %+v, raw %q", second, second.Raw)
	}
}

func TestCryptoHMACUsesOnlyDeclaredSecret(t *testing.T) {
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, `{"type":"wazero","entry":"backend.wasm","abi":1,"secret_env":["TOKEN"]}`, `["crypto.hmac"]`, selfSigned(t))
	if err := os.Setenv("TOKEN", "secret-token"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv("TOKEN") })
	host := &LocalHost{Home: home}
	response, err := hostCall(t, host, entry, "crypto.hmac", map[string]any{"secret_env": "TOKEN", "base64": "aGVsbG8=", "encoding": "hex_upper"})
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(response, &result); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("secret-token"))
	_, _ = mac.Write([]byte("hello"))
	if result["digest"] != strings.ToUpper(hex.EncodeToString(mac.Sum(nil))) {
		t.Fatalf("digest %+v", result)
	}
}
