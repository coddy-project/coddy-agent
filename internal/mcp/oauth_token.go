package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
	"golang.org/x/oauth2"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// Pin refresh to the token endpoint used during interactive sign-in. A
// subsequent change to metadata must not redirect a stored refresh token.
type oauthCredential struct {
	Issuer   string         `json:"issuer"`
	Scope    string         `json:"scope,omitempty"`
	Metadata string         `json:"metadata,omitempty"`
	Pending  oauthChallenge `json:"pending,omitzero"`
	TokenURL string         `json:"token_url"`
	Token    oauth2.Token   `json:"token"`
}

func (a *oauthClient) save(cred oauthCredential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	// On Windows a concurrent reader can briefly block replacement. Retry
	// the rename, not the request that spent the single-use refresh token.
	report, err := platform.WritePrivateFileReplacing(a.path, data)
	if err != nil {
		return err
	}
	if report.DirSyncErr != nil {
		return fmt.Errorf("MCP OAuth credential: %w: %v", platform.ErrWriteNotDurable, report.DirSyncErr)
	}
	return nil
}

func (a *oauthClient) loginRequired() error {
	return fmt.Errorf("mcp %s: sign in with coddy mcp oauth %s", a.name, a.name)
}

func (a *oauthClient) load() (oauthCredential, error) {
	cred, err := a.readCredential()
	if err == nil && cred.Token.AccessToken == "" {
		err = a.loginRequired()
	}
	return cred, err
}

func (a *oauthClient) readCredential() (oauthCredential, error) {
	var cred oauthCredential
	if a.path == "" {
		return cred, nil
	}
	data, err := os.ReadFile(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return cred, nil
	}
	if err != nil {
		return cred, err
	}
	if json.Unmarshal(data, &cred) != nil || cred.Issuer != a.issuer || validateOAuthServerURL(cred.TokenURL) != nil || cred.Token.AccessToken == "" {
		return oauthCredential{}, nil
	}
	return cred, nil
}

// oauth2.Token.Valid subtracts ten seconds, which can be the entire lifetime
// of a short-lived access token. A server may also reject it before expiry.
func (c oauthCredential) usable() bool {
	return c.Token.Expiry.IsZero() || time.Now().Before(c.Token.Expiry)
}

func (a *oauthClient) accessToken(ctx context.Context) (string, error) {
	cred, err := a.load()
	if err != nil {
		return "", err
	}
	if cred.usable() {
		return cred.Token.AccessToken, nil
	}
	return a.refresh(ctx, "")
}

func (a *oauthClient) refresh(ctx context.Context, rejected string) (string, error) {
	var cred oauthCredential
	// Refresh tokens may rotate. Re-read under the same cross-process lock
	// used by sign-in so concurrent callers spend a refresh token only once.
	err := updateStateFileContext(ctx, a.path, func() error {
		var err error
		cred, err = a.load()
		if err != nil || (cred.usable() && cred.Token.AccessToken != rejected) {
			return err
		}
		previous := cred
		refresh := cred.Token.RefreshToken
		if refresh == "" {
			return a.loginRequired()
		}
		cred, err = a.tokenRequest(ctx, cred.TokenURL, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
		if err != nil {
			return fmt.Errorf("%w (%w)", err, a.loginRequired())
		}
		cred.Pending, cred.Metadata = previous.Pending, previous.Metadata
		if cred.Scope == "" {
			cred.Scope = previous.Scope
		}
		if cred.Token.RefreshToken == "" {
			cred.Token.RefreshToken = refresh
		}
		return a.save(cred)
	})
	if err != nil {
		return "", err
	}
	return cred.Token.AccessToken, nil
}

func refuseOAuthRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// The resource indicator belongs on both grants. Do not report the response
// body: an authorization server may repeat a code or token in its error.
func (a *oauthClient) tokenRequest(ctx context.Context, endpoint string, form url.Values) (oauthCredential, error) {
	var cred oauthCredential
	form.Set("client_id", a.clientID)
	form.Set("resource", a.resource)
	source, err := parseOAuthURL(a.resource)
	if err != nil {
		return cred, err
	}
	if err := validateOAuthServerURL(endpoint); err != nil {
		return cred, err
	}
	hc := newOAuthDiscoveryClient(source, a.roots)
	defer hc.CloseIdleConnections()
	hc.Timeout = 15 * time.Second
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return cred, errors.New("invalid MCP OAuth token endpoint")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return cred, ctx.Err()
		}
		return cred, errors.New("MCP OAuth token request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return cred, fmt.Errorf("MCP OAuth token request: HTTP %d", resp.StatusCode)
	}
	var reply struct {
		Scope   string `json:"scope"`
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Type    string `json:"token_type"`
		Expires *int64 `json:"expires_in"`
		Error   string `json:"error"`
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, &reply) != nil || reply.Error != "" {
		return cred, errors.New("invalid MCP OAuth token response")
	}
	if reply.Access == "" || !httpguts.ValidHeaderFieldValue(reply.Access) || strings.ContainsAny(reply.Access, " \t") ||
		(reply.Type != "" && !strings.EqualFold(reply.Type, "Bearer")) {
		return cred, errors.New("invalid MCP OAuth bearer token")
	}
	cred.Issuer, cred.Scope, cred.TokenURL = a.issuer, reply.Scope, endpoint
	cred.Token = oauth2.Token{AccessToken: reply.Access, RefreshToken: reply.Refresh, TokenType: "Bearer"}
	if reply.Expires != nil {
		if *reply.Expires <= 0 || *reply.Expires > int64((1<<63-1)/time.Second) {
			return oauthCredential{}, errors.New("invalid MCP OAuth token lifetime")
		}
		cred.Token.Expiry = time.Now().Add(time.Duration(*reply.Expires) * time.Second)
	}
	return cred, nil
}
