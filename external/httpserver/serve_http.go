//go:build http

package httpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/httpx"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/wallpaper"
)

// Available reports whether this binary can serve the HTTP API.
const Available = true

// shutdownGrace bounds the wait for in-flight requests once the process is
// stopping. Streaming turns can run far longer than this, so the deadline is
// what stops a browser holding an SSE connection from keeping the process alive.
const shutdownGrace = 10 * time.Second

// Serve runs the HTTP API until ctx is cancelled.
//
// Everything it needs is already built by the caller: the configuration, the
// logger and the session manager are shared with whatever else this process is
// running, which is what lets a conversation started in a chat be opened in a
// browser while it is still going.
func Serve(ctx context.Context, opts Options) error {
	s, cleanup, err := configuredServer(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	// From here on the server's own configuration is the one to read: New
	// caught up with any replacement the manager made after opts.Cfg was
	// taken, which the warnings and the relays joined below have to see too.
	cfg := s.activeCfg()
	tokenOn := len(cfg.HTTPServer.EffectiveAuthTokens()) > 0 || len(opts.ExtraAuthTokens) > 0
	loginOn := s.loginPolicyNow().enabled
	authOn := tokenOn || loginOn
	effHost, _, _ := net.SplitHostPort(opts.ListenAddr)
	if !authOn && !cfg.HTTPServer.AllowInsecure && !isLoopbackHost(effHost) {
		logWarnOpenListener(s.log, opts.ListenAddr)
	}
	// CORS that admits pages nobody listed - a CIDR in allowed_origins,
	// allow_loopback or "*" - lets a page in a browser read this API, and without a credential
	// that is every page served from an IP in that network, every page served
	// from the browser's own machine, or, with "*", every page anywhere. The
	// bind address does not matter: a loopback bind is exactly where such pages
	// reach.
	if !authOn && !cfg.HTTPServer.AllowInsecure && cfg.HTTPServer.CORS.OpenToUnlistedOrigins() {
		s.log.Warn("CORS admits pages nobody listed and the API asks for no credential",
			"addr", opts.ListenAddr,
			"hint", "httpserver.cors.allowed_origins CIDR entries, allow_loopback, or allowed_origins: [\"*\"] is only as safe as the credential behind the API: "+
				"set a token (httpserver.auth_token / --auth-token / "+TokenEnvVar+") or run `coddy serve set-password`; "+
				"httpserver.allow_insecure: true silences this")
	}
	// The two credentials are not interchangeable: a browser signs in at the
	// form, and everything that is not a browser - `coddy --remote`, `coddy acp
	// --remote`, a swarm relay reaching this node, the Python harnesses - still
	// presents a bearer token. Closing the door with only a password would lock
	// those out on the next call they make, so it is said plainly here.
	if loginOn && !tokenOn {
		s.log.Info("web sign-in is on and no bearer token is set",
			"note", "API clients (coddy --remote, coddy acp --remote, a swarm relay mounting this node, scripts) authenticate with a token, not the form",
			"hint", "set httpserver.auth_token / --auth-token / "+TokenEnvVar+" if anything but a browser talks to this server")
	}

	// Joining a relay is what makes this agent reachable from a swarm. It runs
	// alongside the listener rather than before it, because the relay may dial
	// straight back and should find the API already up.
	stopSwarm := startSwarmJoins(ctx, cfg, opts.Home, s.Handler(), s.log)
	defer stopSwarm()

	handler := s.Handler()
	if opts.DesktopWindow != nil {
		// The desktop window is a local authority even when the public API's
		// configuration intentionally admits other origins.
		handler = DesktopOriginGuard(handler)
	}
	srv := httpx.NewServer(opts.ListenAddr, handler)
	listener, err := net.Listen("tcp", opts.ListenAddr)
	if err != nil {
		return err
	}
	if opts.OnListening != nil {
		opts.OnListening(s)
	}
	warmCtx, stopWarm := context.WithCancel(ctx)
	warmDone := make(chan struct{})
	go func() {
		defer close(warmDone)
		opts.Mgr.FileStore().WarmSearchSidecars(warmCtx, s.log)
	}()
	defer func() {
		stopWarm()
		<-warmDone
	}()
	errs := make(chan error, 1)
	go func() {
		s.log.Info("listening", "addr", opts.ListenAddr, "auth", authOn)
		errs <- srv.Serve(listener)
	}()
	serve.ReportReady(ctx)
	return waitHTTPServer(ctx, srv, s, errs)
}

// LocalHandler builds the same API and SPA for the process-private IPC
// listener. It deliberately does not join a swarm: the public listener, when
// enabled, owns those registrations, and a second set would duplicate them.
func LocalHandler(ctx context.Context, opts Options) (http.Handler, func(), error) {
	s, cleanup, err := configuredServerWithWakeRank(ctx, opts, agent.WakeFallbackHost)
	if err != nil {
		return nil, nil, err
	}
	next := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw := r.Header.Get(localipc.ConsoleCWDHeader); raw != "" {
			// This handler is reachable only after the IPC owner authenticates
			// the request. The public listener never installs this context.
			if cwd, err := base64.RawURLEncoding.DecodeString(raw); err == nil && filepath.IsAbs(string(cwd)) {
				r = r.WithContext(context.WithValue(r.Context(), localConsoleCWDKey{}, string(cwd)))
			}
			r.Header.Del(localipc.ConsoleCWDHeader)
		}
		next.ServeHTTP(w, r)
	}), cleanup, nil
}

