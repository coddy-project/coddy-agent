//go:build !http

package httpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
)

// Available reports whether this binary can serve the HTTP API.
const Available = false

// UIAvailable reports whether this binary embeds the web UI.
const UIAvailable = false

// Server is the placeholder the stub hands to OnServer callbacks so a caller
// needs no build tag of its own.
type Server struct{}

func (*Server) SwarmAgentHandler() http.Handler          { return http.NotFoundHandler() }
func (*Server) SwarmAcceptedBearer(*http.Request) string { return "" }

func (*Server) SwarmSignedFile(*http.Request) (func(http.ResponseWriter), bool) {
	return nil, false
}

// MirrorTurn satisfies session.TurnMirror without publishing anywhere: a build
// with no HTTP API has nothing that could watch a turn.
func (*Server) MirrorTurn(_ string, primary acp.UpdateSender) (acp.UpdateSender, func()) {
	return primary, func() {}
}

// RequestDetachedPermission satisfies agent.DetachedPermissionBroker without
// showing anything: a build with no HTTP API has no web chat and no remote
// console to put a detached subagent's prompt in front of.
func (*Server) RequestDetachedPermission(context.Context, agent.DetachedPermissionRequest) (*acp.PermissionResult, error) {
	return nil, agent.ErrNoDetachedApprover
}

// Serve reports that the API was left out of this build.
func Serve(context.Context, Options) error {
	return errors.New("httpserver: not built in (rebuild with -tags http)")
}
