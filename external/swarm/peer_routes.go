//go:build swarm

package swarm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

// This route is not a mount and does not accept a lease. Only a client
// credential for this relay lets its parent continue a downward traversal.
const childPeerPath = "/swarm/peer-routes"

func (s *Server) childPeerAuthorized(r *http.Request) bool {
	return len(r.Header.Values("Origin")) == 0 && len(r.Header.Values("Authorization")) == 1 &&
		r.Header.Get(mountedRelayHeader) == "1" && acceptToken(s.liveClientTokens(), bearerOf(r))
}

func (s *Server) handleChildPeers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.childPeerAuthorized(r) {
		writeUnauthorized(w)
		return
	}
	hops, err := s.hopPath(r)
	if err != nil || len(hops) < 2 {
		writeError(w, http.StatusLoopDetected, "invalid peer route")
		return
	}
	if r.Method == http.MethodGet {
		routes := s.peerRoutes(r.Context(), "", hops)
		if !s.childPeerAuthorized(r) {
			writeUnauthorized(w)
			return
		}
		writeJSON(w, http.StatusOK, routes)
		return
	}
	s.forwardPeerEval(w, r, nil, hops)
}

// Take the credential and transport from the same live lease. Never pass
// request headers or addresses supplied by the submitting node to a child.
func (r *Registry) peerNodes(exclude string) []Node {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var nodes []Node
	for name, l := range r.nodes {
		if name != exclude && livePeer(l, now) {
			nodes = append(nodes, Node{Info: l.info, Transport: l.transport, Token: l.token})
		}
	}
	return nodes
}

func (r *Registry) peerTarget(name string) (Node, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.nodes[name]
	if !livePeer(l, r.now()) || l.transport == nil || !l.transport.Alive() || l.token == "" {
		return Node{}, false
	}
	return Node{Info: l.info, Transport: l.transport, Token: l.token}, true
}

func peerRoundTrip(ctx context.Context, node Node, hops []string, body any, out any) int {
	base := node.Transport.TargetURL()
	if base == nil {
		return http.StatusBadGateway
	}
	method, path := http.MethodGet, childPeerPath
	var payload io.Reader
	if body != nil {
		method = http.MethodPost
		data, err := json.Marshal(body)
		if err != nil {
			return http.StatusBadRequest
		}
		payload = bytes.NewReader(data)
	}
	if node.Info.Kind == swarmdto.KindAgent {
		path = swarmdto.EvalPath
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base.String(), "/")+path, payload)
	if err != nil {
		return http.StatusBadGateway
	}
	req.Header.Set("Authorization", "Bearer "+node.Token)
	req.Header.Set(mountedRelayHeader, "1")
	if node.Info.Kind == swarmdto.KindRelay {
		req.Header.Set(SwarmPathHeader, strings.Join(hops, ","))
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := node.Transport.RoundTripper().RoundTrip(req)
	if err != nil {
		return http.StatusBadGateway
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusNotFound, http.StatusLoopDetected, http.StatusTooManyRequests:
		return res.StatusCode
	default:
		return http.StatusBadGateway
	}
	const limit = swarmdto.PeerReplyLimit
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, out) != nil {
		return http.StatusBadGateway
	}
	return http.StatusOK
}

