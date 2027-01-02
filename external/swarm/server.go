//go:build swarm

package swarm

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/netx"
	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// Server is one relay: a registry, the routes that maintain it, and the mounts
// that proxy to what it holds.
type Server struct {
	cfg *config.Config
	log *slog.Logger
	mux *http.ServeMux

	registry *Registry
	// These callbacks are set before the relay starts accepting requests.
	localAgent        func() *LocalAgent
	liveConfig        func() *config.Config
	parentCredentials *ParentCredentials

	// uuid identifies this relay process. It is what a chain uses to notice it
	// has come back to itself, and what a ring is collapsed by during
	// discovery, so it must be per process rather than per name.
	uuid      string
	startedAt time.Time
	// hostName is the name this relay goes by when the configuration gives it
	// none (relayName).
	hostName string

	mu          sync.RWMutex
	extraTokens []string
}

// New builds a relay server from cfg.
func New(cfg *config.Config, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	uuid, err := randomSecret()
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:       cfg,
		log:       log,
		mux:       http.NewServeMux(),
		registry:  NewRegistry(time.Duration(cfg.Swarm.EffectiveLeaseTTLSeconds()) * time.Second),
		uuid:      uuid[:32],
		startedAt: time.Now(),
		hostName:  swarmdto.HostNodeName(),
	}
	// A name stays bound to its node across a restart of the relay.
	if home := strings.TrimSpace(cfg.Paths.Home); home != "" {
		if err := s.registry.SetBindingsFile(filepath.Join(home, "swarm-names.json")); err != nil {
			return nil, err
		}
	}
	s.routes()
	// An advertised address is somebody else's claim about where to dial, so
	// the relay decides what it is willing to act on. Loopback is allowed only
	// when the relay itself is bound to loopback, which is the development case.
	s.registry.SetEgressPolicy(netx.EgressPolicy{
		AllowLoopback: isLoopbackBind(cfg.Swarm.EffectiveHost()),
		// Deliberately not AllowPrivate: naming hosts relaxes the rules for
		// those hosts, not for every private address a node might claim.
		AllowHosts: cfg.Swarm.AllowPrivateUpstreams,
	})
	if err := s.seedUpstreams(); err != nil {
		return nil, err
	}
	return s, nil
}

// SetExtraAuthTokens layers credentials that came from a flag or the
// environment on top of the configured one, so a token need not be written into
// config.yaml to be used.
func (s *Server) SetExtraAuthTokens(tokens []string) {
	s.mu.Lock()
	s.extraTokens = append([]string(nil), tokens...)
	s.mu.Unlock()
}

// UUID reports this relay's process identity.
func (s *Server) UUID() string { return s.uuid }

// Registry exposes the live registry, for the CLI and for tests.
func (s *Server) Registry() *Registry { return s.registry }

func (s *Server) routes() {
	s.mux.HandleFunc("GET /swarm/info", s.handleInfo)
	s.mux.HandleFunc("GET /swarm/nodes", s.handleNodes)
	s.mux.HandleFunc("POST /swarm/register", s.handleRegister)
	s.mux.HandleFunc("DELETE /swarm/nodes/{node}", s.handleUnregister)
	s.registerSessionRoutes()
	s.mux.HandleFunc("GET /swarm/statistics", s.handleStatistics)
	s.registerTunnelRoutes()
	s.registerPeerRoutes()
	s.registerTopologyRoutes()
	s.registerMountRoutes()
	mountSPARoot(s)
}

// writeSPANotice answers the root with a plain-text explanation instead of the
// SPA. Shared by both build variants of mountSPARoot.
func writeSPANotice(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(msg))
}

// Close releases what outlives the relay's HTTP server: the tunnels its nodes
// opened. A node sees its connection close and dials again, so a relay rebuilt
// on new settings (issue #401) or restarted is joined again within seconds.
func (s *Server) Close() {
	s.registry.CloseTransports()
}

// Handler returns the relay's HTTP handler with CORS and the auth gate applied.
func (s *Server) Handler() http.Handler {
	return s.relayHandler(true)
}

// DispatchHandler returns the in-process relay router without relay client
// authentication. Only trusted tools may call it; the local host API still
// requires both bearers or a signed file capability on an exact file route.
func (s *Server) DispatchHandler() http.Handler {
	return s.relayHandler(false)
}

