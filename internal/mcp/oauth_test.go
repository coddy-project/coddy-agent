package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func TestOAuthProjectApproval(t *testing.T) {
	cfg, srv := oauthFixture(t, "https://example.test/mcp")
	srv.Origin = OriginProject
	cwd := t.TempDir()
	entry := config.MCPJSONFromServer(srv.Config)
	if err := config.UpsertMCPJSONServer(config.MCPJSONPath(cwd), srv.Config.Name, entry); err != nil {
		t.Fatal(err)
	}
	gate := NewTrustGate(cfg)
	var blocked *BlockedError
	if err := gate.OAuth(testCtx(t), srv, cwd, nil); !errors.As(err, &blocked) {
		t.Fatalf("before approval: %v", err)
	}
	entry.OAuth = nil
	if err := SaveServer(cfg, cwd, srv.Config.Name, ScopeLocal, entry, ""); err == nil {
		t.Fatal("kept an unseen OAuth setting from the checkout")
	}
	if err := SaveServer(cfg, cwd, srv.Config.Name, ScopeLocal, entry, Fingerprint(srv.Config)); err != nil {
		t.Fatal(err)
	}
	if err := gate.Check(cwd, srv); err != nil {
		t.Fatal(err)
	}
	srv.Config.OAuth.ClientID = "changed"
	if err := gate.Check(cwd, srv); !errors.As(err, &blocked) {
		t.Fatal("editing OAuth did not invalidate approval")
	}
}

func TestOAuthIsolation(t *testing.T) {
	cfg, srv := oauthFixture(t, "https://example.test/mcp")
	srv.oauthHome = cfg.Paths.Home
	cwd := t.TempDir()
	key := PoolKey(srv, cwd)
	for _, change := range []func(*ManagedServer){
		func(s *ManagedServer) { s.Config.OAuth = nil },
		func(s *ManagedServer) { s.Config.OAuth = &config.MCPOAuthConfig{ClientID: "other"} },
		func(s *ManagedServer) { s.Config.OAuth = &config.MCPOAuthConfig{ClientID: "my-mcp", Scope: "write"} },
		func(s *ManagedServer) { s.Config.URL += "/other" },
		func(s *ManagedServer) { s.Origin = OriginProject },
		func(s *ManagedServer) { s.Origin = OriginClient },
	} {
		other := srv
		change(&other)
		if PoolKey(other, cwd) == key {
			t.Fatalf("shared credentials with %+v", other)
		}
	}
	srv.Origin = OriginProject
	if PoolKey(srv, cwd) == PoolKey(srv, t.TempDir()) {
		t.Fatal("two projects shared a credential")
	}
	srv.Config.Headers = []config.HTTPHeaderConfig{{Name: "aUthorization", Value: "hidden"}}
	if _, err := newOAuthClient(srv, cwd); err == nil || strings.Contains(err.Error(), "hidden") {
		t.Fatalf("conflicting Authorization: %v", err)
	}
}

func storeOAuthFixture(t *testing.T, srv ManagedServer, home string, token oauth2.Token) *oauthClient {
	t.Helper()
	srv.oauthHome = home
	a, err := newOAuthClient(srv, "")
	if err != nil {
		t.Fatal(err)
	}
	issuer := strings.Replace(a.resource, "http://", "https://", 1)
	if err := a.bindIssuer(t.Context(), issuer); err != nil {
		t.Fatal(err)
	}
	if err := updateStateFile(a.path, func() error {
		return a.save(oauthCredential{Issuer: issuer, TokenURL: issuer + "/token", Token: token, Scope: "files:read"})
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOAuthRefreshRotation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) != 1 || r.PostFormValue("refresh_token") != "once" {
			http.Error(w, "used token twice", http.StatusBadRequest)
			return
		}
		if _, err := fmt.Fprint(w, `{"access_token":"next","refresh_token":"rotated","expires_in":120}`); err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	}))
	defer server.Close()
	cfg, srv := oauthFixture(t, server.URL)
	a := storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "expired", RefreshToken: "once", Expiry: time.Now().Add(-time.Hour)})
	a.roots = oauthTestRoots(server)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := a.accessToken(t.Context())
			if err != nil || got != "next" {
				t.Errorf("refresh: %v", err)
			}
		})
	}
	wg.Wait()
	cred, err := a.load()
	if err != nil || cred.Token.RefreshToken != "rotated" || calls.Load() != 1 {
		t.Fatalf("refresh token not rotated: %v", err)
	}
	if fi, err := os.Stat(a.path); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0600 {
		t.Fatalf("credential file: %v, %v", fi, err)
	}
}

