package swarm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

const (
	EvalPath         = "/coddy/swarm/evals"
	PeerEvalPath     = "/swarm/peers/evals"
	EvalMaxCodeBytes = 64 << 10
	EvalMaxSeconds   = 60
)

// ValidateRoute accepts only downward paths of registered names, never URLs.
func ValidateRoute(route string) error {
	if strings.Count(route, "/") >= config.SwarmMaxHops {
		return errors.New("too many relay hops")
	}
	for name := range strings.SplitSeq(route, "/") {
		if err := ValidateNodeName(name); err != nil {
			return err
		}
	}
	return nil
}

type EvalRequest struct {
	Code           string `json:"code"`
	TimeoutSeconds *int   `json:"timeout_seconds,omitempty"`
}

func (r EvalRequest) Validate() error {
	if strings.TrimSpace(r.Code) == "" || len(r.Code) > EvalMaxCodeBytes || !utf8.ValidString(r.Code) {
		return errors.New("provide nonblank JavaScript of at most 65536 bytes")
	}
	if n := r.TimeoutSeconds; n != nil && (*n < 1 || *n > EvalMaxSeconds) {
		return errors.New("remote timeout_seconds must be between 1 and 60")
	}
	return nil
}

type PeerEvalRequest struct {
	To string `json:"to"`
	EvalRequest
}

type EvalResponse struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// DecodeDispatchObject accepts exact, unique keys matching the confirmation
// UI. On success fields holds the optional keys that were not supplied.
func DecodeDispatchObject(raw []byte, fields map[string]any) error {
	if !utf8.Valid(raw) {
		return errors.New("invalid UTF-8 in dispatch object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return errors.New("expected a dispatch object")
	}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil {
			return errors.New("unknown or duplicate dispatch field")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil || bytes.Equal(value, []byte("null")) {
			return errors.New("invalid dispatch field")
		}
		if err := json.Unmarshal(value, fields[name]); err != nil {
			return err
		}
		delete(fields, name)
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after dispatch object")
	}
	return nil
}

// DecodeEvalRequest decodes a bounded body. Only relays may receive a route;
// the final agent accepts code and a deadline, not another destination.
func DecodeEvalRequest(r io.Reader, routed bool) (PeerEvalRequest, error) {
	var in PeerEvalRequest
	data, err := io.ReadAll(r)
	if err != nil {
		return in, err
	}
	fields := map[string]any{"code": &in.Code, "timeout_seconds": &in.TimeoutSeconds}
	if routed {
		fields["to"] = &in.To
	}
	if err := DecodeDispatchObject(data, fields); err != nil {
		return in, err
	}
	if routed {
		if err := ValidateRoute(in.To); err != nil {
			return in, err
		}
	}
	return in, in.Validate()
}

// EvalPeerClient resolves once per batch. A detached script must never switch
// to another parent because a join changed between submission and execution.
func EvalPeerClient(ctx context.Context, selector string) (*Client, error) {
	if strings.TrimSpace(selector) == "" {
		return nil, errors.New("choose a join from swarm_peers")
	}
	return selectPeerClient(ctx, selector)
}

func (c *Client) EvalPeer(ctx context.Context, in PeerEvalRequest, out *EvalResponse) error {
	first, _, _ := strings.Cut(in.To, "/")
	if first == c.Name() || c.opts.Kind != KindAgent || ValidateRoute(in.To) != nil {
		return errors.New("choose a sibling or a descendant agent")
	}
	if err := in.Validate(); err != nil {
		return err
	}
	return c.peerRequest(ctx, http.MethodPost, PeerEvalPath, in, out)
}
