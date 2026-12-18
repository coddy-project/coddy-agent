package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

func connectManaged(ctx context.Context, srv ManagedServer, workspace string, log *slog.Logger) (*Client, error) {
	c := srv.Config
	if c.OAuth == nil {
		return poolConnect(ctx, c, workspace, log)
	}
	auth, err := newOAuthClient(srv, workspace)
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Transport: auth, CheckRedirect: refuseOAuthRedirect}
	headers := expandHeaders(c, workspace)
	if EffectiveTransport(c) == "sse" {
		return newSSEClient(ctx, c.Name, auth.resource, headers, log, hc)
	}
	return newHTTPClient(ctx, c.Name, auth.resource, headers, log, hc)
}

// Authorization failures are not a reason to try a legacy handshake.
var errOAuthRequest = errors.New("MCP OAuth")

// RoundTrip checks the destination even for an endpoint announced by a
// legacy SSE server. Read the token per request so a long-lived session
// also picks up a refresh or a new sign-in from another process.
func (a *oauthClient) RoundTrip(req *http.Request) (*http.Response, error) {
	source, err := parseOAuthURL(a.resource)
	if err != nil || req.URL.User != nil || req.URL.Scheme != source.Scheme || !strings.EqualFold(req.URL.Host, source.Host) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, fmt.Errorf("%w: refused a different server origin", errOAuthRequest)
	}
	token, err := a.accessToken(req.Context())
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, fmt.Errorf("%w: %w", errOAuthRequest, err)
	}
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+token)
	resp, err := a.transport.RoundTrip(clone)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer func(body io.ReadCloser) { _ = body.Close() }(resp.Body)
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
			if _, err := readProtocolError(resp); err != nil {
				return nil, fmt.Errorf("%w: %w", errOAuthRequest, err)
			}
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			challenge, err := parseOAuthChallenge(resp.Header.Values("WWW-Authenticate"))
			if err != nil {
				return nil, fmt.Errorf("%w: %w", errOAuthRequest, err)
			}
			if challenge != (oauthChallenge{}) {
				if err := a.recordChallenge(req.Context(), token, challenge); err != nil {
					return nil, fmt.Errorf("%w: HTTP %d: %w", errOAuthRequest, resp.StatusCode, err)
				}
			}
			if resp.StatusCode == http.StatusForbidden {
				return nil, fmt.Errorf("%w: HTTP 403: access denied", errOAuthRequest)
			}
			// Do not replay a possibly side-effecting tool POST. Renew for the
			// next request, including tokens issued without an expiry time.
			if _, err := a.refresh(req.Context(), token); err != nil {
				return nil, fmt.Errorf("%w: HTTP 401: %w", errOAuthRequest, err)
			}
			return nil, fmt.Errorf("%w: HTTP 401: token refreshed; request not replayed", errOAuthRequest)
		}
		if resp.StatusCode < 400 {
			return nil, fmt.Errorf("%w: refused HTTP redirect", errOAuthRequest)
		}
		// The server might include the Authorization header in its error body.
		resp.Body = http.NoBody
		resp.ContentLength = 0
		resp.Header.Del("Content-Length")
	}
	return resp, nil
}

// Hand the operation-specific challenge to the next explicit CLI sign-in.
// A late response must not change a newer grant saved by another process.
func (a *oauthClient) recordChallenge(ctx context.Context, token string, challenge oauthChallenge) error {
	return updateStateFileContext(ctx, a.path, func() error {
		cred, err := a.load()
		if err != nil || cred.Token.AccessToken != token {
			return err
		}
		newMetadata := challenge.Metadata != "" && challenge.Metadata != cred.Metadata
		newScope := len(mergeScopes(cred.Scope, challenge.Scope)) > len(mergeScopes(cred.Scope))
		if !newMetadata && !newScope && !challenge.InsufficientScope {
			return nil
		}
		if challenge.Metadata == "" {
			challenge.Metadata = cred.Pending.Metadata
		}
		challenge.Scope = strings.Join(mergeScopes(cred.Pending.Scope, challenge.Scope), " ")
		cred.Pending = challenge
		if err := a.save(cred); err != nil {
			return err
		}
		return a.loginRequired()
	})
}
