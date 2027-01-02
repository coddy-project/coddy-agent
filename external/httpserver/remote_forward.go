//go:build http

package httpserver

import (
	"context"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

const remoteForwardPattern = "/coddy/remotes/{id}/{path...}"

type authenticatedHostKey struct{}

// AuthenticatedHostRequest marks a request after the embedding app has verified
// its native session. Startup context and client-supplied headers do not qualify.
func AuthenticatedHostRequest(r *http.Request, host *credentials.Host) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), authenticatedHostKey{}, host))
}

var managedRemoteHTTPClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		ResponseHeaderTimeout: 30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *Server) managedRemoteCaller(r *http.Request, store *credentials.Host) bool {
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	ip := net.ParseIP(peer)
	return store != nil && host != "" && isLoopbackHost(host) && arrivedOnLoopback(r) && ip != nil && ip.IsLoopback() &&
		(r.Context().Value(authenticatedHostKey{}) == store || s.trustedNoAuth(r) || acceptBearer(s.authPolicyNow().tokens, bearerToken(r))) &&
		managedSameOrigin(r)
}

func (s *Server) handleRemoteForward(w http.ResponseWriter, r *http.Request) {
	cfg := s.activeCfg()
	if cfg == nil || cfg.Paths.Credentials == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	if !s.managedRemoteCaller(r, cfg.Paths.Credentials) || !singleHeader(r.Header, "X-Coddy-Remote", "1") {
		http.Error(w, "remote forwarding forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		http.Error(w, "unsupported remote method", http.StatusMethodNotAllowed)
		return
	}
	suffix := "/" + r.PathValue("path")
	if r.URL.RawPath != "" || !cleanRemotePath(suffix) || !remoteAPIPath(r.Method, suffix) || r.Header.Get("Upgrade") != "" {
		http.NotFound(w, r)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || query.Has("access_token") {
		http.Error(w, "invalid remote query", http.StatusBadRequest)
		return
	}
	route := "/coddy/remotes/" + r.PathValue("id")
	for _, rem := range cfg.HTTPServer.Remotes {
		if rem.TokenRef == "" || rem.TokenRoute() != route {
			continue
		}
		target, err := rem.ManagedURL()
		if err != nil {
			break
		}
		target.Path = strings.TrimRight(target.Path, "/") + suffix
		target.RawQuery = r.URL.RawQuery
		token, err := rem.EffectiveToken()
		if err != nil || strings.TrimSpace(token) == "" {
			http.Error(w, "remote credential unavailable", http.StatusBadGateway)
			return
		}
		forwardManagedRemote(r.Context(), w, r, target, token)
		return
	}
	http.NotFound(w, r)
}

func singleHeader(h http.Header, name, want string) bool {
	values := h.Values(name)
	return len(values) == 1 && values[0] == want
}

func managedSameOrigin(r *http.Request) bool {
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	if len(r.Header.Values("Origin")) > 0 {
		return singleHeader(r.Header, "Origin", scheme+r.Host)
	}
	// Same-origin Fetch GET and HEAD typically have no Origin header.
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && singleHeader(r.Header, "Sec-Fetch-Site", "same-origin")
}

func cleanRemotePath(p string) bool {
	return path.Clean(p) == p && !strings.ContainsAny(p, "\\%\x00\r\n")
}

func remoteAPIPath(method, p string) bool {
	for strings.HasPrefix(p, swarm.MountPath) {
		node, tail, _ := strings.Cut(strings.TrimPrefix(p, swarm.MountPath), "/")
		if node == "" || tail == "" {
			return false
		}
		p = "/" + tail
	}
	switch p {
	case "/health", "/healthz", "/swarm/info", "/swarm/nodes", "/swarm/topology":
		return method == http.MethodGet || method == http.MethodHead
	}
	if strings.HasPrefix(p, "/v1/") {
		return true
	}
	if !strings.HasPrefix(p, "/coddy/") || isProjectCopyPath(p) {
		return false
	}
	for _, prefix := range []string{"/coddy/remotes", "/coddy/auth", "/coddy/config", "/coddy/canvas"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return false
		}
	}
	return true
}

func forwardManagedRemote(ctx context.Context, w http.ResponseWriter, r *http.Request, target *url.URL, token string) {
	req, err := http.NewRequestWithContext(ctx, r.Method, target.String(), r.Body)
	if err != nil {
		http.Error(w, "invalid remote request", http.StatusBadRequest)
		return
	}
	req.ContentLength = r.ContentLength
	for _, value := range r.Header.Values("Content-Type") {
		req.Header.Add("Content-Type", value)
	}
	for _, name := range []string{"Accept", "Range", "Last-Event-ID", "X-Coddy-Session-ID"} {
		if value := r.Header.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := managedRemoteHTTPClient.Do(req) //nolint:gosec // G704: ManagedURL fixes the scheme and host from the configured row; only a clean API path and query come from the caller. Redirects are disabled.
	if err != nil {
		http.Error(w, "remote request failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		http.Error(w, "remote redirects are not forwarded", http.StatusBadGateway)
		return
	}
	mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	switch mt {
	case "application/json", "application/problem+json", "application/zip", "text/event-stream", "text/plain",
		"image/png", "image/jpeg", "image/gif", "image/webp", "audio/mpeg", "audio/wav", "video/mp4":
		w.Header().Set("Content-Type", mt)
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
	}
	if _, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(strings.ReplaceAll(params["filename"], "\\", "/"))}))
	}
	for _, name := range []string{"Accept-Ranges", "Content-Range", "X-Coddy-Session-ID"} {
		if value := res.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	var dst io.Writer = w
	if mt == "text/event-stream" {
		ctrl := http.NewResponseController(w)
		if err := ctrl.Flush(); err != nil {
			panic(http.ErrAbortHandler)
		}
		dst = remoteFlushWriter{w, ctrl}
	}
	// The status has already been sent. Closing the connection distinguishes
	// a truncated upstream body from a successful end of the stream.
	if _, err := io.Copy(dst, res.Body); err != nil {
		panic(http.ErrAbortHandler)
	}
}

type remoteFlushWriter struct {
	io.Writer
	ctrl *http.ResponseController
}

func (w remoteFlushWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil {
		err = w.ctrl.Flush()
	}
	return n, err
}

func managedRemoteOpenAPIPath() map[string]interface{} {
	params := []map[string]interface{}{
		{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string", "pattern": "^[0-9a-f]{64}$"}},
		{"name": "path", "in": "path", "required": true, "description": "Coddy API path, optionally under a swarm node mount", "schema": map[string]string{"type": "string"}},
		{"name": "X-Coddy-Remote", "in": "header", "required": true, "schema": map[string]interface{}{"type": "string", "enum": []string{"1"}}},
	}
	item := map[string]interface{}{}
	for _, method := range []string{"get", "head", "post", "put", "patch", "delete"} {
		item[method] = map[string]interface{}{
			"parameters":  params,
			"summary":     "Forward a Coddy API request to a configured managed remote",
			"description": "Only available to a trusted caller on an embedding host using managed credentials. Requests must come from the loopback origin. The host supplies the saved remote bearer token; redirects and remote cookies are not forwarded.",
			"responses": map[string]interface{}{
				"default": map[string]string{"description": "Remote API status and streamed body"},
				"403":     map[string]string{"description": "Untrusted request or origin"},
				"404":     map[string]string{"description": "Forwarding unavailable, unknown configured remote, or unsupported path"},
				"502":     map[string]string{"description": "Remote credential, connection, or response unavailable"},
			},
		}
	}
	return item
}