func TestOAuthSaveReportsCommittedTokenOnSyncFailure(t *testing.T) {
	cfg, srv := oauthFixture(t, "https://example.test/mcp")
	a := storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "old"})
	cred, err := a.load()
	if err != nil {
		t.Fatal(err)
	}
	cred.Token.AccessToken = "next"
	restore := platform.InjectDirSyncFault()
	err = a.save(cred)
	restore()
	if !errors.Is(err, platform.ErrWriteNotDurable) {
		t.Fatalf("expected a committed write with a sync error, got %v", err)
	}
	if token, err := a.accessToken(t.Context()); err != nil || token != "next" {
		t.Fatalf("new token not available after replacement: %v", err)
	}
}

func TestOAuthRejectsForeignEndpointAndSanitizesErrors(t *testing.T) {
	var reached atomic.Bool
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Store(true) }))
	defer foreign.Close()
	for _, mode := range []string{"redirect", "error", "sse"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer opaque-value" {
					t.Error("missing bearer")
				}
				switch mode {
				case "redirect":
					http.Redirect(w, r, foreign.URL, http.StatusTemporaryRedirect)
				case "error":
					http.Error(w, r.Header.Get("Authorization"), http.StatusUnauthorized)
				case "sse":
					w.Header().Set("Content-Type", "text/event-stream")
					if _, err := fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", foreign.URL); err != nil {
						t.Errorf("write fixture response: %v", err)
					}
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			cfg, srv := oauthFixture(t, server.URL)
			if mode == "sse" {
				srv.Config.Type = "sse"
			}
			storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "opaque-value"})
			_, err := NewTrustGate(cfg).Probe(testCtx(t), srv, "", slog.Default())
			if err == nil || strings.Contains(err.Error(), "opaque-value") || reached.Load() {
				t.Fatalf("unsafe %s: %v, contacted=%v", mode, err, reached.Load())
			}
		})
	}
}

func TestOAuthLegacySSEFallback(t *testing.T) {
	legacy := newFakeLegacySSEServer(t)
	defer legacy.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer opaque-value" {
			http.Error(w, "missing bearer", http.StatusUnauthorized)
			return
		}
		legacy.Config.Handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	cfg, srv := oauthFixture(t, proxy.URL+"/sse")
	storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "opaque-value"})
	tools, err := NewTrustGate(cfg).Probe(testCtx(t), srv, "", slog.Default())
	if err != nil || len(tools) != 1 || tools[0].Name != "sse_echo" {
		t.Fatalf("fallback: %v %v", tools, err)
	}
}

func TestOAuthCallbackFailure(t *testing.T) {
	for _, mode := range []string{"denied", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(testCtx(t))
			defer cancel()
			cfg := &oauth2.Config{ClientID: "public", Endpoint: oauth2.Endpoint{AuthURL: "https://example.test/authorize"}, Scopes: []string{"read", "write"}}
			code, err := authorizationCode(ctx, cfg, oauthDiscovery{Issuer: "https://example.test"}, "https://example.test/mcp", oauth2.GenerateVerifier(), func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil {
					return err
				}
				q := u.Query()
				if q.Get("scope") != "read write" {
					t.Error("missing scope")
				}
				if mode == "cancelled" {
					cancel()
					return nil
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.Get("redirect_uri")+"?error=denied&error_description=private&state="+url.QueryEscape(q.Get("state")), nil)
				if err != nil {
					return err
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return err
				}
				return resp.Body.Close()
			})
			if code != "" || err == nil || strings.Contains(err.Error(), "private") || mode == "cancelled" && !errors.Is(err, context.Canceled) || mode == "denied" && !strings.Contains(err.Error(), "denied") {
				t.Fatalf("unexpected callback result: %v", err)
			}
		})
	}
}

func TestOAuthInvalidTokenResponse(t *testing.T) {
	for _, reply := range []string{`{"access_token":"secret","expires_in":0}`, `{"access_token":"secret\r\n"}`, `{"access_token":"secret","token_type":"Basic"}`, `{"error":"secret"}`} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := fmt.Fprint(w, reply); err != nil {
				t.Errorf("write fixture response: %v", err)
			}
		}))
		a := oauthClient{resource: server.URL, clientID: "demo", roots: oauthTestRoots(server)}
		_, err := a.tokenRequest(t.Context(), server.URL, url.Values{})
		server.Close()
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("expected sanitized rejection for %s, got %v", reply, err)
		}
	}
}