func (s *Server) relayHandler(requireClientToken bool) http.Handler {
	next := s.authGate(s.mux, requireClientToken)
	return s.corsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(mountedRelayHeader) != "" && relaySettingsWrite(r.Method, r.URL.EscapedPath()) {
			writeError(w, http.StatusForbidden, relaySettingsWriteMessage)
			return
		}
		if s.localAgent == nil || !isLocalAgentPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		agent := s.localAgent()
		if agent == nil {
			next.ServeHTTP(w, r)
			return
		}
		if agent.SignedFile != nil && r.Header.Get(mountedRelayHeader) == "" && cleanLocalAgentPath(r) {
			if serveFile, canvas := agent.SignedFile(r); serveFile != nil {
				if canvas {
					w.Header().Set("Access-Control-Allow-Origin", "*")
				}
				serveFile(w)
				return
			}
		}
		// Full host settings and scoped relay settings share these URLs; neither
		// representation should be reused under different credentials.
		if isRelaySettingsPath(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Add("Vary", "Authorization")
		}
		if s.permitsLocalAgent(r, agent) {
			agent.Handler.ServeHTTP(w, r)
			return
		}
		if !isRelaySettingsPath(r.URL.Path) {
			writeUnauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// seedUpstreams registers the nodes an operator configured by hand. They are
// leases like any other except that nothing refreshes them, so they are given
// an endless one: the operator asserted they exist.
func (s *Server) seedUpstreams() error {
	for _, up := range s.cfg.Swarm.Upstreams {
		kind := up.Kind
		if kind == "" {
			kind = swarmdto.KindAgent
		}
		uuid, err := randomSecret()
		if err != nil {
			return err
		}
		req := swarmdto.RegisterRequest{
			Name:         up.Name,
			Kind:         kind,
			Transport:    swarmdto.TransportDirect,
			AdvertiseURL: up.URL,
			InstanceUUID: "static-" + uuid[:16],
			Token:        up.Token,
			Version:      "configured",
		}
		if _, err := s.registry.registerWithDial(req, netx.Options{
			Proxy:              up.Dial.Proxy,
			CAFile:             up.Dial.CAFile,
			InsecureSkipVerify: up.Dial.InsecureSkipVerify,
		}, true); err != nil {
			return fmt.Errorf("swarm.upstreams %q: %w", up.Name, err)
		}
	}
	return nil
}

// ---- handlers ----

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "Authorization, Origin")
	writeJSON(w, http.StatusOK, swarmdto.Info{
		Swarm:     true,
		Agent:     s.localAgent != nil && s.permitsLocalAgent(r, s.localAgent()),
		Name:      s.relayName(),
		UUID:      s.uuid,
		Version:   version.Get(),
		NodeCount: s.registry.Len(),
		StartedAt: s.startedAt.UTC().Format(time.RFC3339),
		// A relay that just came up has an empty registry because nothing has
		// checked in yet, which is a different situation from a relay nobody
		// ever joined. Saying so lets a client wait instead of concluding the
		// swarm is empty.
		RegistryWarming: s.registry.Len() == 0 && time.Since(s.startedAt) < s.registry.ttl,
	})
}

