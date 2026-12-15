package mcp

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cucumber/godog"
	"golang.org/x/oauth2"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func oauthTestRoots(server *httptest.Server) *x509.CertPool {
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	return roots
}

func oauthFixture(t *testing.T, target string) (*config.Config, ManagedServer) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	data := fmt.Sprintf(`{"mcpServers":{"my-mcp":{"type":"remote","url":%q,"oauth":{"clientId":"my-mcp"}}}}`, target)
	if err := os.WriteFile(config.GlobalMCPJSONPath(cfg.Paths.Home), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	servers, err := ListManagedServers(cfg, t.TempDir())
	if err != nil || len(servers) != 1 {
		t.Fatalf("load MCP: %v, %v", servers, err)
	}
	return cfg, servers[0]
}

func TestMCPRequiresOAuthBeforeDial(t *testing.T) {
	var contacted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contacted.Store(true)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	cfg, srv := oauthFixture(t, server.URL)
	_, err := NewTrustGate(cfg).Probe(testCtx(t), srv, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "coddy mcp oauth my-mcp") || contacted.Load() {
		t.Fatalf("before login: %v, contacted=%v", err, contacted.Load())
	}
}

func TestMCPOAuthFeature(t *testing.T) {
	ctx := testCtx(t)
	var cfg *config.Config
	var srv ManagedServer
	var challenge atomic.Value
	handler := &fakeStreamableHandler{}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	resource := server.URL + "/mcp"
	as := http.NewServeMux()
	provider := httptest.NewTLSServer(as)
	defer provider.Close()
	mux.HandleFunc("/protected", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q],"scopes_supported":["fallback"]}`, resource, provider.URL); err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	})
	as.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"code_challenge_methods_supported":["S256"],"authorization_response_iss_parameter_supported":true}`, provider.URL, provider.URL+"/authorize", provider.URL+"/token"); err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	})
	as.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.PostFormValue("client_id") != "my-mcp" || r.PostFormValue("resource") != resource || r.Header.Get("Authorization") != "" {
			http.Error(w, "wrong client or resource", http.StatusBadRequest)
			return
		}
		if r.PostFormValue("grant_type") != "authorization_code" || r.PostFormValue("code") != "approved" || oauth2.S256ChallengeFromVerifier(r.PostFormValue("code_verifier")) != challenge.Load() {
			http.Error(w, "invalid grant or PKCE", http.StatusBadRequest)
			return
		}
		if _, err := fmt.Fprint(w, `{"access_token":"current","refresh_token":"renew","token_type":"Bearer","expires_in":3600}`); err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer current" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+server.URL+`/protected", scope="files:read"`)
			http.Error(w, "missing bearer", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	})
	browser := func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Get("scope") != "files:read" || u.Path != "/authorize" || q.Get("response_type") != "code" || q.Get("client_id") != "my-mcp" || q.Get("resource") != resource || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" {
			return fmt.Errorf("invalid authorization request")
		}
		challenge.Store(q.Get("code_challenge"))
		if !strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") {
			return fmt.Errorf("expected loopback redirect")
		}
		if err := sendCallback(ctx, q.Get("redirect_uri"), "wrong", http.StatusBadRequest, provider.URL); err != nil {
			return err
		}
		return sendCallback(ctx, q.Get("redirect_uri"), q.Get("state"), http.StatusOK, provider.URL)
	}
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a remote MCP server with a registered OAuth client in mcp.json$`, func() { cfg, srv = oauthFixture(t, resource) })
		sc.Step(`^I authorize the challenged scope in my browser with PKCE and a verified issuer$`, func() error {
			srv.oauthHome = cfg.Paths.Home
			a, err := newOAuthClient(srv, "")
			if err != nil {
				return err
			}
			a.roots = oauthTestRoots(provider)
			return a.signIn(ctx, browser)
		})
		sc.Step(`^a new MCP pool can call its protected tool without another sign-in$`, func() error {
			pool := NewPool(nil)
			defer pool.Close()
			pool.Keep(GlobalServers(cfg, nil))
			c, err := NewTrustGate(cfg).Acquire(ctx, pool, srv, "")
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			got, err := c.CallTool(ctx, "remote_echo", `{"text":"hello"}`)
			if err != nil {
				return err
			}
			if got != "remote:hello" {
				return fmt.Errorf("got %q from protected tool", got)
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"../../features/mcp_oauth.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("MCP OAuth feature failed")
	}
}

func sendCallback(ctx context.Context, redirect, state string, want int, issuer string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, redirect+"?code=approved&state="+url.QueryEscape(state)+"&iss="+url.QueryEscape(issuer), nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != want {
		return fmt.Errorf("callback: HTTP %d, want %d", resp.StatusCode, want)
	}
	return nil
}
