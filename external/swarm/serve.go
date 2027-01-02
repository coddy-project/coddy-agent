// Package swarm implements the stateless relay nodes register into.
//
// The relay itself is behind the swarm build tag. This file is not: it carries
// the options a caller fills in and the flag that says whether this binary can
// relay at all, so `coddy serve` can read a configuration that asks for a relay
// and answer honestly in a build that has none.
package swarm

import (
	"log/slog"
	"net/http"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// LocalAgent is the running host HTTP server, not a second API instance.
type LocalAgent struct {
	Handler http.Handler
	// AcceptedBearer returns the bearer the host explicitly accepts, or "".
	AcceptedBearer func(*http.Request) string
	// SignedFile returns a handler bound to an exact raw or Canvas file
	// request, or nil. Only Canvas file reads get opaque-origin CORS.
	SignedFile func(*http.Request) (serve func(http.ResponseWriter), canvas bool)
}

// TokenEnvVar is where the relay looks for its client credential when no flag
// carries one, so a token need not be written into config.yaml.
const TokenEnvVar = "CODDY_SWARM_TOKEN" //nolint:gosec // G101: the name of an environment variable, not a credential

// PairingEnvVar is the registration credential's environment fallback.
const PairingEnvVar = "CODDY_SWARM_PAIRING_TOKEN"

// Options are what one relay instance is built from.
type Options struct {
	// Cfg is the configuration the relay starts with.
	Cfg *config.Config
	// Log is the process logger.
	Log *slog.Logger
	// Home is the agent state directory, where join credentials are kept.
	Home string
	// ListenAddr is the already-resolved host:port to bind.
	ListenAddr string
	// ExtraAuthTokens are client credentials supplied out of band
	// (--swarm-auth-token, CODDY_SWARM_TOKEN).
	ExtraAuthTokens []string
	// HostAuthTokens are out-of-band HTTP bearers, used to reject a parent
	// join that would hand out a credential also accepted by the host API.
	HostAuthTokens []string
	// ParentCredentials survives replacements of the relay subsystem.
	ParentCredentials *ParentCredentials
	// LocalAgent returns the currently running host API, or nil while it is off.
	LocalAgent func() *LocalAgent
	// Live returns the configuration running now, and Install puts one that was
	// just saved from the relay's settings page in place. Both are the
	// runtime's: the save reaches the supervisor, which rebuilds the relay on
	// it. Without them the relay serves no settings page.
	Live    func() *config.Config
	Install func(*config.Config) error
}
