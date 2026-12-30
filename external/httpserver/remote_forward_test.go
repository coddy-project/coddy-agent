//go:build http

package httpserver

import (
	"bufio"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type remoteForwardStore struct{}

func (remoteForwardStore) Put(credentials.Key, string) error { return credentials.ErrUnavailable }
func (remoteForwardStore) Delete(credentials.Key) error      { return credentials.ErrUnavailable }
func (remoteForwardStore) Get(k credentials.Key) (string, error) {
	if k.Ref != strings.Repeat("a", 32) {
		return "", credentials.ErrUnavailable
	}
	return "upstream-test-token", nil
}

func TestManagedRemoteForward(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer upstream-test-token" || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" || r.Header.Get("X-Coddy-Remote") != "" {
			t.Error("incorrect upstream credentials or leaked ambient headers")
		}
		w.Header().Set("Set-Cookie", "untrusted=1")
		w.Header().Set("Content-Security-Policy", "untrusted")
		w.Header().Set("Cache-Control", "public")
		switch r.URL.Path {
		case "/v1/responses":
			if id := r.Header.Get("X-Coddy-Session-ID"); id != "" {
				w.Header().Set("X-Coddy-Session-ID", id+"-resumed")
			} else {
				w.Header().Set("X-Coddy-Session-ID", "sess_first")
			}
		case "/v1/truncated":
			w.Header().Set("Content-Length", "65536")
			_, _ = io.WriteString(w, strings.Repeat("a", 32768))
		case "/prod/v1/models":
			w.WriteHeader(http.StatusNoContent)
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"remote":true}`))
		case "/coddy/sessions/test/assets":
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != "fake-upload" || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "multipart/form-data; boundary=test" {
				t.Error("upload request not preserved")
			}
			w.WriteHeader(http.StatusCreated)
		case "/coddy/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: ready\n\n")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Error(err)
			}
			<-r.Context().Done()
		case "/v1/models/redirect":
			http.Redirect(w, r, "/v1/models", http.StatusFound)
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
		}
	}))
	defer upstream.Close()
	home := t.TempDir()
	paths := config.Paths{Home: home, CWD: home, ConfigPath: filepath.Join(home, "config.yaml"), Credentials: credentials.New("test", remoteForwardStore{})}
	data := "httpserver:\n  auth_token: local-test-token\n  remotes:\n    - name: test\n      url: " + upstream.URL + "\n      token_ref: " + strings.Repeat("a", 32) + "\n"
	if err := os.WriteFile(paths.ConfigPath, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	mgr := session.NewManager(cfg, noopSender{}, nil, log, home, nil)
	srv := New(cfg, mgr, log, home)
	local := httptest.NewServer(srv.Handler())
	defer local.Close()
	route := cfg.HTTPServer.Remotes[0].TokenRoute()
	for _, tc := range []struct {
		name, path, origin, marker, auth string
		want                             int
	}{
		{"models", route + "/v1/models", local.URL, "1", "local-test-token", 200},
		{"redirect", route + "/v1/models/redirect", local.URL, "1", "local-test-token", 502},
		{"wrong origin", route + "/v1/models", "https://elsewhere.test", "1", "local-test-token", 403},
		{"missing marker", route + "/v1/models", local.URL, "", "local-test-token", 403},
		{"anonymous", route + "/v1/models", local.URL, "1", "", 401},
		{"unknown route", "/coddy/remotes/" + strings.Repeat("b", 64) + "/v1/models", local.URL, "1", "local-test-token", 404},
		{"recursion", route + "/swarm/nodes/test" + route + "/v1/models", local.URL, "1", "local-test-token", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, local.URL+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Authorization", "Bearer "+tc.auth)
			req.Header.Set("X-Coddy-Remote", tc.marker)
			req.Header.Set("Cookie", "local-only=secret")
			res, err := local.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != tc.want {
				t.Fatalf("managed forwarding returned %d, want %d", res.StatusCode, tc.want)
			}
			if res.Header.Get("Location") != "" || res.Header.Get("Set-Cookie") != "" || res.Header.Get("Cache-Control") == "public" || res.Header.Get("Content-Security-Policy") == "untrusted" {
				t.Fatal("untrusted upstream response headers escaped")
			}
		})
	}
	t.Run("stream", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, local.URL+route+"/coddy/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Authorization", "Bearer local-test-token")
		req.Header.Set("X-Coddy-Remote", "1")
		client := *local.Client()
		client.Timeout = 5 * time.Second
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		line, err := bufio.NewReader(res.Body).ReadString('\n')
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || err != nil || line != "data: ready\n" {
			t.Fatalf("stream returned status %d, first line %q, error %v", res.StatusCode, line, err)
		}
	})
	t.Run("upload", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, local.URL+route+"/coddy/sessions/test/assets", strings.NewReader("fake-upload"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", local.URL)
		req.Header.Set("Authorization", "Bearer local-test-token")
		req.Header.Set("X-Coddy-Remote", "1")
		req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
		res, err := local.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("upload returned %d", res.StatusCode)
		}
	})
	t.Run("native session", func(t *testing.T) {
		mobile := *cfg
		mobile.HTTPServer.AuthToken = ""
		mobileSrv := New(&mobile, session.NewManager(&mobile, noopSender{}, nil, log, home, nil), log, home)
		next := mobileSrv.Handler()
		app := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c, err := r.Cookie("native"); err == nil && c.Value == "valid" {
				r = AuthenticatedHostRequest(r, paths.Credentials)
			}
			next.ServeHTTP(w, r)
		}))
		defer app.Close()
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		client := app.Client()
		client.Jar = jar
		for cookie, want := range map[string]int{"valid": 200, "wrong": 403} {
			req, err := http.NewRequest("GET", app.URL+route+"/v1/models", nil)
			if err != nil {
				t.Fatal(err)
			}
			jar.SetCookies(req.URL, []*http.Cookie{{Name: "native", Value: cookie, Secure: true, HttpOnly: true}})
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.Header.Set("X-Coddy-Remote", "1")
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != want {
				t.Errorf("native session %s status %d, want %d", cookie, res.StatusCode, want)
			}
		}
	})
	t.Run("session continuity", func(t *testing.T) {
		id := ""
		for _, want := range []string{"sess_first", "sess_first-resumed"} {
			req, err := http.NewRequest("POST", local.URL+route+"/v1/responses", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", local.URL)
			req.Header.Set("Authorization", "Bearer local-test-token")
			req.Header.Set("X-Coddy-Remote", "1")
			req.Header.Set("X-Coddy-Session-ID", id)
			res, err := local.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			id = res.Header.Get("X-Coddy-Session-ID")
			if id != want {
				t.Errorf("remote session %q, want %q", id, want)
			}
		}
	})
	t.Run("truncated response", func(t *testing.T) {
		req, err := http.NewRequest("GET", local.URL+route+"/v1/truncated", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", local.URL)
		req.Header.Set("Authorization", "Bearer local-test-token")
		req.Header.Set("X-Coddy-Remote", "1")
		res, err := local.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if partial, err := io.ReadAll(res.Body); err == nil || len(partial) == 0 {
			t.Fatalf("expected a partial response and read error; got %d bytes, %v", len(partial), err)
		}
	})
	t.Run("base path", func(t *testing.T) {
		custom := *cfg
		rem := cfg.HTTPServer.Remotes[0]
		rem.URL += "/prod/"
		custom.HTTPServer.Remotes = []config.HTTPRemote{rem}
		srv.ReplaceConfig(&custom)
		defer srv.ReplaceConfig(cfg)
		req, err := http.NewRequest("GET", local.URL+rem.TokenRoute()+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", local.URL)
		req.Header.Set("Authorization", "Bearer local-test-token")
		req.Header.Set("X-Coddy-Remote", "1")
		res, err := local.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != 204 {
			t.Errorf("base path status %d", res.StatusCode)
		}
	})
	t.Run("desktop without backend", func(t *testing.T) {
		desktop := *cfg
		desktop.Paths.Credentials = nil
		srv.ReplaceConfig(&desktop)
		req, err := http.NewRequest(http.MethodGet, local.URL+route+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", local.URL)
		req.Header.Set("Authorization", "Bearer local-test-token")
		req.Header.Set("X-Coddy-Remote", "1")
		res, err := local.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("desktop route returned %d", res.StatusCode)
		}
	})
	if calls.Load() != 9 {
		t.Fatalf("upstream got %d calls, want 9", calls.Load())
	}
}
