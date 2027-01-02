//go:build swarm

package swarm

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// A mount authenticates to its node using the node's stored token, not the
// outside caller's. That token must never select a child relay's host API.
// A forged header only disables local API access; it grants no privilege.
const mountedRelayHeader = "X-Coddy-Swarm-Mounted"

// ParentCredentials remembers node credentials reserved for parent relays.
// Keep it for the process lifetime: a parent may retain a credential after a
// reload removes its join entry or restarts the relay.
type ParentCredentials struct{ reserved sync.Map }

func isLocalAgentPath(p string) bool {
	return strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/coddy/")
}

func cleanLocalAgentPath(r *http.Request) bool {
	p, absolute := strings.CutPrefix(r.URL.Path, "/")
	if !absolute || strings.Contains(p, `\`) || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		return false
	}
	// Reject ambiguous routes before choosing an API, never rewrite them.
	for segment := range strings.SplitSeq(strings.TrimSuffix(p, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func (s *Server) permitsLocalAgent(r *http.Request, agent *LocalAgent) bool {
	if agent == nil || agent.Handler == nil || agent.AcceptedBearer == nil || r.Header.Get(mountedRelayHeader) != "" || isOpaqueOrigin(r) {
		return false
	}
	if isLocalAgentPath(r.URL.Path) && !cleanLocalAgentPath(r) {
		return false
	}
	token := agent.AcceptedBearer(r)
	return acceptToken(s.liveClientTokens(), token) && !s.parentCredentials.Reserved(token)
}

// Reserved reports whether this bearer was reserved for an upstream join.
func (p *ParentCredentials) Reserved(token string) bool {
	if p == nil || token == "" {
		return false
	}
	_, reserved := p.reserved.Load(sha256.Sum256([]byte(token)))
	return reserved
}

// reserveParentCredentials checks every join before any registration can send
// a credential. Pin the credentials even for a pure relay, since HTTP can be
// enabled later and a parent may keep whatever the relay already sent.
func (s *Server) reserveParentCredentials(extraHTTP []string) error {
	if len(s.cfg.Swarm.Join) == 0 {
		return nil
	}
	extra := make([]string, 0, len(extraHTTP))
	for _, token := range extraHTTP {
		extra = append(extra, strings.TrimSpace(token))
	}
	live := s.cfg
	if s.liveConfig != nil {
		if cfg := s.liveConfig(); cfg != nil {
			live = cfg
		}
	}
	httpAccepts := func(cfg *config.Config, token string) bool {
		return cfg.HTTPServer.IsEnabled() && (acceptToken(cfg.HTTPServer.EffectiveAuthTokens(), token) || acceptToken(extra, token))
	}
	var reserved [][sha256.Size]byte
	for i, j := range s.cfg.Swarm.Join {
		// Match the relay fallback in internal/swarm.StartJoins. Out-of-band
		// tokens are accepted by the relay but never used as a fallback.
		token := strings.TrimSpace(j.Token)
		if token == "" {
			token = strings.TrimSpace(s.cfg.Swarm.AuthToken)
		}
		if token == "" {
			continue
		}
		if httpAccepts(s.cfg, token) || httpAccepts(live, token) {
			return fmt.Errorf("swarm: swarm.join[%d].token would give a parent an active host HTTP bearer; set it to a dedicated token accepted by this relay but not by HTTP", i)
		}
		reserved = append(reserved, sha256.Sum256([]byte(token)))
	}
	for _, digest := range reserved {
		s.parentCredentials.reserved.Store(digest, struct{}{})
	}
	return nil
}
