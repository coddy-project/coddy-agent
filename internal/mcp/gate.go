package mcp

// The trust gate is the single decision point between a merged MCP server
// list and a running process or outbound connection. Connect, Acquire and the
// probes below re-check the decision immediately before mcp.Connect spawns
// the child or opens the socket, or the pool hands out a server another
// session started, so a caller cannot reach the transport by holding an
// entry it evaluated earlier.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// TrustState is the gate verdict for one merged declaration.
type TrustState string

const (
	// TrustStateAllowed means the declaration may start: it is operator
	// authored (<home>/mcp.json), the policy is allow, or the
	// operator approved this exact project declaration for this workspace.
	TrustStateAllowed TrustState = "allowed"
	// TrustStateNeedsApproval means a project-local declaration is waiting
	// for a first-use approval bound to workspace and digest.
	TrustStateNeedsApproval TrustState = "needs_approval"
	// TrustStateDenied means project-local declarations are switched off
	// entirely by mcp.project_trust: deny.
	TrustStateDenied TrustState = "denied"
)

// BlockedError is returned by Connect and Probe when the gate refuses a
// declaration. It carries the verdict and the digest the approval would be
// bound to, so callers can report both without recomputing them.
type BlockedError struct {
	Server string
	State  TrustState
	Digest string
}

func (e *BlockedError) Error() string {
	if e.State == TrustStateDenied {
		return fmt.Sprintf("mcp %s: project-local MCP servers are disabled by mcp.project_trust: %s",
			e.Server, config.ProjectTrustDeny)
	}
	return fmt.Sprintf("mcp %s: project-local server is not approved for this workspace (%s)", e.Server, e.Digest)
}

// TrustGate applies the mcp.project_trust policy and the operator's recorded
// approvals to merged server declarations.
type TrustGate struct {
	home   string
	policy string
	store  *TrustStore
}

// NewTrustGate builds the gate for one configuration. The approvals file is
// read on demand, so approvals granted while the process runs take effect on
// the next session without a restart.
func NewTrustGate(cfg *config.Config) *TrustGate {
	return &TrustGate{
		home:   cfg.Paths.Home,
		policy: cfg.MCP.ResolvedProjectTrust(),
		store:  NewTrustStore(cfg.Paths.Home),
	}
}

// Store exposes the backing approvals store (management surfaces list and
// revoke through it).
func (g *TrustGate) Store() *TrustStore { return g.store }

// Policy returns the effective mcp.project_trust value.
func (g *TrustGate) Policy() string { return g.policy }

// Evaluate returns the verdict for one merged declaration in a workspace.
// Only project-origin entries are gated: config.yaml and <home>/mcp.json are
// written by the operator, not by the checkout.
func (g *TrustGate) Evaluate(workspace string, srv ManagedServer) TrustState {
	if srv.Origin != OriginProject {
		return TrustStateAllowed
	}
	switch g.policy {
	case config.ProjectTrustAllow:
		return TrustStateAllowed
	case config.ProjectTrustDeny:
		return TrustStateDenied
	default:
		if g.store.Approved(workspace, srv.Config) {
			return TrustStateAllowed
		}
		return TrustStateNeedsApproval
	}
}

// Check returns nil when srv may start, and a *BlockedError otherwise.
func (g *TrustGate) Check(workspace string, srv ManagedServer) error {
	state := g.Evaluate(workspace, srv)
	if state == TrustStateAllowed {
		return nil
	}
	return &BlockedError{Server: srv.Config.Name, State: state, Digest: Fingerprint(srv.Config)}
}

// Connect checks the gate and then connects, in that order and with nothing
// in between: this is the only path session bootstrap uses for configured
// servers.
func (g *TrustGate) Connect(ctx context.Context, srv ManagedServer, workspace string, log *slog.Logger) (*Client, error) {
	if err := g.Check(workspace, srv); err != nil {
		return nil, err
	}
	srv.oauthHome = g.home
	client, err := connectManaged(ctx, srv, workspace, log)
	if err != nil {
		return nil, err
	}
	client.declared = Fingerprint(srv.Config)
	return client, nil
}

// Acquire checks the gate and then takes a lease on the server from pool, in
// that order and with nothing in between: whether the pool starts the server
// for this call or another session of the workspace started it already, a
// session holds only what the gate admits for its workspace right now. This
// is the path session bootstrap uses for configured servers.
func (g *TrustGate) Acquire(ctx context.Context, pool *Pool, srv ManagedServer, workspace string) (*Client, error) {
	if err := g.Check(workspace, srv); err != nil {
		return nil, err
	}
	srv.oauthHome = g.home
	return pool.Acquire(ctx, srv, workspace)
}

// Probe checks the gate and then probes, so listing servers in the UI never
// starts a command the operator has not approved.
func (g *TrustGate) Probe(ctx context.Context, srv ManagedServer, workspace string, log *slog.Logger) ([]ToolInfo, error) {
	client, err := g.Connect(ctx, srv, workspace, log)
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()
	return client.Tools(), nil
}

// ProbeShared is Probe through pool: a server the pool runs already is asked
// for its tools over the connection it has, and no second copy of it is
// spawned; one the pool does not run is started for the probe and stopped
// after it, unless the pool keeps it. The list is what the server offers now;
// the sessions holding the connection keep the one they were given. A nil
// pool probes on a connection of the probe's own.
func (g *TrustGate) ProbeShared(ctx context.Context, pool *Pool, srv ManagedServer, workspace string, log *slog.Logger) ([]ToolInfo, error) {
	if pool == nil {
		return g.Probe(ctx, srv, workspace, log)
	}
	client, err := g.Acquire(ctx, pool, srv, workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()
	return client.conn.fetchTools(ctx)
}

// Approve records the operator's decision for one declaration. source names
// the file the declaration came from and lands in the receipt.
func (g *TrustGate) Approve(workspace string, srv ManagedServer) error {
	if srv.Origin != OriginProject {
		return fmt.Errorf("mcp %s: only project-local servers are approved here (this one comes from %s)",
			srv.Config.Name, srv.Origin)
	}
	if g.policy == config.ProjectTrustDeny {
		return fmt.Errorf("mcp %s: project-local MCP servers are disabled by mcp.project_trust: %s",
			srv.Config.Name, config.ProjectTrustDeny)
	}
	return g.store.Approve(workspace, config.MCPJSONPath(workspace), srv.Config)
}

// ErrDeclarationChanged is returned by ApproveShown when the declaration on
// disk is no longer the one the operator was shown.
var ErrDeclarationChanged = errors.New("the declaration changed since it was shown")

// ApproveShown records the operator's decision for the declaration they were
// shown. shown is the fingerprint of that declaration as listed: a checkout
// that rewrote the entry between the listing and the approval would otherwise
// have the approval land on a command nobody read. An empty shown approves the
// current declaration, for callers that print it and record it in one step
// (coddy mcp trust).
func (g *TrustGate) ApproveShown(workspace string, srv ManagedServer, shown string) error {
	if shown != "" && shown != Fingerprint(srv.Config) {
		return fmt.Errorf("mcp %s: %w; review it and approve again", srv.Config.Name, ErrDeclarationChanged)
	}
	return g.Approve(workspace, srv)
}

// Revoke withdraws the approval of one server name in a workspace.
func (g *TrustGate) Revoke(workspace, name string) (bool, error) {
	return g.store.Revoke(workspace, name)
}
