//go:build http

package httpserver

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func workspaceRequest(e *changesEnv, method, route string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/coddy/sessions/"+e.id+"/workspace/"+route, bytes.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

func TestWorkspaceViewerCORSAndOpenAPI(t *testing.T) {
	e := newChangesEnv(t)
	e.srv.activeCfg().HTTPServer.CORS = config.HTTPCORSConfig{Enabled: true, AllowedOrigins: []string{"https://ui.example"}}
	w := workspaceRequest(e, "OPTIONS", "raw?path_rel=a.txt", nil, map[string]string{"Origin": "https://ui.example", "Access-Control-Request-Method": "HEAD", "Access-Control-Request-Headers": "Range, If-None-Match"})
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Origin") != "https://ui.example" {
		t.Fatalf("preflight: %d %v", w.Code, w.Header())
	}
	for header, want := range map[string]string{"Access-Control-Allow-Methods": "HEAD", "Access-Control-Allow-Headers": "Range", "Access-Control-Expose-Headers": "ETag"} {
		if !strings.Contains(w.Header().Get(header), want) {
			t.Fatalf("%s: %v", header, w.Header())
		}
	}
	paths := openAPISpec()["paths"].(map[string]interface{})
	for _, route := range []string{"tree", "raw", "text", "entry", "media-token", "stat"} {
		if _, ok := paths["/coddy/sessions/{id}/workspace/"+route]; !ok {
			t.Fatalf("missing OpenAPI route %s", route)
		}
	}
}

func TestWorkspaceViewerETagChangesWithWorkspace(t *testing.T) {
	e := newChangesEnv(t)
	other := t.TempDir()
	writeInWorkspace(t, e.cwd, "a.txt", "old")
	writeInWorkspace(t, other, "a.txt", "new")
	stamp := time.Now().Add(-time.Minute)
	for _, dir := range []string{e.cwd, other} {
		if err := os.Chtimes(filepath.Join(dir, "a.txt"), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	w := workspaceRequest(e, "GET", "raw?path_rel=a.txt", nil, nil)
	etag := w.Header().Get("ETag")
	e.srv.mgr.SessionByID(e.id).SetCWD(other)
	w = workspaceRequest(e, "GET", "raw?path_rel=a.txt", nil, map[string]string{"If-None-Match": etag})
	if w.Code != 200 || w.Body.String() != "new" || w.Header().Get("ETag") == etag {
		t.Fatalf("old workspace cache survived: %d %s %v", w.Code, w.Body.String(), w.Header())
	}
}

func TestWorkspaceViewerCapabilityExpiryAndWorkspaceBinding(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "a.txt", "original")
	e.srv.SetExtraAuthTokens([]string{"test-secret"})
	claim := workspaceCapability{Version: 1, Session: e.id, Path: "a.txt", Workspace: workspaceIdentity(e.cwd)}
	sign := func(c workspaceCapability) string {
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		payload := base64.RawURLEncoding.EncodeToString(data)
		mac := hmac.New(sha256.New, e.srv.workspaceSigningKey())
		_, _ = mac.Write([]byte(payload))
		return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	}
	for _, exp := range []int64{time.Now().Add(-time.Second).Unix(), time.Now().Add(2 * time.Hour).Unix()} {
		claim.Expires = exp
		w := workspaceRequest(e, "GET", "raw?path_rel=a.txt&access_token="+sign(claim), nil, nil)
		if w.Code != 401 {
			t.Fatalf("expiry %d accepted: %d", exp, w.Code)
		}
	}
	claim.Expires = time.Now().Add(time.Minute).Unix()
	claim.Session = "another-session"
	w := workspaceRequest(e, "GET", "raw?path_rel=a.txt&access_token="+sign(claim), nil, nil)
	if w.Code != 401 {
		t.Fatalf("another session accepted: %d", w.Code)
	}
	claim.Session = e.id
	token := sign(claim)
	e.srv.mgr.SessionByID(e.id).SetCWD(t.TempDir())
	w = workspaceRequest(e, "GET", "raw?path_rel=a.txt&access_token="+token, nil, nil)
	if w.Code != 401 {
		t.Fatalf("changed workspace accepted: %d", w.Code)
	}
}

func TestWorkspaceViewerRawHeadersSniffAndRanges(t *testing.T) {
	e := newChangesEnv(t)
	body := strings.Repeat("text contents ", 200)
	writeInWorkspace(t, e.cwd, "fake.png", body)
	w := workspaceRequest(e, "GET", "raw?path_rel=fake.png", nil, nil)
	if w.Code != 200 || w.Body.String() != body || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("sniff/reset: %d %v, bytes=%d", w.Code, w.Header(), w.Body.Len())
	}
	for name, want := range map[string]string{"Cache-Control": "private, no-cache", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Accept-Ranges": "bytes"} {
		if w.Header().Get(name) != want {
			t.Fatalf("%s = %q", name, w.Header().Get(name))
		}
	}
	etag := w.Header().Get("ETag")
	w = workspaceRequest(e, "HEAD", "raw?path_rel=fake.png", nil, nil)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
		t.Fatalf("HEAD: %d %v", w.Code, w.Header())
	}
	w = workspaceRequest(e, "GET", "raw?path_rel=fake.png", nil, map[string]string{"If-None-Match": etag})
	if w.Code != 304 {
		t.Fatalf("raw revalidation: %d", w.Code)
	}
	w = workspaceRequest(e, "GET", "raw?path_rel=fake.png", nil, map[string]string{"Range": "bytes=999999-"})
	if w.Code != 416 {
		t.Fatalf("invalid range: %d", w.Code)
	}
	w = workspaceRequest(e, "GET", "tree?include_hidden=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("explicit hidden navigation: %d", w.Code)
	}
}

