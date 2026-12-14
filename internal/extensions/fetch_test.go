package extensions

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fetchGuestID = "netguest"

// selfSigned makes a certificate for 127.0.0.1 that lives an hour: the
// certificate of a private test server and the PEM a package names in
// backend.net.ca_file.
func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "extension test"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

const (
	fetchGuestBackend = `{"type":"wazero","entry":"backend.wasm","abi":1`
	fetchGuestScopes  = `["net.fetch","blobs","channels.serve"]`
)

// installFetchGuest installs a package on api whose backend block is backend
// and whose permissions are scopes, enables it, and returns the entry as the
// store lists it. The module is the hand-written fixture and ca.pem is the
// certificate given: these tests call the host the way the runtime does and
// never run the guest.
func installFetchGuest(t *testing.T, home string, api int, backend, scopes string, certificate tls.Certificate) Entry {
	t.Helper()
	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	manifest := `{"api":` + strconv.Itoa(api) + `,"id":"` + fetchGuestID + `","name":"Net Guest","version":"1","backend":` + backend + `,"permissions":` + scopes + `}`
	store := NewStore(home)
	row, err := store.Install(archive(t, map[string]string{
		"manifest.json": manifest, "backend.wasm": wasmFixture(t), "ca.pem": string(bundle),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	entries, err := store.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("list: %v %v", entries, err)
	}
	return entries[0]
}

func serverPort(server *httptest.Server) string {
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
	return port
}

// hostCall is one host call from entry, made the way the runtime makes it.
func hostCall(t *testing.T, host *LocalHost, entry Entry, operation string, data any) (json.RawMessage, error) {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return host.Call(withCallingEntry(context.Background(), entry), HostRequest{Extension: entry.ID, Operation: operation, Data: raw})
}

// refusal is the code the host refused a call with, or empty when the call
// went through or failed for a reason that is no refusal.
func refusal(err error) string {
	var refused *HostCallError
	if errors.As(err, &refused) {
		return refused.Code
	}
	return ""
}

func fetchBody(t *testing.T, answer json.RawMessage) map[string]any {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(answer, &result); err != nil {
		t.Fatalf("answer %s: %v", answer, err)
	}
	return result
}

func base64Of(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func TestFetchV3PutsSecretsWhereNamedAndKeepsThemOut(t *testing.T) {
	type seen struct{ path, authorization, literal string }
	requests := make(chan seen, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A header that repeats what the request carried, the way a platform
		// or a proxy may echo it back.
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		requests <- seen{path: r.URL.Path, authorization: r.Header.Get("Authorization"), literal: r.Header.Get("X-Literal")}
		_, _ = w.Write([]byte("hello"))
	}))
	defer server.Close()
	port := serverPort(server)
	t.Setenv("CODDY_TEST_GUEST_TOKEN", "top-secret-token")
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`,"net":{"hosts":["127.0.0.1:`+port+`"]},"secret_env":["CODDY_TEST_GUEST_TOKEN"]}`, fetchGuestScopes, selfSigned(t))
	answer, err := hostCall(t, &LocalHost{Home: home}, entry, "net.fetch", map[string]any{
		"url":     "http://127.0.0.1:" + port + "/bot${CODDY_TEST_GUEST_TOKEN}/me",
		"headers": map[string]string{"Authorization": "${CODDY_TEST_GUEST_TOKEN}", "X-Literal": "${NOT_DECLARED}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := <-requests
	// The platform got the value, in the header and in the path.
	if got.path != "/bottop-secret-token/me" || got.authorization != "top-secret-token" {
		t.Fatalf("the platform saw %q with Authorization %q", got.path, got.authorization)
	}
	if got.literal != "${NOT_DECLARED}" {
		t.Fatalf("a name the package does not declare was rewritten to %q", got.literal)
	}
	// The guest got everything but the value.
	if strings.Contains(string(answer), "top-secret-token") {
		t.Fatalf("the secret reached the guest: %s", answer)
	}
	result := fetchBody(t, answer)
	if result["status"] != float64(200) || result["base64"] != "aGVsbG8=" {
		t.Fatalf("answer: %s", answer)
	}
	echo, _ := result["headers"].(map[string]any)["X-Echo"].([]any)
	if len(echo) != 1 || echo[0] != "[redacted]" {
		t.Fatalf("the echoed header reached the guest: %s", answer)
	}
}

func TestFetchV3RefusesWhatThePackageMayNot(t *testing.T) {
	var calls atomic.Int64
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/slow") {
			<-r.Context().Done()
			return
		}
		calls.Add(1)
		_, _ = w.Write([]byte("ok"))
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	other := httptest.NewServer(handler)
	defer other.Close()
	port := serverPort(server)
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`,"net":{"hosts":["127.0.0.1:`+port+`"]},"secret_env":["CODDY_TEST_GUEST_TOKEN"]}`, fetchGuestScopes, selfSigned(t))
	host := &LocalHost{Home: home}

	// A declared secret that is not set fails the request before it is made.
	t.Setenv("CODDY_TEST_GUEST_TOKEN", "")
	_, err := hostCall(t, host, entry, "net.fetch", map[string]any{
		"url": server.URL + "/me", "headers": map[string]string{"Authorization": "${CODDY_TEST_GUEST_TOKEN}"},
	})
	if code := refusal(err); code != "secret_unset" || calls.Load() != 0 {
		t.Fatalf("an unset secret: code %q, %d requests reached a server", code, calls.Load())
	}
	// A host the package does not name is not reached, secret or not.
	_, err = hostCall(t, host, entry, "net.fetch", map[string]any{"url": other.URL + "/me"})
	if code := refusal(err); code != "forbidden" || calls.Load() != 0 {
		t.Fatalf("a host outside the policy: code %q, %d requests reached a server", code, calls.Load())
	}
	// An error repeats the request, and the scrub reaches that too: a slow
	// answer times out, and the error of a timeout names the URL.
	t.Setenv("CODDY_TEST_GUEST_TOKEN", "top secret/token")
	_, err = hostCall(t, host, entry, "net.fetch", map[string]any{"url": server.URL + "/slow/bot${CODDY_TEST_GUEST_TOKEN}/me", "timeout_ms": 1000})
	if refusal(err) != "network_error" || !strings.Contains(err.Error(), "Client.Timeout") || strings.Contains(err.Error(), "top%20secret") || strings.Contains(err.Error(), "top secret") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("a failed request reported %v, want it scrubbed", err)
	}
	// A disabled extension stops at its next request.
	if _, err := NewStore(home).SetEnabled(entry.ID, entry.SHA256, false); err != nil {
		t.Fatal(err)
	}
	_, err = hostCall(t, host, entry, "net.fetch", map[string]any{"url": server.URL + "/me"})
	if !errors.Is(err, ErrUnavailable) || calls.Load() != 0 {
		t.Fatalf("a disabled extension: %v, %d requests reached a server", err, calls.Load())
	}
}

