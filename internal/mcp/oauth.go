package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// OAuth is the only interactive path. Session startup and probes only use
// credentials the operator has already granted to this declaration.
func (g *TrustGate) OAuth(ctx context.Context, srv ManagedServer, workspace string, show func(string) error) error {
	if err := g.Check(workspace, srv); err != nil {
		return err
	}
	srv.oauthHome = g.home
	auth, err := newOAuthClient(srv, workspace)
	if err != nil {
		return err
	}
	return auth.signIn(ctx, show)
}

func (a *oauthClient) signIn(ctx context.Context, show func(string) error) error {
	previous, err := a.readCredential()
	if err != nil {
		return err
	}
	server, err := a.discoverOAuth(ctx, previous.Pending)
	if err != nil {
		return err
	}
	if err := a.bindIssuer(ctx, server.Issuer); err != nil {
		return err
	}
	scopes := authorizationScopes(server, a.scope, previous.Scope)
	cfg := oauth2.Config{ClientID: a.clientID, Endpoint: server.Endpoint, Scopes: scopes}
	verifier := oauth2.GenerateVerifier()
	code, err := authorizationCode(ctx, &cfg, server, a.resource, verifier, show)
	if err != nil {
		return err
	}
	token, err := a.tokenRequest(ctx, server.TokenURL, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {cfg.RedirectURL}, "code_verifier": {verifier},
	})
	if err != nil {
		return err
	}
	token.Metadata = server.Challenge.Metadata
	if token.Scope == "" {
		token.Scope = strings.Join(scopes, " ")
	}
	return updateStateFileContext(ctx, a.path, func() error { return a.save(token) })
}

// A challenge describes the current operation, not a subset of scopes_supported.
func authorizationScopes(server oauthDiscovery, configured, previous string) []string {
	scope := server.Challenge.Scope
	if scope == "" {
		scope = configured
	}
	if scope == "" {
		scope = strings.Join(server.ScopesSupported, " ")
	}
	return mergeScopes(previous, scope)
}

func mergeScopes(sets ...string) []string {
	var scopes []string
	seen := make(map[string]bool)
	for _, set := range sets {
		for _, scope := range strings.Fields(set) {
			if !seen[scope] {
				scopes = append(scopes, scope)
				seen[scope] = true
			}
		}
	}
	return scopes
}

type oauthCallback struct {
	code string
	err  error
}

func authorizationCode(ctx context.Context, cfg *oauth2.Config, server oauthDiscovery, resource, verifier string, show func(string) error) (string, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("MCP OAuth callback: %w", err)
	}
	const path = "/oauth/callback"
	cfg.RedirectURL = "http://" + ln.Addr().String() + path
	state := rand.Text()
	result := make(chan oauthCallback, 1)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || r.Method != http.MethodGet || r.Host != ln.Addr().String() || r.URL.Path != path || len(q["state"]) != 1 || q.Get("state") != state {
			http.Error(w, "Invalid OAuth callback", http.StatusBadRequest)
			return
		}
		// RFC 9207: compare decoded identifiers exactly, including on errors.
		var callback oauthCallback
		switch {
		case (server.RequireISS || q.Has("iss")) && (len(q["iss"]) != 1 || q.Get("iss") != server.Issuer):
			callback.err = errors.New("MCP OAuth callback: missing or mismatched issuer")
		case q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "":
			callback.err = errors.New("MCP OAuth authorization denied or missing code")
		default:
			callback.code = q.Get("code")
		}
		select {
		case result <- callback:
			if callback.err != nil {
				http.Error(w, "OAuth authorization failed", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprintln(w, "Return to Coddy in your terminal to check the sign-in result.")
		default:
			http.Error(w, "Callback already received", http.StatusConflict)
		}
	})}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := srv.Shutdown(stop); err != nil {
			_ = srv.Close()
		}
	}()
	if err := show(cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("resource", resource))); err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case err := <-failed:
		return "", fmt.Errorf("MCP OAuth callback: %w", err)
	case callback := <-result:
		return callback.code, callback.err
	}
}

type oauthClient struct {
	name, clientID, resource, scope      string
	issuer, bindingPath, tokenBase, path string
	roots                                *x509.CertPool
	legacySSE                            bool
	transport                            http.RoundTripper
}

