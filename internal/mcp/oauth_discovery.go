package mcp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/EvilFreelancer/coddy-agent/internal/netx"
)

const (
	oauthResourceMetadataPath = "/.well-known/oauth-protected-resource"
	oauthServerMetadataPath   = "/.well-known/oauth-authorization-server"
	oauthOIDCMetadataPath     = "/.well-known/openid-configuration"
	oauthMetadataLimit        = 256 << 10
)

var errOAuthMetadataMissing = errors.New("mcp oauth: metadata not found")

type oauthResourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

type oauthServerMetadata struct {
	Issuer           string   `json:"issuer"`
	Authorization    string   `json:"authorization_endpoint"`
	Token            string   `json:"token_endpoint"`
	ChallengeMethods []string `json:"code_challenge_methods_supported"`
	RequireISS       bool     `json:"authorization_response_iss_parameter_supported"`
}

type oauthChallenge struct {
	Metadata          string
	Scope             string
	InsufficientScope bool
}

type oauthDiscovery struct {
	oauth2.Endpoint
	Issuer          string
	RequireISS      bool
	ScopesSupported []string
	Challenge       oauthChallenge
}

func (a *oauthClient) discoverOAuth(ctx context.Context, hint oauthChallenge) (oauthDiscovery, error) {
	resource, expectedIssuer, roots := a.resource, a.issuer, a.roots
	resourceURL, err := parseOAuthURL(resource)
	if err != nil {
		return oauthDiscovery{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := newOAuthDiscoveryClient(resourceURL, roots)
	defer client.CloseIdleConnections()
	challenge := hint
	if hint.Metadata == "" {
		found, err := probeOAuthChallenge(ctx, client, resourceURL, a.legacySSE)
		if err != nil {
			return oauthDiscovery{}, err
		}
		challenge = found
		if hint.Scope != "" {
			challenge.Scope = hint.Scope
		}
		if hint.InsufficientScope {
			challenge.InsufficientScope = true
		}
	}
	metadata, source, err := discoverOAuthIssuer(ctx, client, resourceURL, resource, challenge.Metadata)
	if err != nil {
		return oauthDiscovery{}, err
	}
	if source != resourceURL {
		client = newOAuthDiscoveryClient(source, roots)
		defer client.CloseIdleConnections()
	}
	issuer := metadata.AuthorizationServers[0]
	if expectedIssuer != "" {
		if !slices.Contains(metadata.AuthorizationServers, expectedIssuer) {
			return oauthDiscovery{}, errors.New("mcp oauth: issuer changed; check oauth.issuer and client registration")
		}
		issuer = expectedIssuer
	}
	result, err := discoverOAuthEndpoints(ctx, client, issuer)
	if err != nil {
		return oauthDiscovery{}, err
	}
	result.ScopesSupported = metadata.ScopesSupported
	result.Challenge = challenge
	return result, nil
}

func validateOAuthServerURL(raw string) error {
	u, err := parseOAuthURL(raw)
	if err != nil || u.Scheme != "https" {
		return errors.New("mcp oauth: authorization server URL must use HTTPS")
	}
	return nil
}

func validateOAuthURL(raw string) error {
	_, err := parseOAuthURL(raw)
	return err
}

func parseOAuthURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") {
		return nil, errors.New("mcp oauth: expected an absolute URL without user info or fragment")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !oauthLoopbackHost(u.Hostname())) {
		return nil, errors.New("mcp oauth: URL must use HTTPS or loopback HTTP")
	}
	return u, nil
}

