//go:build http

package httpserver

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
)

func TestProjectCopyRejectsForwardedLoopback(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/coddy/projects/example/copy", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}))
	if !projectCopyLocalRequest(r) {
		t.Fatal("direct loopback request refused")
	}
	r.Header.Set("Forwarded", "for=203.0.113.1")
	if projectCopyLocalRequest(r) {
		t.Fatal("forwarded request accepted")
	}
	r.Header.Del("Forwarded")
	r.Header.Set("X-Coddy-Remote", "1")
	if projectCopyLocalRequest(r) {
		t.Fatal("Coddy remote request accepted")
	}
	r.Header.Del("X-Coddy-Remote")
	r.URL.RawPath = "/coddy/projects/example/%63opy"
	if projectCopyLocalRequest(r) {
		t.Fatal("encoded copy path accepted")
	}
}

func TestProjectCopyForgetConfirmation(t *testing.T) {
	for _, query := range []string{"revision=rev", "confirm=forget&revision=rev&revision=other", "confirm=delete&revision=rev", "confirm=forget&revision=rev&path=/tmp"} {
		if _, ok := projectCopyForgetRevision(query); ok {
			t.Errorf("accepted %q", query)
		}
	}
	if revision, ok := projectCopyForgetRevision("confirm=forget&revision=rev"); !ok || revision != "rev" {
		t.Fatal("valid confirmation rejected")
	}
}

func TestProjectCopyRouteRequiresAuthentication(t *testing.T) {
	fixture := newProjectArchiveFixture(t)
	cfg := *fixture.mgr.Cfg()
	const token = "local-copy-token"
	s := New(&cfg, fixture.mgr, slog.New(slog.DiscardHandler), fixture.workspace)
	s.SetExtraAuthTokens([]string{token})
	t.Cleanup(s.Drain)
	local := httptest.NewServer(s.Handler())
	t.Cleanup(local.Close)
	path := local.URL + "/coddy/projects/" + fixture.projectID + "/copy"
	for _, tc := range []struct {
		method, token string
		want          int
	}{
		{http.MethodGet, "bad", http.StatusUnauthorized},
		{http.MethodDelete, token, http.StatusBadRequest},
	} {
		req, err := http.NewRequestWithContext(t.Context(), tc.method, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tc.token)
		res, err := local.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.method, res.StatusCode, tc.want)
		}
	}
}

func TestProjectCopyNativeHostAuthentication(t *testing.T) {
	fixture := newProjectArchiveFixture(t)
	cfg := *fixture.mgr.Cfg()
	cfg.Paths.Credentials = credentials.New("copy-test", nil)
	s := New(&cfg, fixture.mgr, slog.New(slog.DiscardHandler), fixture.workspace)
	s.ReplaceConfig(&cfg)
	t.Cleanup(s.Drain)
	for _, tc := range []struct {
		name, origin, forwarded string
		marked                  bool
		want                    int
	}{
		{name: "unauthenticated", want: 404},
		{name: "authenticated host", marked: true, origin: "http://127.0.0.1", want: 400},
		{name: "cross-origin", marked: true, origin: "http://localhost", want: 403},
		{name: "forwarded", marked: true, origin: "http://127.0.0.1", forwarded: "for=127.0.0.1", want: 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/coddy/projects/example/copy", nil)
			r.RemoteAddr = "127.0.0.1:12345"
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}))
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("X-Coddy-Authenticated-Host", "1")
			if tc.forwarded != "" {
				r.Header.Set("Forwarded", tc.forwarded)
			}
			if tc.marked {
				r = AuthenticatedHostRequest(r, cfg.Paths.Credentials)
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}
}

func TestProjectCopyOpenAPI(t *testing.T) {
	paths := openAPISpec()["paths"].(map[string]any)
	item := paths[projectCopyPattern].(map[string]any)
	for method, want := range map[string]int{"get": 1, "delete": 3} {
		op := item[method].(map[string]any)
		params, ok := op["parameters"].([]any)
		if !ok || len(params) != want || params[0].(map[string]any)["name"] != "id" {
			t.Errorf("%s: parameters = %v", method, op["parameters"])
		}
		if op["responses"].(map[string]any)["403"] == nil {
			t.Errorf("%s: missing 403 response", method)
		}
	}
}