func TestFetchOfAnAPI2BackendIsUnchanged(t *testing.T) {
	seen := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		seen <- r.Header.Get("Authorization") + "|" + r.URL.Path + "|" + string(body)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	t.Setenv("CODDY_TEST_GUEST_TOKEN", "top-secret-token")
	home := t.TempDir()
	entry := installFetchGuest(t, home, 2, fetchGuestBackend+`}`, `["net.fetch"]`, selfSigned(t))
	answer, err := hostCall(t, &LocalHost{Home: home}, entry, "net.fetch", map[string]any{
		"url": server.URL + "/bot${CODDY_TEST_GUEST_TOKEN}/me",
		// None of the API 3 fields mean anything to an API 2 backend.
		"headers":       map[string]string{"Authorization": "${CODDY_TEST_GUEST_TOKEN}"},
		"timeout_ms":    5,
		"body_handle":   "blob_nope",
		"response_body": "handle",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := <-seen; got != "${CODDY_TEST_GUEST_TOKEN}|/bot${CODDY_TEST_GUEST_TOKEN}/me|" {
		t.Fatalf("the platform saw %q", got)
	}
	// The answer is the one API 2 has always returned.
	result := fetchBody(t, answer)
	if result["status"] != float64(200) || result["base64"] != "b2s=" || result["handle"] != nil {
		t.Fatalf("answer: %s", answer)
	}
}

type upload struct {
	body, filename, mime, field string
	length                      int64
	chunked                     bool
}

// uploadServer takes what a guest sends and reports it on the channel.
func uploadServer(t *testing.T) (*httptest.Server, chan upload) {
	t.Helper()
	uploads := make(chan upload, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := upload{length: r.ContentLength, chunked: len(r.TransferEncoding) != 0}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(32 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
			} else if file, header, err := r.FormFile("data"); err == nil {
				content, _ := io.ReadAll(file)
				_ = file.Close()
				got.body, got.filename, got.mime = string(content), header.Filename, header.Header.Get("Content-Type")
			} else {
				t.Errorf("no file part: %v", err)
			}
			got.field = r.FormValue("kind")
		} else {
			content, _ := io.ReadAll(r.Body)
			got.body = string(content)
		}
		_ = r.Body.Close()
		uploads <- got
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(server.Close)
	return server, uploads
}

// makeBlob creates a blob for the extension of entry through the host calls
// a guest makes, and fills it.
func makeBlob(t *testing.T, host *LocalHost, entry Entry, name, mime string, content []byte) string {
	t.Helper()
	answer, err := hostCall(t, host, entry, "blob.create", map[string]any{"name": name, "mime": mime})
	if err != nil {
		t.Fatal(err)
	}
	handle, _ := fetchBody(t, answer)["handle"].(string)
	answer, err = hostCall(t, host, entry, "blob.write", map[string]any{"handle": handle, "offset": 0, "base64": base64Of(content)})
	if err != nil || fetchBody(t, answer)["size"] != float64(len(content)) {
		t.Fatalf("blob.write: %s %v", answer, err)
	}
	return handle
}

func TestFetchV3SendsBodiesByHandle(t *testing.T) {
	server, uploads := uploadServer(t)
	port := serverPort(server)
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`,"net":{"hosts":["127.0.0.1:`+port+`"]}}`, fetchGuestScopes, selfSigned(t))
	host := &LocalHost{Home: home}
	chunk := bytes.Repeat([]byte("coddy "), 1<<15) // 393,216 bytes
	handle := makeBlob(t, host, entry, "report.bin", "application/octet-stream", chunk)

	answer, err := hostCall(t, host, entry, "net.fetch", map[string]any{
		"url": server.URL + "/upload", "method": "POST", "body_handle": handle,
	})
	if err != nil || fetchBody(t, answer)["status"] != float64(200) {
		t.Fatalf("body by handle: %s %v", answer, err)
	}
	if got := <-uploads; got.body != string(chunk) || got.length != int64(len(chunk)) || got.chunked {
		t.Fatalf("the platform took %d bytes with length %d, chunked %v", len(got.body), got.length, got.chunked)
	}
	answer, err = hostCall(t, host, entry, "net.fetch", map[string]any{
		"url": server.URL + "/upload", "method": "POST",
		// The host assembles the body, so its boundary is the one that goes
		// and not the one in a header of the guest's.
		"headers": map[string]string{"Content-Type": "multipart/form-data; boundary=nope"},
		"multipart": []map[string]any{
			{"name": "data", "handle": handle, "filename": "report.pdf", "mime": "application/pdf"},
			{"name": "kind", "value": "file"},
		},
	})
	if err != nil || fetchBody(t, answer)["status"] != float64(200) {
		t.Fatalf("multipart: %s %v", answer, err)
	}
	got := <-uploads
	if got.body != string(chunk) || got.filename != "report.pdf" || got.mime != "application/pdf" || got.field != "file" {
		t.Fatalf("the platform took %+v", got)
	}
	if got.chunked || got.length <= int64(len(chunk)) {
		t.Fatalf("the multipart body went with length %d, chunked %v", got.length, got.chunked)
	}
	// A request that read a blob leaves the handle to the guest.
	answer, err = hostCall(t, host, entry, "blob.stat", map[string]any{"handle": handle})
	if err != nil || fetchBody(t, answer)["size"] != float64(len(chunk)) {
		t.Fatalf("the handle after two requests: %s %v", answer, err)
	}
}

func TestFetchV3PutsBigAnswersIntoBlobs(t *testing.T) {
	big := bytes.Repeat([]byte("z"), 12<<20) // past the 8 MiB an answer carries inline
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.Body.Close()
		if r.URL.Path == "/error" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("small failure"))
			return
		}
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Content-Disposition", `attachment; filename="snapshot.webp"`)
		_, _ = w.Write(big)
	}))
	defer server.Close()
	port := serverPort(server)
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`,"net":{"hosts":["127.0.0.1:`+port+`"]}}`, fetchGuestScopes, selfSigned(t))
	host := &LocalHost{Home: home}

	answer, err := hostCall(t, host, entry, "net.fetch", map[string]any{"url": server.URL + "/photo", "response_body": "handle"})
	if err != nil {
		t.Fatal(err)
	}
	result := fetchBody(t, answer)
	handle, _ := result["handle"].(string)
	if result["status"] != float64(200) || !strings.HasPrefix(handle, "blob_") || result["size"] != float64(len(big)) || result["base64"] != nil {
		t.Fatalf("answer: %.120s", answer)
	}
	answer, err = hostCall(t, host, entry, "blob.stat", map[string]any{"handle": handle})
	var stat struct {
		Name string `json:"name"`
		MIME string `json:"mime"`
		Size int64  `json:"size"`
	}
	if err != nil || json.Unmarshal(answer, &stat) != nil || stat.Name != "snapshot.webp" || stat.MIME != "image/webp" || stat.Size != int64(len(big)) {
		t.Fatalf("stat: %s %v", answer, err)
	}
	answer, err = hostCall(t, host, entry, "blob.read", map[string]any{"handle": handle, "offset": len(big) - 4, "limit": 100})
	if err != nil || fetchBody(t, answer)["base64"] != "enp6eg==" {
		t.Fatalf("a read at the end: %s %v", answer, err)
	}
	// A failure is small and stays inline, as in API 2.
	answer, err = hostCall(t, host, entry, "net.fetch", map[string]any{"url": server.URL + "/error", "response_body": "handle"})
	if result = fetchBody(t, answer); err != nil || result["status"] != float64(500) || result["base64"] != base64Of([]byte("small failure")) {
		t.Fatalf("a failed answer: %s %v", answer, err)
	}
}