// Traverse only this registry, never this process's outgoing joins or remotes.
// A slow or older child must not hide direct peers or other healthy branches.
func (s *Server) peerRoutes(ctx context.Context, exclude string, hops []string) swarmdto.PeerList {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.Swarm.EffectiveFanoutTimeoutSeconds())*time.Second)
	defer cancel()
	nodes := s.registry.peerNodes(exclude)
	slices.SortFunc(nodes, func(a, b Node) int { return strings.Compare(a.Info.Name, b.Info.Name) })
	branches := make([]swarmdto.PeerList, len(nodes))
	var wg sync.WaitGroup
	for i, node := range nodes {
		if node.Info.Kind != swarmdto.KindRelay || len(hops) >= swarmMaxHops || s.cfg.Swarm.InsecureOpenRegistration {
			continue
		}
		if node.Token == "" || node.Transport == nil || !node.Transport.Alive() {
			branches[i].Truncated = true
			continue
		}
		wg.Go(func() {
			if peerRoundTrip(ctx, node, hops, nil, &branches[i]) != http.StatusOK {
				branches[i] = swarmdto.PeerList{Truncated: true}
			}
		})
	}
	wg.Wait()
	// Reserve space for the envelope and the validated relay label. A child
	// cannot crowd direct peers out of the list by repeating a path.
	out := swarmdto.PeerList{Peers: make([]swarmdto.Peer, 0, min(len(nodes), 1024))}
	budget := swarmdto.PeerReplyLimit - 1024
	seen := make(map[string]bool)
	add := func(p swarmdto.Peer) {
		if seen[p.Name] {
			return
		}
		// The validated name and kind use only unescaped ASCII.
		size := len(`{"name":"","kind":""},`) + len(p.Name) + len(p.Kind)
		if size > budget {
			out.Truncated = true
			return
		}
		budget -= size
		seen[p.Name] = true
		out.Peers = append(out.Peers, p)
	}
	for _, node := range nodes {
		add(swarmdto.Peer{Name: node.Info.Name, Kind: node.Info.Kind})
	}
	for i, branch := range branches {
		out.Truncated = out.Truncated || branch.Truncated
		for _, p := range branch.Peers {
			p.Name = nodes[i].Info.Name + "/" + p.Name
			if swarmdto.ValidateRoute(p.Name) != nil || (p.Kind != swarmdto.KindAgent && p.Kind != swarmdto.KindRelay) || strings.Count(p.Name, "/")+len(hops) > swarmMaxHops {
				out.Truncated = true
				continue
			}
			add(p)
		}
	}
	return out
}

func (s *Server) handlePeerEval(w http.ResponseWriter, r *http.Request) {
	cred, ok := readPeerCredentials(w, r)
	if !ok {
		return
	}
	if !s.registry.verifyPeer(cred) {
		writeUnauthorized(w)
		return
	}
	s.forwardPeerEval(w, r, &cred, []string{s.uuid})
}

func (s *Server) forwardPeerEval(w http.ResponseWriter, r *http.Request, sender *peerCredentials, hops []string) {
	if s.cfg.Swarm.InsecureOpenRegistration {
		writeError(w, http.StatusForbidden, "peer evaluations require closed registration")
		return
	}
	in, err := swarmdto.DecodeEvalRequest(http.MaxBytesReader(w, r.Body, 6*swarmdto.EvalMaxCodeBytes+2048), true)
	if err != nil || len(hops)+strings.Count(in.To, "/") > swarmMaxHops {
		writeError(w, http.StatusBadRequest, "invalid peer evaluation")
		return
	}
	if sender == nil && !s.childPeerAuthorized(r) {
		writeUnauthorized(w)
		return
	}
	name, rest, more := strings.Cut(in.To, "/")
	if sender != nil {
		if !s.registry.verifyPeer(*sender) {
			writeUnauthorized(w)
			return
		}
		if sender.name == name {
			writeError(w, http.StatusBadRequest, "cannot target self")
			return
		}
	}
	node, ok := s.registry.peerTarget(name)
	if !ok || more != (node.Info.Kind == swarmdto.KindRelay) {
		writeError(w, http.StatusNotFound, "no live peer on this route")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), (swarmdto.EvalMaxSeconds+10)*time.Second)
	defer cancel()
	var body any = in.EvalRequest
	if more {
		in.To = rest
		body = in
	}
	var reply swarmdto.EvalResponse
	if status := peerRoundTrip(ctx, node, hops, body, &reply); status != http.StatusOK {
		writeError(w, status, "peer evaluation unavailable")
		return
	}
	if reply.Error != "" {
		reply = swarmdto.EvalResponse{Error: "remote script failed"}
	} else if len(reply.Result) == 0 {
		writeError(w, http.StatusBadGateway, "invalid peer reply")
		return
	}
	writeJSON(w, http.StatusOK, reply)
}
