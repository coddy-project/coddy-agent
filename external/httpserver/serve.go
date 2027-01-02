// Package httpserver implements an OpenAI-compatible HTTP API for Coddy.
//
// The API itself is behind the http build tag. This file is not: it carries the
// options a caller fills in and the flag that says whether this binary can serve
// at all, so `coddy serve` can read a configuration that asks for the API and
// answer honestly in a build that has none.
package httpserver

import (
	"log/slog"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// The environment variables that carry this surface's credentials. They live
// here, outside the build tag, so `coddy serve` reads the same names in a
// binary that cannot serve the API and quotes them in its own help.
const (
	// DesktopNoAuthHeader selects the ordinary password-free desktop mode on
	// the authenticated local IPC channel. The bridge removes any browser copy.
	DesktopNoAuthHeader = "X-Coddy-Desktop-NoAuth"
	// TokenEnvVar is the bearer token for API clients.
	TokenEnvVar = "CODDY_HTTP_TOKEN" //nolint:gosec // G101: the name of an environment variable, not a credential
	// LoginUserEnvVar and LoginPasswordEnvVar are the web sign-in account. The
	// password is plaintext, hashed as the server starts and never written to
	// config.yaml, which is why $CODDY_HOME/.env is its natural home.
	LoginUserEnvVar     = "CODDY_HTTP_USER"
	LoginPasswordEnvVar = "CODDY_HTTP_PASSWORD" //nolint:gosec // G101: the name of an environment variable, not a credential
)

// Options are what one HTTP server instance is built from.
type Options struct {
	// Cfg is the configuration the server starts with. Later edits reach it
	// through ReplaceConfig, not through this pointer.
	Cfg *config.Config
	// Mgr owns the sessions this server serves.
	Mgr *session.Manager
	// Log is the process logger.
	Log *slog.Logger
	// DefaultCWD is the workspace a session gets when the client names none.
	DefaultCWD string
	// Home is the agent state directory, used by the swarm join credentials.
	Home string
	// ListenAddr is the already-resolved host:port to bind.
	ListenAddr string
	// ExtraAuthTokens are bearer tokens supplied out of band (--auth-token,
	// CODDY_HTTP_TOKEN) so a credential need not be written into config.yaml.
	ExtraAuthTokens []string
	// ReservedBearer excludes credentials held by parent relays from this
	// server's bearer policy. Nil leaves the policy unchanged.
	ReservedBearer func(string) bool
	// UnbuiltSections names the settings sections this binary cannot run
	// (config.UISchemaJSONHiding): the form leaves them out, and a save still
	// writes them back.
	UnbuiltSections []string
	// DesktopWindow is the window the tab shell of coddy-desktop drives: the
	// buttons a frameless window carries itself and the drag that replaces its
	// title bar. Typed as any because this file is built without the desktop
	// surface too; the handler that uses it asserts the interface.
	DesktopWindow any

	// NoAuthHeader, when non-empty, lets an authenticated local IPC client
	// choose NoAuth per request by sending this header with value "1". It is
	// never set on a public listener.
	NoAuthHeader string

	// NoAuth serves without asking for any credential, whatever the
	// configuration carries: no bearer token, no sign-in form. It exists for a
	// server that is not reachable from anywhere else and has nobody to ask -
	// `coddy-desktop`, which binds loopback for one window on this machine and
	// whose operator started the application rather than opened an address.
	// The configuration on disk is left exactly as it is, so the same file
	// still signs in a `coddy serve` that is reachable.
	NoAuth bool

	// ExtraLogin is a web sign-in account supplied out of band (CODDY_HTTP_USER,
	// CODDY_HTTP_PASSWORD), for the same reason: it enables the form on its own
	// and never reaches the file, so a save from the settings screen cannot
	// write the operator's password into config.yaml.
	ExtraLogin LoginCredentials
	// Mirror fans this server's turns out to the other surfaces of the process.
	// The server's own composer relay stays the primary sender; Mirror wraps it
	// only after that relay exists, so its own registration is a no-op.
	Mirror session.TurnMirror
	// OnServer, when set, is handed the live server as it comes up and nil as
	// it goes down. It is how the process installs the turn mirror and offers
	// this server as a surface for detached subagent permission prompts, and
	// how it drops both again when this subsystem restarts.
	OnServer func(*Server)
	// OnListening is called after Serve binds its public listener. OnServer
	// still handles withdrawal. LocalHandler never calls OnListening.
	OnListening func(*Server)
	// DetachedPrompts is the broker a turn this server builds itself (a turn
	// resumed after a permission answer) hands its detached subagents, so their
	// prompts reach every surface of the process and not only this server. Nil
	// means this server alone.
	DetachedPrompts agent.DetachedPermissionBroker
	// Wakes is the process's owner of the background waker: the server offers
	// itself there as the surface that can run any session's woken turn, and
	// withdraws the offer when it stops. Nil means this server alone owns a
	// waker of its own (AttachBackgroundWaker).
	Wakes agent.WakeSurfaces
	// Status builds the document GET /coddy/status answers (coddy serve passes
	// Runtime.StatusDocument). Nil leaves the route unregistered, so a server
	// that is not given one answers 404 for it, as a server of an older version
	// does.
	Status func() serve.StatusDocument
}

// LoginCredentials is one web-UI account in plaintext, as the environment
// carries it. The server hashes the password as it starts and keeps only that.
type LoginCredentials struct {
	User     string
	Password string
}

// IsSet reports whether both halves of an account are present. One without the
// other is not a credential, and is treated as none at all.
func (c LoginCredentials) IsSet() bool { return c.User != "" && c.Password != "" }