func TestOAuthRejectsIncompatibleEdit(t *testing.T) {
	cfg, srv := oauthFixture(t, "https://example.test/mcp")
	for _, entry := range []config.MCPJSONServer{{Type: "stdio", Command: "demo"}, {URL: srv.Config.URL, Headers: map[string]string{"authorization": "other"}}} {
		if err := SaveServer(cfg, "", srv.Config.Name, ScopeGlobal, entry, ""); err == nil || !strings.Contains(err.Error(), "OAuth") {
			t.Fatalf("incompatible save: %v", err)
		}
		got, err := config.ReadMCPJSONFile(config.GlobalMCPJSONPath(cfg.Paths.Home))
		if err != nil || got[srv.Config.Name].URL != srv.Config.URL || len(got[srv.Config.Name].Headers) != 0 {
			t.Fatalf("changed stored settings: %v", err)
		}
	}
}

func TestOAuthShortLivedToken(t *testing.T) {
	for _, refresh := range []string{"", "renew"} {
		cfg, srv := oauthFixture(t, "http://127.0.0.1:1/mcp")
		a := storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "active", RefreshToken: refresh, Expiry: time.Now().Add(8 * time.Second)})
		if got, err := a.accessToken(t.Context()); err != nil || got != "active" {
			t.Fatalf("short-lived token: %v", err)
		}
	}
}

func TestOAuthUnauthorizedRefreshDoesNotReplayTool(t *testing.T) {
	var refresh, posts atomic.Int32
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refresh.Add(1)
		if _, err := fmt.Fprint(w, `{"access_token":"next","expires_in":120}`); err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	}))
	defer provider.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if r.Header.Get("Authorization") != "Bearer next" {
			http.Error(w, "hidden", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	cfg, srv := oauthFixture(t, server.URL)
	a := storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "old", RefreshToken: "renew"})
	a.roots = oauthTestRoots(provider)
	cred, err := a.load()
	if err != nil {
		t.Fatal(err)
	}
	cred.TokenURL = provider.URL + "/token"
	if err := a.save(cred); err != nil {
		t.Fatal(err)
	}
	send := func() error {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, strings.NewReader(`{"method":"tools/call"}`))
		if err != nil {
			return err
		}
		resp, err := a.RoundTrip(req)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
	if err := send(); !errors.Is(err, errOAuthRequest) || strings.Contains(err.Error(), "hidden") || posts.Load() != 1 || refresh.Load() != 1 {
		t.Fatalf("first call: %v, posts=%d, refreshes=%d", err, posts.Load(), refresh.Load())
	}
	if err := send(); err != nil || posts.Load() != 2 || refresh.Load() != 1 {
		t.Fatalf("next call: %v, posts=%d, refreshes=%d", err, posts.Load(), refresh.Load())
	}
}

func TestOAuthCallbackIssuer(t *testing.T) {
	const issuer = "https://auth.example.test/tenant"
	for _, tc := range []struct {
		name     string
		required bool
		iss      []string
		accept   bool
	}{
		{"wrong issuer", false, []string{"https://other.example.test"}, false},
		{"different spelling", true, []string{issuer + "/"}, false},
		{"duplicate", true, []string{issuer, issuer}, false},
		{"missing required", true, nil, false},
		{"missing optional", false, nil, true},
		{"correct required", true, []string{issuer}, true},
		{"correct optional", false, []string{issuer}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testCtx(t)
			cfg := &oauth2.Config{ClientID: "demo", Endpoint: oauth2.Endpoint{AuthURL: issuer + "/authorize"}}
			code, err := authorizationCode(ctx, cfg, oauthDiscovery{Issuer: issuer, RequireISS: tc.required}, "https://example.test/mcp", oauth2.GenerateVerifier(), func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil {
					return err
				}
				q := u.Query()
				params := url.Values{"state": {q.Get("state")}, "code": {"approved"}, "iss": tc.iss}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.Get("redirect_uri")+"?"+params.Encode(), nil)
				if err != nil {
					return err
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return err
				}
				return resp.Body.Close()
			})
			if tc.accept && (err != nil || code != "approved") || !tc.accept && (err == nil || code != "" || !strings.Contains(err.Error(), "issuer")) {
				t.Fatalf("callback accepted=%t error=%v", code != "", err)
			}
		})
	}
}