func TestFetchV3RejectsRequestsItCannotSend(t *testing.T) {
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`}`, fetchGuestScopes, selfSigned(t))
	host := &LocalHost{Home: home}
	handle := makeBlob(t, host, entry, "a.bin", "", []byte("abc"))
	for _, tc := range []struct {
		name string
		body map[string]any
		code string
	}{
		{name: "a timeout too short", body: map[string]any{"url": "http://example.org/", "timeout_ms": 999}, code: "invalid_request"},
		{name: "a timeout too long", body: map[string]any{"url": "http://example.org/", "timeout_ms": 120001}, code: "invalid_request"},
		{name: "multipart beside a body", body: map[string]any{"url": "http://example.org/", "multipart": []map[string]any{{"name": "a", "value": "b"}}, "base64": "YQ=="}, code: "invalid_request"},
		{name: "a handle beside base64", body: map[string]any{"url": "http://example.org/", "body_handle": handle, "base64": "YQ=="}, code: "invalid_request"},
		{name: "a part without content", body: map[string]any{"url": "http://example.org/", "multipart": []map[string]any{{"name": "a"}}}, code: "invalid_request"},
		{name: "a part without a name", body: map[string]any{"url": "http://example.org/", "multipart": []map[string]any{{"value": "b"}}}, code: "invalid_request"},
		{name: "a part with a header break in its name", body: map[string]any{"url": "http://example.org/", "multipart": []map[string]any{{"name": "a\r\nX-Injected: 1", "value": "b"}}}, code: "invalid_request"},
		{name: "a handle of another extension", body: map[string]any{"url": "http://example.org/", "body_handle": "blob_nope"}, code: "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := hostCall(t, host, entry, "net.fetch", tc.body)
			if code := refusal(err); code != tc.code {
				t.Fatalf("code %q, want %q (%v)", code, tc.code, err)
			}
		})
	}
}