func validateOAuthConfig(c config.MCPServerConfig) error {
	typ := EffectiveTransport(c)
	if !SupportedTransport(typ) || typ == "stdio" || strings.TrimSpace(c.URL) == "" {
		return fmt.Errorf("mcp %s: OAuth requires a remote HTTP or SSE server", c.Name)
	}
	if c.OAuth == nil || strings.TrimSpace(c.OAuth.ClientID) == "" {
		return fmt.Errorf("mcp %s: configure oauth.clientId in mcp.json", c.Name)
	}
	if issuer := c.OAuth.Issuer; issuer != "" && (validateOAuthServerURL(issuer) != nil || strings.Contains(issuer, "?")) {
		return fmt.Errorf("mcp %s: oauth.issuer must be an HTTPS issuer without a query or fragment", c.Name)
	}
	for _, h := range c.Headers {
		if strings.EqualFold(strings.TrimSpace(h.Name), "Authorization") {
			return fmt.Errorf("mcp %s: cannot combine OAuth with an Authorization header", c.Name)
		}
	}
	return nil
}

func newOAuthClient(srv ManagedServer, workspace string) (*oauthClient, error) {
	c := srv.Config
	if err := validateOAuthConfig(c); err != nil {
		return nil, err
	}
	if srv.oauthHome == "" || (srv.Origin != OriginHome && srv.Origin != OriginProject) {
		return nil, errors.New("MCP OAuth requires a trusted mcp.json declaration")
	}
	resource := config.ExpandMCPValue(c.URL, workspace)
	source, err := parseOAuthURL(resource)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(srv.oauthHome, "mcp-oauth")
	a := &oauthClient{name: c.Name, clientID: c.OAuth.ClientID, resource: resource, scope: c.OAuth.Scope,
		tokenBase: filepath.Join(dir, PoolKey(srv, workspace)), legacySSE: EffectiveTransport(c) == "sse", transport: http.DefaultTransport}
	if oauthLoopbackHost(source.Hostname()) {
		// Environment proxy exclusions differ for localhost aliases. Never send
		// a loopback bearer to a proxy or allow a dial outside loopback.
		a.transport = newOAuthDiscoveryClient(source, nil).Transport
	}
	issuer := c.OAuth.Issuer
	if issuer == "" {
		// Changing the requested scopes must not forget a client's issuer.
		srv.Config.OAuth = &config.MCPOAuthConfig{ClientID: a.clientID}
		a.bindingPath = filepath.Join(dir, PoolKey(srv, workspace)+".issuer")
		var err error
		issuer, err = a.readIssuer()
		if err != nil {
			return nil, err
		}
	}
	if issuer != "" {
		a.setIssuer(issuer)
	}
	return a, nil
}

func (a *oauthClient) readIssuer() (string, error) {
	data, err := os.ReadFile(a.bindingPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	issuer := string(data)
	if validateOAuthServerURL(issuer) != nil || strings.Contains(issuer, "?") {
		return "", errors.New("MCP OAuth: invalid saved issuer; check oauth.issuer and client registration")
	}
	return issuer, nil
}

func (a *oauthClient) setIssuer(issuer string) {
	a.issuer = issuer
	a.path = fmt.Sprintf("%s-%x.json", a.tokenBase, sha256.Sum256([]byte(issuer)))
}

// Pin before showing the URL, not after sending a client ID to another issuer.
func (a *oauthClient) bindIssuer(ctx context.Context, issuer string) error {
	if a.issuer != "" {
		if a.issuer != issuer {
			return errors.New("MCP OAuth: issuer changed; check oauth.issuer and client registration")
		}
		return nil
	}
	err := updateStateFileContext(ctx, a.bindingPath, func() error {
		current, err := a.readIssuer()
		if err != nil {
			return err
		}
		if current != "" && current != issuer {
			return errors.New("MCP OAuth: issuer changed during sign-in; check client registration")
		}
		return writeStateFile(a.bindingPath, []byte(issuer))
	})
	if err == nil {
		a.setIssuer(issuer)
	}
	return err
}