func oauthLoopbackHost(host string) bool {
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

func discoverOAuthIssuer(ctx context.Context, client *http.Client, resourceURL *url.URL, resource, location string) (oauthResourceMetadata, *url.URL, error) {
	origin := url.URL{Scheme: resourceURL.Scheme, Host: resourceURL.Host}
	source := resourceURL
	var metadata oauthResourceMetadata
	var err error
	if location != "" {
		source, err = parseOAuthURL(location)
		if err == nil {
			err = readOAuthMetadata(ctx, client, location, &metadata)
		}
	} else {
		path := strings.TrimSuffix(resourceURL.EscapedPath(), "/")
		wellKnown := origin.String() + oauthResourceMetadataPath
		err = errOAuthMetadataMissing
		if path != "" {
			err = readOAuthMetadata(ctx, client, wellKnown+path, &metadata)
		}
		if errors.Is(err, errOAuthMetadataMissing) {
			err = readOAuthMetadata(ctx, client, wellKnown, &metadata)
		}
	}
	if err != nil {
		return metadata, nil, fmt.Errorf("protected resource discovery: %w", err)
	}
	if metadata.Resource != resource {
		return metadata, nil, errors.New("mcp oauth: protected resource metadata does not match the resource URL")
	}
	if len(metadata.AuthorizationServers) == 0 {
		return metadata, nil, errors.New("mcp oauth: no authorization server advertised")
	}
	return metadata, source, nil
}

func discoverOAuthEndpoints(ctx context.Context, client *http.Client, issuer string) (oauthDiscovery, error) {
	u, err := parseOAuthURL(issuer)
	if err != nil || validateOAuthServerURL(issuer) != nil || u.RawQuery != "" || u.ForceQuery {
		return oauthDiscovery{}, errors.New("mcp oauth: invalid authorization server issuer URL")
	}
	origin := url.URL{Scheme: u.Scheme, Host: u.Host}
	base := origin.String()
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	var metadata oauthServerMetadata
	err = readOAuthMetadata(ctx, client, base+oauthServerMetadataPath+path, &metadata)
	if errors.Is(err, errOAuthMetadataMissing) {
		err = readOAuthMetadata(ctx, client, base+oauthOIDCMetadataPath+path, &metadata)
	}
	if path != "" && errors.Is(err, errOAuthMetadataMissing) {
		err = readOAuthMetadata(ctx, client, base+path+oauthOIDCMetadataPath, &metadata)
	}
	if err != nil {
		return oauthDiscovery{}, fmt.Errorf("authorization server discovery: %w", err)
	}
	if metadata.Issuer != issuer {
		return oauthDiscovery{}, errors.New("mcp oauth: authorization server metadata does not match the issuer URL")
	}
	if !slices.Contains(metadata.ChallengeMethods, "S256") {
		return oauthDiscovery{}, errors.New("mcp oauth: authorization server does not support PKCE S256")
	}
	for _, endpoint := range []string{metadata.Authorization, metadata.Token} {
		target, err := parseOAuthURL(endpoint)
		if err != nil || validateOAuthServerURL(endpoint) != nil {
			return oauthDiscovery{}, errors.New("mcp oauth: invalid authorization or token endpoint URL")
		}
		if _, err := oauthDiscoveryAddresses(ctx, u, target.Hostname(), oauthURLPort(target)); err != nil {
			return oauthDiscovery{}, errors.New("mcp oauth: authorization or token endpoint address is not allowed or could not be resolved")
		}
	}
	return oauthDiscovery{Endpoint: oauth2.Endpoint{AuthURL: metadata.Authorization, TokenURL: metadata.Token, AuthStyle: oauth2.AuthStyleInParams}, Issuer: issuer, RequireISS: metadata.RequireISS}, nil
}

func newOAuthDiscoveryClient(resource *url.URL, roots *x509.CertPool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Client{
		CheckRedirect: refuseOAuthRedirect,
		Transport: &http.Transport{
			ForceAttemptHTTP2:      true,
			IdleConnTimeout:        60 * time.Second,
			TLSClientConfig:        &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			MaxResponseHeaderBytes: 64 << 10,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				addrs, err := oauthDiscoveryAddresses(ctx, resource, host, port)
				if err != nil {
					return nil, err
				}
				return netx.PinnedDialer(addrs, dialer.DialContext)(ctx, network, address)
			},
		},
	}
}

func oauthURLPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "http" {
		return "80"
	}
	return "443"
}

func oauthDiscoveryAddresses(ctx context.Context, source *url.URL, host, port string) ([]netip.Addr, error) {
	loopback := oauthLoopbackHost(host)
	policy := netx.EgressPolicy{AllowLoopback: loopback && oauthLoopbackHost(source.Hostname())}
	// An explicitly configured private IP can serve its own metadata, but it
	// cannot delegate to other private machines or another port on this one.
	ip, err := netip.ParseAddr(host)
	policy.AllowPrivate = err == nil && ip.Zone() == "" && host == source.Hostname() && port == oauthURLPort(source)
	addrs, err := policy.Resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, addr := range addrs {
		if loopback != addr.Unmap().IsLoopback() || (!loopback && !addr.Unmap().IsGlobalUnicast()) || addr.Zone() != "" {
			return nil, errors.New("mcp oauth: refused discovery address")
		}
	}
	return addrs, nil
}

func readOAuthMetadata(ctx context.Context, client *http.Client, location string, dst any) error {
	resp, err := getOAuthDiscovery(ctx, client, location, "application/json")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusGone, http.StatusMethodNotAllowed:
		return errOAuthMetadataMissing
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, oauthMetadataLimit+1))
		if err != nil {
			return errors.New("mcp oauth: could not read metadata response")
		}
		if len(body) > oauthMetadataLimit {
			return errors.New("mcp oauth: metadata response is too large")
		}
		if json.Unmarshal(body, dst) != nil {
			return errors.New("mcp oauth: invalid metadata JSON")
		}
		return nil
	default:
		return fmt.Errorf("mcp oauth: metadata request returned HTTP %d", resp.StatusCode)
	}
}