func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"object": "swarm.node_list",
		"nodes":  s.registry.List(),
	})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Swarm.RegistrationOpen() {
		writeError(w, http.StatusForbidden, "registration is closed: set swarm.pairing_tokens")
		return
	}
	if !s.cfg.Swarm.AcceptsPairingToken(bearerOf(r)) {
		writeError(w, http.StatusUnauthorized, "pairing token rejected")
		return
	}
	var req swarmdto.RegisterRequest
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.registry.Register(req)
	switch {
	case err == ErrNameTaken:
		// The name is live and the caller did not prove it owns it. A pairing
		// token authorises joining, never impersonating.
		writeError(w, http.StatusConflict, fmt.Sprintf("node name %q is held by a live lease", req.Name))
		return
	case err == ErrNameBound:
		writeError(w, http.StatusConflict, fmt.Sprintf("node name %q is bound to another lease secret; its node takes it back with that secret, and DELETE /swarm/nodes/{node} frees it", req.Name))
		return
	case errors.Is(err, ErrBindingsPersistence):
		s.log.Error("swarm: failed to save name bindings", "error", err)
		writeError(w, http.StatusInternalServerError, "name bindings could not be saved")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.log.Info("swarm node registered",
		"node", res.NodeID, "kind", req.Kind, "transport", req.Transport,
		"generation", res.Generation, "instance", req.InstanceUUID)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUnregister(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("node")
	if err := swarmdto.ValidateNodeName(name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	deleted, err := s.registry.Delete(name)
	if err != nil {
		s.log.Error("swarm: failed to save name bindings", "error", err)
		writeError(w, http.StatusInternalServerError, "name bindings could not be saved")
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown node %q", name))
		return
	}
	s.log.Info("swarm node removed", "node", name)
	w.WriteHeader(http.StatusNoContent)
}

// ---- auth ----

// publicPatterns are reachable without a client credential. Only the discovery
// probe qualifies: a client has to be able to tell a relay from a plain agent
// before it holds anything, and the answer names the swarm without listing what
// is in it.
// The SPA shell and its static assets match the "/" catch-all; they are public
// for the same reason a login page is: a browser holds no credential until the
// page it is loading has asked for one.
func isPublicSwarmPattern(pattern string) bool {
	return pattern == "GET /swarm/info" || pattern == "/"
}

// authGate requires the client credential on everything but discovery.
//
// Registration is exempt from the *client* token because it carries its own
// pairing credential; the two are separate trust domains and conflating them
// would mean every node had to hold the fleet-wide client token.
func (s *Server) authGate(next http.Handler, requireClientToken bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := s.mux.Handler(r)
		// Registration, tunnel establishment and peer traffic carry their own credentials -
		// a pairing token and a lease secret - and belong to a different trust
		// domain than the client token. Requiring both would mean every node
		// had to hold the fleet-wide client credential as well.
		if isPublicSwarmPattern(pattern) || pattern == "POST /swarm/register" || pattern == "POST "+swarmdto.TunnelPath || isPeerPattern(pattern) {
			next.ServeHTTP(w, r)
			return
		}
		// A media element's request, and a canvas frame's, carries the node's
		// capability, not a client token: the mount hands it to the node, which
		// checks it.
		if s.nodeCapability(r) {
			next.ServeHTTP(w, r)
			return
		}
		// A page in an opaque origin (a sandboxed frame, a canvas page among
		// them) is never a client of the swarm: without a client token the
		// relay would hand its request on with its own node credential.
		if isOpaqueOrigin(r) {
			writeError(w, http.StatusForbidden, "requests from an opaque origin are refused")
			return
		}
		tokens := s.clientTokens()
		if requireClientToken && len(tokens) != 0 && !acceptToken(tokens, credentialOf(r)) {
			writeUnauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) clientTokens() []string {
	return s.clientTokensFrom(s.cfg)
}

func (s *Server) liveClientTokens() []string {
	if s.liveConfig != nil {
		if live := s.liveConfig(); live != nil {
			return s.clientTokensFrom(live)
		}
	}
	return s.clientTokens()
}

func (s *Server) clientTokensFrom(cfg *config.Config) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []string
	if t := strings.TrimSpace(cfg.Swarm.AuthToken); t != "" {
		out = append(out, t)
	}
	for _, t := range s.extraTokens {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func acceptToken(accepted []string, got string) bool {
	if got == "" {
		return false
	}
	for _, t := range accepted {
		if subtle.ConstantTimeCompare([]byte(t), []byte(got)) == 1 {
			return true
		}
	}
	return false
}

// eventStreamRoutes are the node routes a browser opens with EventSource, which
// cannot set a header. The relay accepts a query token on exactly those, the
// same narrow exception the agent makes, and strips it before the hop.
var eventStreamRoutes = []string{"/composer-stream", "/coddy/events"}

// workspaceMediaPath matches a node's workspace raw route behind one or more
// mount hops: the one route a native <video> or <audio> element loads with a
// capability the node signed, because a media element cannot send a header.
var workspaceMediaPath = regexp.MustCompile(`^(` + regexp.QuoteMeta(swarmdto.MountPath) + `[^/]+)+/coddy/sessions/[^/]+/workspace/raw$`)

// workspaceMediaCapability reports whether r is a media request the relay
// carries on the node's own capability rather than on a client token: a GET or
// HEAD of the workspace raw route under a mount, with exactly one non-empty
// access_token (a second one would ride along to the node unchecked), no bearer
// of its own, and a token that is not one of this relay's client tokens (that
// one is never handed to a node). The relay cannot check the node's signature,
// so it neither accepts nor vouches for the request: the node checks the
// capability itself.
func (s *Server) workspaceMediaCapability(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if bearerOf(r) != "" {
		return false
	}
	if !workspaceMediaPath.MatchString(r.URL.Path) {
		return false
	}
	values := r.URL.Query()["access_token"]
	if len(values) != 1 {
		return false
	}
	token := strings.TrimSpace(values[0])
	if token == "" {
		return false
	}
	return !acceptToken(s.clientTokens(), token)
}

// canvasFramePath matches a node's canvas frame address behind one or more
// mount hops: the capability is the path segment after /coddy/canvas/, because
// a page's relative addresses (its scripts, styles, fetches) keep the path of
// the page and lose its query.
var canvasFramePath = regexp.MustCompile(`^(` + regexp.QuoteMeta(swarmdto.MountPath) + `[^/]+)+/coddy/canvas/([A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)(/.*)?$`)

// canvasCapability reports whether r is a canvas frame's request the relay
// carries on the node's capability rather than on a client token: a GET or
// HEAD of a frame address under a mount, with no bearer of its own and a
// capability segment that is not one of this relay's client tokens. As with
// media, the relay neither accepts nor vouches for it: the node checks the
// capability.
func (s *Server) canvasCapability(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if bearerOf(r) != "" {
		return false
	}
	m := canvasFramePath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		return false
	}
	return !acceptToken(s.clientTokens(), m[2])
}

// isCanvasFramePath reports a frame address under a mount, whatever the
// method: its preflight is answered here.
func isCanvasFramePath(p string) bool {
	return canvasFramePath.MatchString(p)
}

// nodeCapability reports a request the relay carries on a capability the
// node signed: a media element's or a canvas frame's.
func (s *Server) nodeCapability(r *http.Request) bool {
	return s.workspaceMediaCapability(r) || s.canvasCapability(r)
}

// isOpaqueOrigin reports a request a page in an opaque origin made.
func isOpaqueOrigin(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Origin")), "null")
}

// mediaCapabilityOnly reports whether r got past the gate on a node's
// capability alone: the relay asks for a client token and r brought none.
func (s *Server) mediaCapabilityOnly(r *http.Request) bool {
	return len(s.clientTokens()) > 0 && s.nodeCapability(r)
}

// writeUnauthorized is the gate's refusal: the same plain 401 whatever was
// asked, so it tells a caller without a client token nothing about the swarm.
func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="coddy-swarm"`)
	writeError(w, http.StatusUnauthorized, "unauthorized")
}

// credentialOf reads the client's token, allowing the query only where a header
// is impossible.
func credentialOf(r *http.Request) string {
	if t := bearerOf(r); t != "" {
		return t
	}
	if r.Method != http.MethodGet {
		return ""
	}
	path := r.URL.Path
	if !strings.HasPrefix(path, swarmdto.MountPath) {
		return ""
	}
	for _, suffix := range eventStreamRoutes {
		if strings.HasSuffix(path, suffix) {
			return strings.TrimSpace(r.URL.Query().Get("access_token"))
		}
	}
	return ""
}

func bearerOf(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if h == "" {
		return ""
	}
	const prefix = "Bearer "
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return ""
}

// corsMiddleware answers preflight and tags allowed responses. The relay owns
// these headers rather than passing a node's through, because the browser is
// talking to the relay's origin whatever happens further down.
func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A canvas frame runs in an opaque origin: its own module scripts and
		// fetches are cross-origin requests from "null", answered for any
		// origin and without credentials whatever swarm.cors says. The node's
		// own CORS headers are dropped on the way back like on every route.
		if isCanvasFramePath(r.URL.Path) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", "*")
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				h.Set("Access-Control-Allow-Methods", "GET, HEAD")
				if req := r.Header.Get("Access-Control-Request-Headers"); req != "" {
					h.Set("Access-Control-Allow-Headers", req)
				}
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if allow, ok := s.cfg.Swarm.CORS.AllowOrigin(origin); ok {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", allow)
			if allow != "*" {
				h.Add("Vary", "Origin")
			}
			h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
			// Last-Event-ID is what resumes an interrupted stream. Without it in
			// the allow list a browser reattach fails preflight, which is a
			// confusing way to lose a conversation. Range and If-None-Match are
			// what the Files window reads a workspace file with (media in pieces,
			// a preview revalidated), and it reads the ETag and the range back:
			// the node's own CORS answer is dropped on the way, so the relay
			// allows and exposes them itself.
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Coddy-Session-ID, Last-Event-ID, Range, If-None-Match")
			h.Set("Access-Control-Expose-Headers", "ETag, Content-Range, Accept-Ranges, Content-Disposition")
			h.Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]interface{}{
		"error": map[string]interface{}{"message": msg},
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, out interface{}, limit int64) error {
	defer func() { _ = r.Body.Close() }()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("invalid request body: %w", err)
	}
	return nil
}

// GenerateToken mints a credential for a relay that was started without one.
// Leaving a relay open on loopback is not harmless: it holds every node's
// credential, so any local process could drive the whole fleet through it.
func GenerateToken() (string, error) {
	var buf [24]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