func TestOAuthScopeChallenge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="files:write", resource_metadata="https://example.test/metadata"`)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	cfg, srv := oauthFixture(t, server.URL)
	a := storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "old", RefreshToken: "renew"})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.RoundTrip(req)
	if !errors.Is(err, errOAuthRequest) || !strings.Contains(err.Error(), "coddy mcp oauth") {
		t.Fatalf("missing consent prompt: %v", err)
	}
	cred, err := a.load()
	if err != nil || cred.Pending.Metadata != "https://example.test/metadata" || !cred.Pending.InsufficientScope {
		t.Fatalf("expected challenge for the next CLI login: %v", err)
	}
	if scopes := authorizationScopes(oauthDiscovery{Challenge: cred.Pending}, "", cred.Scope); strings.Join(scopes, " ") != "files:read files:write" {
		t.Errorf("unexpected consent scopes: %v", scopes)
	}
}

func TestOAuthIssuerBinding(t *testing.T) {
	const first = "https://auth.example.test/first"
	const second = "https://auth.example.test/second"
	cfg, srv := oauthFixture(t, "https://example.test/mcp")
	srv.oauthHome = cfg.Paths.Home
	create := func() *oauthClient {
		t.Helper()
		a, err := newOAuthClient(srv, "")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a, concurrent := create(), create()
	if err := a.bindIssuer(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if err := concurrent.bindIssuer(t.Context(), second); err == nil {
		t.Fatal("replaced a concurrent registration")
	}
	if err := a.save(oauthCredential{Issuer: first, TokenURL: first + "/token", Token: oauth2.Token{AccessToken: "first"}}); err != nil {
		t.Fatal(err)
	}
	reopened := create()
	if got, err := reopened.accessToken(t.Context()); err != nil || got != "first" || reopened.issuer != first {
		t.Fatalf("lost first registration: %v", err)
	}
	srv.Config.OAuth.Scope = "files:write"
	otherScope := create()
	if otherScope.issuer != first || otherScope.path == a.path {
		t.Fatal("scope edits must retain registration but not the token")
	}
	srv.Config.OAuth.Scope = ""
	approved := Fingerprint(srv.Config)
	srv.Config.OAuth.Issuer = second
	other := create()
	if Fingerprint(srv.Config) == approved || other.path == a.path || other.issuer != second {
		t.Fatal("issuer missing from trust or storage key")
	}
	if _, err := other.accessToken(t.Context()); err == nil {
		t.Fatal("reused a token from another issuer")
	}
	for _, invalid := range []string{"http://127.0.0.1:8000", "https://auth.example.test?tenant=1", "https://auth.example.test#x"} {
		srv.Config.OAuth.Issuer = invalid
		if _, err := newOAuthClient(srv, ""); err == nil {
			t.Errorf("accepted issuer %q", invalid)
		}
	}
}

func TestOAuthScopeSelection(t *testing.T) {
	for _, tc := range []struct{ challenge, configured, previous, want string }{
		{"read", "user", "", "read"},
		{"", "user", "", "user"},
		{"", "", "", "default"},
		{"read write", "user", "read other", "read other write"},
	} {
		discovery := oauthDiscovery{Challenge: oauthChallenge{Scope: tc.challenge}, ScopesSupported: []string{"default"}}
		if got := strings.Join(authorizationScopes(discovery, tc.configured, tc.previous), " "); got != tc.want {
			t.Errorf("got scopes %q, want %q", got, tc.want)
		}
	}
}

func TestOAuthLoopbackBypassesProxy(t *testing.T) {
	var forwarded atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		forwarded.Store(true)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer opaque" {
			t.Error("missing bearer")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	target := strings.Replace(server.URL, "127.0.0.1", "LOCALHOST", 1)
	cfg, srv := oauthFixture(t, target)
	a := storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "opaque"})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := a.RoundTrip(req)
	if err != nil {
		t.Fatalf("loopback request: %v, forwarded=%v", err, forwarded.Load())
	}
	_ = resp.Body.Close()
	if forwarded.Load() || resp.StatusCode != http.StatusNoContent {
		t.Fatal("loopback bearer sent to proxy")
	}
}

func TestOAuthCancelWhileLocked(t *testing.T) {
	if !platform.FileLockingAvailable {
		t.Skip("no advisory locks")
	}
	cfg, srv := oauthFixture(t, "https://example.test/mcp")
	a := storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "expired", Expiry: time.Now().Add(-time.Hour)})
	unlock, err := platform.LockFile(a.path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := a.accessToken(ctx); done <- err }()
	cancel()
	select {
	case err := <-done:
		unlock()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		unlock()
		t.Fatalf("cancelled request waited for the credential lock, then returned %v", <-done)
	}
}
