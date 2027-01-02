//go:build swarm

package swarm

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

const (
	peerListPattern    = "GET " + swarmdto.PeerListPath
	peerMessagePattern = "POST " + swarmdto.PeerMessagePath
	peerInboxPattern   = "POST " + swarmdto.PeerInboxPath
	peerEvalPattern    = "POST " + swarmdto.PeerEvalPath
)

func isPeerPattern(pattern string) bool {
	return pattern == peerListPattern || pattern == peerMessagePattern || pattern == peerInboxPattern || pattern == peerEvalPattern
}

func (s *Server) registerPeerRoutes() {
	s.mux.HandleFunc(peerListPattern, s.handlePeers)
	s.mux.HandleFunc(peerMessagePattern, s.handlePeerMessage)
	s.mux.HandleFunc(peerInboxPattern, s.handlePeerInbox)
	s.mux.HandleFunc(peerEvalPattern, s.handlePeerEval)
	s.mux.HandleFunc("GET "+childPeerPath, s.handleChildPeers)
	s.mux.HandleFunc("POST "+childPeerPath, s.handleChildPeers)
}

type peerCredentials struct{ name, secret string }

func readPeerCredentials(w http.ResponseWriter, r *http.Request) (peerCredentials, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Origin")) > 0 || r.Header.Get(mountedRelayHeader) != "" {
		writeError(w, http.StatusForbidden, "peer routes require a direct non-browser request")
		return peerCredentials{}, false
	}
	cred := peerCredentials{r.Header.Get(swarmdto.PeerNodeHeader), bearerOf(r)}
	if swarmdto.ValidateNodeName(cred.name) != nil || cred.secret == "" {
		writeUnauthorized(w)
		return peerCredentials{}, false
	}
	return cred, true
}

func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request) {
	cred, ok := readPeerCredentials(w, r)
	if !ok {
		return
	}
	if !s.registry.verifyPeer(cred) {
		writeUnauthorized(w)
		return
	}
	peers := s.peerRoutes(r.Context(), cred.name, []string{s.uuid})
	if !s.registry.verifyPeer(cred) {
		writeUnauthorized(w)
		return
	}
	name := s.relayName()
	if !swarmdto.ValidPeerRelayName(name) {
		name = s.uuid[:8]
	}
	peers.Relay = name
	writeJSON(w, http.StatusOK, peers)
}

func (s *Server) handlePeerMessage(w http.ResponseWriter, r *http.Request) {
	cred, ok := readPeerCredentials(w, r)
	if !ok {
		return
	}
	if !s.registry.verifyPeer(cred) {
		writeUnauthorized(w)
		return
	}
	// JSON escaping can take up to six bytes per byte of actual text.
	r.Body = http.MaxBytesReader(w, r.Body, 6*swarmdto.PeerMaxMessageBytes+1024)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in swarmdto.PeerSendRequest
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || in.Validate() != nil || in.To == cred.name {
		writeError(w, http.StatusBadRequest, "provide a sibling name and a non-empty message of at most 2048 bytes")
		return
	}
	// The lease could change while the body is read; enqueue checks it again
	// while holding the same lock as registration and deletion.
	switch s.registry.enqueuePeer(cred, in) {
	case http.StatusUnauthorized:
		writeUnauthorized(w)
	case http.StatusNotFound:
		writeError(w, http.StatusNotFound, "recipient is not a live sibling")
	case http.StatusTooManyRequests:
		writeError(w, http.StatusTooManyRequests, "recipient inbox is full")
	case http.StatusOK:
		writeJSON(w, http.StatusOK, swarmdto.PeerSendResponse{Sent: true})
	default:
		writeError(w, http.StatusInternalServerError, "could not queue peer message")
	}
}

func (s *Server) handlePeerInbox(w http.ResponseWriter, r *http.Request) {
	cred, ok := readPeerCredentials(w, r)
	if !ok {
		return
	}
	if r.ContentLength != 0 {
		var first [1]byte
		if _, err := io.ReadFull(r.Body, first[:]); err != io.EOF {
			writeError(w, http.StatusBadRequest, "inbox does not accept a request body")
			return
		}
	}
	messages, ok := s.registry.takePeerInbox(cred)
	if !ok {
		writeUnauthorized(w)
		return
	}
	writeJSON(w, http.StatusOK, swarmdto.PeerInbox{Messages: messages})
}

// A message retains only the sender's epoch marker, not the lease itself or
// any credential. A recycled name cannot be mistaken for the original sender.
type peerDelivery struct {
	message swarmdto.PeerMessage
	sender  *byte
}

func (l *lease) clearPeerState() {
	l.peerEpoch = nil
	l.peerInbox = nil
}

func livePeer(l *lease, now time.Time) bool {
	if l == nil || l.pinned {
		return false
	}
	if l.info.Transport == swarmdto.TransportTunnel {
		// A successful registration only reserves the name. A tunnel node has
		// no live membership until it has actually opened its connection.
		return l.transport != nil && l.expiresAt.IsZero() && l.onlineAt(now)
	}
	return l.onlineAt(now)
}

func (r *Registry) peerOwnerLocked(cred peerCredentials, now time.Time) *lease {
	l := r.nodes[cred.name]
	// A child relay's registration is an inbound route, not a way to act
	// as a sibling on its parent's tier.
	if !livePeer(l, now) || l.info.Kind != swarmdto.KindAgent || subtle.ConstantTimeCompare([]byte(l.secret), []byte(cred.secret)) != 1 {
		return nil
	}
	return l
}

func (r *Registry) verifyPeer(cred peerCredentials) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.peerOwnerLocked(cred, r.now()) != nil
}

func (r *Registry) enqueuePeer(cred peerCredentials, in swarmdto.PeerSendRequest) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	from := r.peerOwnerLocked(cred, now)
	if from == nil {
		return http.StatusUnauthorized
	}
	to := r.nodes[in.To]
	if !livePeer(to, now) || to.info.Kind != swarmdto.KindAgent {
		return http.StatusNotFound
	}
	r.prunePeerInboxLocked(to, now)
	if len(to.peerInbox) >= swarmdto.PeerInboxCapacity {
		return http.StatusTooManyRequests
	}
	if from.peerEpoch == nil {
		from.peerEpoch = new(byte)
	}
	to.peerInbox = append(to.peerInbox, peerDelivery{
		message: swarmdto.PeerMessage{From: from.info.Name, Message: in.Message}, sender: from.peerEpoch,
	})
	return http.StatusOK
}

func (r *Registry) takePeerInbox(cred peerCredentials) ([]swarmdto.PeerMessage, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	l := r.peerOwnerLocked(cred, now)
	if l == nil {
		return nil, false
	}
	r.prunePeerInboxLocked(l, now)
	messages := make([]swarmdto.PeerMessage, len(l.peerInbox))
	for i, m := range l.peerInbox {
		messages[i] = m.message
	}
	l.peerInbox = nil
	return messages, true
}

func (r *Registry) prunePeerInboxLocked(l *lease, now time.Time) {
	l.peerInbox = slices.DeleteFunc(l.peerInbox, func(m peerDelivery) bool {
		sender := r.nodes[m.message.From]
		return !livePeer(sender, now) || sender.peerEpoch != m.sender
	})
}