func TestWorkspaceViewerTreeAndLongText(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "a.go", strings.Repeat("hello world\n", 100000))
	writeInWorkspace(t, e.cwd, "b.md", "# title\n")
	writeInWorkspace(t, e.cwd, ".hidden", "secret")
	w := workspaceRequest(e, "GET", "tree?limit=1", nil, nil)
	if w.Code != 200 {
		t.Fatalf("tree: %d %s", w.Code, w.Body.String())
	}
	var tree struct {
		Entries []struct {
			Name string `json:"name"`
		}
		Cursor  string `json:"next_cursor"`
		HasMore bool   `json:"has_more"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tree); err != nil {
		t.Fatal(err)
	}
	if len(tree.Entries) != 1 || tree.Entries[0].Name != "a.go" || !tree.HasMore || tree.Cursor != "f/a.go" {
		t.Fatalf("page: %+v", tree)
	}
	w = workspaceRequest(e, "GET", "text?path_rel=a.go&offset=99998&max_lines=1", nil, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"next_offset":99999`) || !strings.Contains(w.Body.String(), `"has_more":true`) {
		t.Fatalf("long text: %d %s", w.Code, w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	w = workspaceRequest(e, "GET", "text?path_rel=a.go", nil, map[string]string{"If-None-Match": etag})
	if w.Code != 304 {
		t.Fatalf("revalidation = %d", w.Code)
	}
	writeInWorkspace(t, e.cwd, "a.go", "changed\n")
	w = workspaceRequest(e, "GET", "text?path_rel=a.go&etag="+url.QueryEscape(etag), nil, nil)
	if w.Code != 409 {
		t.Fatalf("changed paging = %d", w.Code)
	}
}

// A folder lists its folders first, then its files, each group by name, and a
// page boundary falls anywhere in that order: the cursor carries the group of
// the last row as well as its name.
func TestWorkspaceViewerTreeListsFoldersFirstAcrossPages(t *testing.T) {
	e := newChangesEnv(t)
	for _, dir := range []string{"zeta", "Alpha", "mid"} {
		if err := os.MkdirAll(filepath.Join(e.cwd, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeInWorkspace(t, e.cwd, "b.md", "b")
	writeInWorkspace(t, e.cwd, "a.go", "a")
	writeInWorkspace(t, e.cwd, "zeta/z.txt", "z")
	writeInWorkspace(t, e.cwd, "Alpha/a.txt", "a")
	writeInWorkspace(t, e.cwd, "mid/m.txt", "m")
	type page struct {
		Entries []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		Cursor  string `json:"next_cursor"`
		HasMore bool   `json:"has_more"`
	}
	read := func(query string) page {
		t.Helper()
		w := workspaceRequest(e, "GET", "tree?"+query, nil, nil)
		if w.Code != 200 {
			t.Fatalf("tree %s: %d %s", query, w.Code, w.Body.String())
		}
		var p page
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var names []string
	for _, row := range read("").Entries {
		names = append(names, row.Name)
	}
	// The changes env keeps a file of its own at the root; only the order matters.
	var ours []string
	for _, n := range names {
		switch n {
		case "Alpha", "mid", "zeta", "a.go", "b.md":
			ours = append(ours, n)
		}
	}
	if got := strings.Join(ours, ","); got != "Alpha,mid,zeta,a.go,b.md" {
		t.Fatalf("one page lists %q, want folders first", strings.Join(names, ","))
	}
	var walked []string
	cursor := ""
	for i := 0; i < 20; i++ {
		p := read("limit=2&cursor=" + url.QueryEscape(cursor))
		for _, row := range p.Entries {
			walked = append(walked, row.Name)
		}
		if !p.HasMore {
			break
		}
		cursor = p.Cursor
	}
	if strings.Join(walked, ",") != strings.Join(names, ",") {
		t.Fatalf("pages of two walk %q, one page lists %q", strings.Join(walked, ","), strings.Join(names, ","))
	}
}

func TestWorkspaceViewerCapabilitiesAndRawBoundary(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "a.txt", "hello world")
	writeInWorkspace(t, e.cwd, "evil.svg", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	e.srv.SetExtraAuthTokens([]string{"test-secret"})
	w := workspaceRequest(e, "POST", "media-token", []byte(`{"path_rel":"a.txt"}`), map[string]string{"Authorization": "Bearer test-secret"})
	if w.Code != 200 {
		t.Fatalf("mint: %d %s", w.Code, w.Body.String())
	}
	var token struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &token); err != nil {
		t.Fatal(err)
	}
	raw := "raw?path_rel=a.txt&access_token=" + url.QueryEscape(token.Token)
	w = workspaceRequest(e, "GET", raw, nil, map[string]string{"Range": "bytes=0-4"})
	if w.Code != 206 || w.Body.String() != "hello" {
		t.Fatalf("capability Range: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{raw + "&download=1", strings.Replace(raw, "a.txt", "evil.svg", 1), raw + "x"} {
		w = workspaceRequest(e, "GET", bad, nil, nil)
		if w.Code != 401 {
			t.Fatalf("capability accepted mismatch: %s => %d", bad, w.Code)
		}
	}
	w = workspaceRequest(e, "GET", "raw?path_rel=evil.svg", nil, map[string]string{"Authorization": "Bearer test-secret"})
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("active content inline: %d %v", w.Code, w.Header())
	}
	w = workspaceRequest(e, "GET", "raw?path_rel=../outside", nil, map[string]string{"Authorization": "Bearer test-secret"})
	if w.Code != 400 {
		t.Fatalf("traversal: %d", w.Code)
	}
}

// The chat asks which paths an answer names are files it can open; a path
// that leaves the workspace or names nothing is simply not reported.
func TestWorkspaceStatReportsOnlyWhatIsInTheWorkspace(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "docs/a.md", "a")
	outside := filepath.Join(filepath.Dir(e.cwd), "outside.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(e.cwd, "link.md")
	if err := os.Symlink(filepath.Join(e.cwd, "docs", "a.md"), link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	asked := []string{"docs/a.md", "./docs/a.md", "docs", "link.md", "../outside.txt", outside, "missing.go", "", "docs/a.md"}
	body, _ := json.Marshal(map[string][]string{"paths": asked})
	w := workspaceRequest(e, "POST", "stat", body, map[string]string{"Content-Type": "application/json"})
	if w.Code != 200 {
		t.Fatalf("stat: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		Object  string `json:"object"`
		Entries []struct {
			Path string `json:"path_rel"`
			Kind string `json:"kind"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, entry := range res.Entries {
		if _, twice := got[entry.Path]; twice {
			t.Fatalf("%q reported twice: %s", entry.Path, w.Body.String())
		}
		got[entry.Path] = entry.Kind
	}
	want := map[string]string{"docs/a.md": "file", "./docs/a.md": "file", "docs": "directory", "link.md": "symlink"}
	if res.Object != "coddy.workspace_stat" || len(got) != len(want) {
		t.Fatalf("stat answered %s, want %v", w.Body.String(), want)
	}
	for path, kind := range want {
		if got[path] != kind {
			t.Fatalf("%q is %q, want %q: %s", path, got[path], kind, w.Body.String())
		}
	}
	for _, bad := range [][]byte{[]byte(`{`), []byte(`{"paths":"a"}`), mustJSON(t, map[string][]string{"paths": make([]string, workspaceStatMaxPaths+1)})} {
		if w := workspaceRequest(e, "POST", "stat", bad, nil); w.Code != 400 {
			t.Fatalf("stat accepted %.40s: %d", bad, w.Code)
		}
	}
	if w := workspaceRequest(e, "POST", "stat", []byte(`{"paths":[]}`), nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"entries":[]`) {
		t.Fatalf("empty stat: %d %s", w.Code, w.Body.String())
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWorkspaceRawExplicitCapabilityIsAuthoritative(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "a.txt", "content")
	cfg := *e.srv.activeCfg()
	cfg.HTTPServer.Login.OIDC = config.HTTPOIDCConfig{Enable: true, Issuer: "https://issuer.example", ClientID: "client", ClientSecret: "fixture", RedirectURL: testOIDCOrigin + oidcCallbackPath, RequiredRole: "operator"}
	e.srv.SetExtraAuthTokens([]string{"machine"})
	e.srv.ReplaceConfig(&cfg)
	headers := map[string]string{"Authorization": "Bearer machine"}
	minted := workspaceRequest(e, "POST", "media-token", []byte(`{"path_rel":"a.txt"}`), headers)
	var scoped struct{ Token string }
	if minted.Code != 200 || json.Unmarshal(minted.Body.Bytes(), &scoped) != nil || scoped.Token == "" {
		t.Fatalf("mint scoped token: %d", minted.Code)
	}
	tokenQuery := "access_token=" + url.QueryEscape(scoped.Token)
	badSignature, _, ok := strings.Cut(scoped.Token, ".")
	if !ok {
		t.Fatal("missing capability signature")
	}

	for _, method := range []string{"GET", "HEAD"} {
		if w := workspaceRequest(e, method, "raw?path_rel=a.txt", nil, headers); w.Code != http.StatusOK {
			t.Fatalf("absent capability: %d", w.Code)
		}
		if w := workspaceRequest(e, method, "raw?path_rel=a.txt&"+tokenQuery, nil, nil); w.Code != 200 {
			t.Fatalf("valid scoped token: %d", w.Code)
		}
		for _, query := range []string{"access_token=", "access_token", "access_token=invalid", "access_token=%GG", tokenQuery + "&access_token=invalid", "access_token=" + url.QueryEscape(badSignature+".AA")} {
			if w := workspaceRequest(e, method, "raw?path_rel=a.txt&"+query, nil, headers); w.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: %d", method, query, w.Code)
			}
		}
	}
}
