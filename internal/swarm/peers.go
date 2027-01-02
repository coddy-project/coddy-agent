package swarm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	PeerListPath    = "/swarm/peers"
	PeerMessagePath = "/swarm/peers/message"
	PeerInboxPath   = "/swarm/peers/inbox"
	PeerNodeHeader  = "X-Coddy-Swarm-Node"

	PeerMaxMessageBytes = 2048
	PeerInboxCapacity   = 16
	PeerReplyLimit      = 256 << 10
	peerRequestTimeout  = 10 * time.Second
)

// Peer exposes a sibling name or a downward route, never an address or token.
type Peer struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// PeerList is the lease-authenticated view of one parent relay.
type PeerList struct {
	Relay     string `json:"relay"`
	Peers     []Peer `json:"peers"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ValidPeerRelayName accepts labels, not addresses or selector syntax.
func ValidPeerRelayName(name string) bool {
	return name != "" && len(name) <= 128 && strings.TrimSpace(name) == name && strings.IndexFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-", r)
	}) < 0
}

// PeerJoin adds the process-local selector for a parent to its peer list.
type PeerJoin struct {
	Join string `json:"join"`
	PeerList
}

type PeerSendRequest struct {
	To      string `json:"to"`
	Message string `json:"message"`
}

func (r PeerSendRequest) Validate() error {
	if ValidateNodeName(r.To) != nil {
		return errors.New("provide a single sibling node name, not a path")
	}
	if strings.TrimSpace(r.Message) == "" || len(r.Message) > PeerMaxMessageBytes || !utf8.ValidString(r.Message) {
		return fmt.Errorf("message must contain non-blank UTF-8 text of at most %d bytes", PeerMaxMessageBytes)
	}
	return nil
}

type PeerSendResponse struct {
	Sent bool `json:"sent"`
}

type PeerMessage struct {
	From    string `json:"from"`
	Message string `json:"message"`
}

type PeerInbox struct {
	Messages []PeerMessage `json:"messages"`
}

type peerJoinClient struct {
	id     string
	client *Client
}

// Protected by statusMu along with the active join sets. Selectors never get
// reassigned during the process's lifetime, even when a join stops.
var (
	peerJoinIDs  = map[*Client]string{}
	peerJoinNext uint64
)

func activePeerClients() []peerJoinClient {
	statusMu.Lock()
	defer statusMu.Unlock()
	current := make(map[*Client]string)
	var active []peerJoinClient
	for set := range joinSets {
		for _, c := range set.clients {
			id, known := peerJoinIDs[c]
			if !known {
				peerJoinNext++
				id = fmt.Sprintf("join:%d", peerJoinNext)
			}
			current[c] = id
			if yielding, online, _ := c.status(); online && !yielding && c.opts.Kind == KindAgent {
				active = append(active, peerJoinClient{id, c})
			}
		}
	}
	peerJoinIDs = current
	return active
}

// ListPeerJoins reports the live siblings under each available parent. If at
// least one parent answers, other parents' failures do not hide that view.
func ListPeerJoins(ctx context.Context) ([]PeerJoin, error) {
	clients := activePeerClients()
	joins := make([]PeerJoin, 0, len(clients))
	var lastErr error
	for _, entry := range clients {
		list, err := entry.client.peerList(ctx)
		if err != nil {
			lastErr = err
			continue
		}
		joins = append(joins, PeerJoin{Join: entry.id, PeerList: list})
	}
	if len(joins) == 0 && lastErr != nil {
		return nil, lastErr
	}
	slices.SortFunc(joins, func(a, b PeerJoin) int {
		if n := strings.Compare(a.Relay, b.Relay); n != 0 {
			return n
		}
		return strings.Compare(a.Join, b.Join)
	})
	return joins, nil
}

func selectPeerClient(ctx context.Context, selector string) (*Client, error) {
	clients := activePeerClients()
	if len(clients) == 0 {
		return nil, errors.New("no active swarm joins")
	}
	selector = strings.TrimSpace(selector)
	if selector == "" {
		if len(clients) != 1 {
			return nil, errors.New("several swarm joins are active; choose a relay name or join selector from swarm_peers")
		}
		return clients[0].client, nil
	}
	if strings.HasPrefix(selector, "join:") {
		for _, entry := range clients {
			if entry.id == selector {
				return entry.client, nil
			}
		}
		return nil, errors.New("no active swarm join with that selector")
	}
	var match *Client
	for _, entry := range clients {
		list, err := entry.client.peerList(ctx)
		if err != nil {
			// An unreachable parent might report the same name. Avoid routing a
			// message by name unless it identifies exactly one available join.
			return nil, errors.New("could not resolve relay name; use a join selector from swarm_peers")
		}
		if list.Relay != selector {
			continue
		}
		if match != nil {
			return nil, errors.New("several swarm joins use that relay name; use a join selector from swarm_peers")
		}
		match = entry.client
	}
	if match == nil {
		return nil, errors.New("no active swarm join with that relay name")
	}
	return match, nil
}

// SendPeerMessage queues plain text on the selected sibling's active lease.
func SendPeerMessage(ctx context.Context, relay string, in PeerSendRequest) error {
	if err := in.Validate(); err != nil {
		return err
	}
	c, err := selectPeerClient(ctx, relay)
	if err != nil {
		return err
	}
	if c.Name() == in.To {
		return errors.New("choose a sibling, not this node")
	}
	var out PeerSendResponse
	if err := c.peerRequest(ctx, http.MethodPost, PeerMessagePath, in, &out); err != nil {
		return err
	}
	if !out.Sent {
		return errors.New("relay did not confirm delivery to the inbox")
	}
	return nil
}

// ReadPeerInbox drains only this node's inbox on the selected parent.
func ReadPeerInbox(ctx context.Context, relay string) (PeerInbox, error) {
	c, err := selectPeerClient(ctx, relay)
	if err != nil {
		return PeerInbox{}, err
	}
	var out PeerInbox
	if err := c.peerRequest(ctx, http.MethodPost, PeerInboxPath, nil, &out); err != nil {
		return PeerInbox{}, err
	}
	if out.Messages == nil {
		out.Messages = []PeerMessage{}
	}
	return out, nil
}

func (c *Client) peerList(ctx context.Context) (PeerList, error) {
	var out PeerList
	if err := c.peerRequest(ctx, http.MethodGet, PeerListPath, nil, &out); err != nil {
		return PeerList{}, err
	}
	if !ValidPeerRelayName(out.Relay) {
		return PeerList{}, errors.New("relay did not report a valid name")
	}
	for _, peer := range out.Peers {
		if ValidateRoute(peer.Name) != nil || (peer.Kind != KindAgent && peer.Kind != KindRelay) {
			return PeerList{}, errors.New("relay reported an invalid peer")
		}
	}
	if out.Peers == nil {
		out.Peers = []Peer{}
	}
	return out, nil
}

func (c *Client) peerRequest(ctx context.Context, method, path string, in, out any) error {
	c.mu.Lock()
	secret, online := c.leaseSecret, c.online && !c.yielding
	c.mu.Unlock()
	if !online || secret == "" {
		return errors.New("swarm join is not active")
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	timeout := peerRequestTimeout
	if path == PeerEvalPath {
		timeout += EvalMaxSeconds * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.opts.RelayURL+path, body)
	if err != nil {
		return errors.New("could not construct relay request")
	}
	req.Header.Set(PeerNodeHeader, c.Name())
	req.Header.Set("Authorization", "Bearer "+secret)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// Use the join's HTTP client and transport settings, without mutating that
	// client or allowing any redirect to forward a lease credential.
	hc := *c.hc
	if path == PeerEvalPath {
		hc.Timeout = timeout
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not reach the parent relay")
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return errors.New("relay did not accept the active lease")
	case http.StatusForbidden:
		return errors.New("the relay or target agent denied this peer request")
	case http.StatusNotFound:
		return errors.New("relay peer route or live sibling not found")
	case http.StatusTooManyRequests:
		if path == PeerMessagePath {
			return errors.New("recipient inbox is full")
		}
		return errors.New("peer request rate limited (HTTP 429)")
	default:
		return fmt.Errorf("relay peer request returned HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, PeerReplyLimit+1))
	if err != nil || len(raw) > PeerReplyLimit || json.Unmarshal(raw, out) != nil {
		return errors.New("invalid or oversized relay peer reply")
	}
	return nil
}