type localConsoleCWDKey struct{}

// configuredServer is the listener-independent half of Serve. The cleanup
// withdraws every registration and drains the server after its listener shuts.
func configuredServer(ctx context.Context, opts Options) (*Server, func(), error) {
	return configuredServerWithWakeRank(ctx, opts, agent.WakeHost)
}

func configuredServerWithWakeRank(ctx context.Context, opts Options, rank agent.WakeRank) (*Server, func(), error) {
	if opts.Cfg == nil || opts.Mgr == nil || opts.Log == nil {
		return nil, nil, errors.New("httpserver: Cfg, Mgr and Log are required")
	}
	log := opts.Log
	llm.LogCodexAuthNotices(log, opts.Cfg)
	llm.LogDevinAuthNotices(log, opts.Cfg)
	opts.Cfg.LogUnsentModelSettings(log)
	opts.Cfg.LogUnknownToolsetTools(log)
	llm.LogNeuralDeepAuthNotices(log, opts.Cfg)

	s := New(opts.Cfg, opts.Mgr, log, opts.DefaultCWD)
	s.reservedBearer = opts.ReservedBearer
	s.turnMirror = opts.Mirror
	if home := s.activeCfg().Paths.Home; strings.TrimSpace(home) != "" {
		if err := wallpaper.EnsureDefaults(ctx, home); err != nil {
			log.Warn("wallpaper defaults initialization failed", "error", err)
		}
	}
	s.SetNoAuth(opts.NoAuth)
	s.SetNoAuthHeader(opts.NoAuthHeader)
	if !opts.NoAuth {
		if err := validateExternalLogin(s.activeCfg()); err != nil {
			s.Drain()
			return nil, nil, err
		}
	}

	s.SetDesktopWindow(opts.DesktopWindow)
	s.SetDetachedPrompts(opts.DetachedPrompts)
	s.SetExtraAuthTokens(opts.ExtraAuthTokens)
	s.SetUnbuiltSections(opts.UnbuiltSections)
	s.SetStatus(opts.Status)
	if err := s.SetExtraLogin(opts.ExtraLogin.User, opts.ExtraLogin.Password); err != nil {
		return nil, nil, fmt.Errorf("httpserver: %s / %s: %w", LoginUserEnvVar, LoginPasswordEnvVar, err)
	}
	// A form nobody can pass is refused here, in the terminal that typed the
	// command, rather than discovered by an operator staring at a sign-in screen
	// that rejects the password they are sure of.
	if pol := s.loginPolicyNow(); pol.broken {
		return nil, nil, errors.New("httpserver.login.enable is true but no account is configured: " +
			"set httpserver.login.user and password_hash (`coddy serve set-password`), " +
			"or " + LoginUserEnvVar + " / " + LoginPasswordEnvVar)
	}
	withdrawWakes := func() {}
	if opts.Wakes != nil {
		withdrawWakes = opts.Wakes.AddWakeSurface(s, rank)
	} else {
		s.AttachBackgroundWaker()
	}
	cleanup := func() {
		withdrawWakes()
		if opts.OnServer != nil {
			opts.OnServer(nil)
		}
		s.Drain()
	}
	if opts.OnServer != nil {
		opts.OnServer(s)
	}
	return s, cleanup, nil
}

func logWarnOpenListener(log *slog.Logger, addr string) {
	log.Warn("HTTP API is reachable without authentication",
		"addr", addr,
		"hint", "sign-in for the browser: `coddy serve set-password`, or "+LoginUserEnvVar+" / "+LoginPasswordEnvVar+"; "+
			"a token for API clients: httpserver.auth_token / --auth-token / "+TokenEnvVar+"; "+
			"httpserver.allow_insecure: true silences this")
}

func waitHTTPServer(ctx context.Context, srv *http.Server, s *Server, errs <-chan error) error {
	select {
	case err := <-errs:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		defer cancel()
		err := srv.Shutdown(shutdownCtx)
		if errors.Is(err, context.DeadlineExceeded) {
			s.log.Warn("HTTP shutdown timed out, closing anyway", "grace", shutdownGrace)
			_ = srv.Close()
			return nil
		}
		return err
	}
}

// isLoopbackHost reports whether a bind host only accepts local connections.
func isLoopbackHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "", "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