func TestFetchV3TrustsTheRootsOfThePackage(t *testing.T) {
	certificate := selfSigned(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("private"))
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}}
	server.StartTLS()
	defer server.Close()
	policy := fetchGuestBackend + `,"net":{"hosts":["127.0.0.1:` + serverPort(server) + `"]`

	privateHome, publicHome := t.TempDir(), t.TempDir()
	private := installFetchGuest(t, privateHome, 3, policy+`,"ca_file":"ca.pem"}}`, fetchGuestScopes, certificate)
	public := installFetchGuest(t, publicHome, 3, policy+`}}`, fetchGuestScopes, certificate)

	answer, err := hostCall(t, &LocalHost{Home: privateHome}, private, "net.fetch", map[string]any{"url": server.URL + "/inbox"})
	if err != nil || fetchBody(t, answer)["base64"] != base64Of([]byte("private")) {
		t.Fatalf("with the root of the package: %s %v", answer, err)
	}
	// The root belongs to the one package that names it.
	_, err = hostCall(t, &LocalHost{Home: publicHome}, public, "net.fetch", map[string]any{"url": server.URL + "/inbox"})
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("without the root of the package: %v, want the certificate refused", err)
	}
}

func TestFetchPolicyConfiguresOnlyWhatAPackageDeclares(t *testing.T) {
	for _, tc := range []struct {
		proxy string
		want  bool
	}{{proxy: "", want: false}, {proxy: "none", want: false}, {proxy: "inherit", want: true}} {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		if err := (&fetchPolicy{v3: true, net: &NetManifest{Proxy: tc.proxy}}).configure(transport); err != nil {
			t.Fatal(err)
		}
		if (transport.Proxy != nil) != tc.want {
			t.Fatalf("proxy %q: the transport has a proxy: %v", tc.proxy, transport.Proxy != nil)
		}
	}
	// Whatever the default transport carries, the policy of an API 2 backend
	// leaves it as it was.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	proxied, roots := transport.Proxy != nil, transport.TLSClientConfig
	if err := (&fetchPolicy{}).configure(transport); err != nil || (transport.Proxy != nil) != proxied || transport.TLSClientConfig != roots {
		t.Fatalf("the policy of an API 2 backend changed the transport: %v", err)
	}
}