// Probe with the same safe, read-only method as the authenticated client.
// A legacy server may only challenge initialize or the opening SSE GET.
func probeOAuthChallenge(ctx context.Context, client *http.Client, resource *url.URL, legacySSE bool) (oauthChallenge, error) {
	if !legacySSE {
		for _, method := range []string{methodDiscover, "initialize"} {
			params := initializeParams(latestHandshakeVersion)
			if method == methodDiscover {
				params = map[string]any{"_meta": requestMeta()}
			}
			body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
			if err != nil {
				return oauthChallenge{}, err
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, resource.String(), bytes.NewReader(body))
			if err != nil {
				return oauthChallenge{}, errors.New("mcp oauth: could not build challenge request")
			}
			if method == methodDiscover {
				req.Header = modernHeaders(method)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			resp, err := doOAuthDiscovery(client, req)
			if err != nil {
				return oauthChallenge{}, err
			}
			if method == methodDiscover && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound) {
				_, readErr := readProtocolError(resp)
				_ = resp.Body.Close()
				if readErr != nil {
					var rpc *rpcError
					if !errors.As(readErr, &rpc) || rpc.Code != -32601 || rpc.modern() {
						return oauthChallenge{}, readErr
					}
				}
				continue
			}
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotFound {
				break
			}
			return challengeFromResponse(resp)
		}
	}
	resp, err := getOAuthDiscovery(ctx, client, resource.String(), "text/event-stream")
	if err != nil {
		return oauthChallenge{}, err
	}
	_ = resp.Body.Close()
	return challengeFromResponse(resp)
}

func challengeFromResponse(resp *http.Response) (oauthChallenge, error) {
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return oauthChallenge{}, errors.New("mcp oauth: resource redirected during challenge discovery")
	}
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return oauthChallenge{}, nil
	}
	return parseOAuthChallenge(resp.Header.Values("WWW-Authenticate"))
}

func getOAuthDiscovery(ctx context.Context, client *http.Client, location, accept string) (*http.Response, error) {
	if err := validateOAuthURL(location); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, errors.New("mcp oauth: could not build discovery request")
	}
	req.Header.Set("Accept", accept)
	return doOAuthDiscovery(client, req)
}

func doOAuthDiscovery(client *http.Client, req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// The transport error may contain a URL with query data.
		return nil, errors.New("mcp oauth: discovery request failed")
	}
	return resp, nil
}

func parseOAuthChallenge(headers []string) (oauthChallenge, error) {
	var result oauthChallenge
	seen := map[string]string{}
	for _, header := range headers {
		bearer := false
		for _, part := range splitOAuthChallenges(header) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			i := strings.IndexAny(part, " \t=")
			if i == -1 {
				bearer = strings.EqualFold(part, "Bearer")
				continue
			}
			if !strings.HasPrefix(strings.TrimSpace(part[i:]), "=") {
				bearer = strings.EqualFold(part[:i], "Bearer")
				part = strings.TrimSpace(part[i:])
			}
			if !bearer {
				continue
			}
			name, value, ok := strings.Cut(part, "=")
			if !ok {
				return oauthChallenge{}, errors.New("mcp oauth: invalid bearer challenge")
			}
			name = strings.ToLower(strings.TrimSpace(name))
			value, ok = oauthChallengeValue(strings.TrimSpace(value))
			if !ok || name == "" || (value == "" && (name == "scope" || name == "resource_metadata" || name == "error")) {
				return oauthChallenge{}, errors.New("mcp oauth: invalid bearer challenge")
			}
			if previous, exists := seen[name]; exists && previous != value {
				return oauthChallenge{}, errors.New("mcp oauth: conflicting bearer challenge")
			}
			seen[name] = value
		}
	}
	result.Metadata = seen["resource_metadata"]
	result.Scope = seen["scope"]
	result.InsufficientScope = seen["error"] == "insufficient_scope"
	return result, nil
}

func splitOAuthChallenges(header string) []string {
	var parts []string
	start := 0
	quoted, escaped := false, false
	for i, c := range header {
		switch {
		case escaped:
			escaped = false
		case quoted && c == '\\':
			escaped = true
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			parts = append(parts, header[start:i])
			start = i + 1
		}
	}
	return append(parts, header[start:])
}

func oauthChallengeValue(value string) (string, bool) {
	if !strings.HasPrefix(value, `"`) {
		return value, !strings.ContainsAny(value, " \t\"\\")
	}
	var result strings.Builder
	for i := 1; i < len(value); i++ {
		switch value[i] {
		case '"':
			return result.String(), i == len(value)-1
		case '\\':
			i++
			if i == len(value) {
				return "", false
			}
		}
		result.WriteByte(value[i])
	}
	return "", false
}