func TestFetchPolicyRejectsDifferentDigest(t *testing.T) {
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`}`, `["net.fetch"]`, selfSigned(t))
	entry.SHA256 = strings.Repeat("0", 64)
	if _, err := (&LocalHost{Home: home}).fetchPolicyFor(entry); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("fetch policy for stale package: %v", err)
	}
}

func TestFetchDoesNotExposeSubstitutedHost(t *testing.T) {
	t.Setenv("CODDY_TEST_GUEST_TOKEN", "secret-hostname")
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`,"net":{"hosts":["example.org"]},"secret_env":["CODDY_TEST_GUEST_TOKEN"]}`, `["net.fetch"]`, selfSigned(t))
	_, err := hostCall(t, &LocalHost{Home: home}, entry, "net.fetch", map[string]any{"url": "https://${CODDY_TEST_GUEST_TOKEN}.example.com"})
	if refusal(err) != "forbidden" || strings.Contains(err.Error(), "secret-hostname") {
		t.Fatalf("host policy revealed a substituted secret: %v", err)
	}
}

func TestFetchResponseReadFailureUsesNetworkError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("truncated"))
	}))
	defer server.Close()
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`,"net":{"hosts":["127.0.0.1:`+serverPort(server)+`"]}}`, fetchGuestScopes, selfSigned(t))
	for _, mode := range []string{"", "handle"} {
		_, err := hostCall(t, &LocalHost{Home: home}, entry, "net.fetch", map[string]any{"url": server.URL, "response_body": mode})
		if refusal(err) != "network_error" {
			t.Errorf("response_body=%q: %v, want network_error", mode, err)
		}
	}
}
