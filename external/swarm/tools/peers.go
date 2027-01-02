//go:build swarm

package swarmtools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func peersTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        "swarm_peers",
			Description: "List active joins and live routes to siblings and agents below this tier. Pass join and an agent path such as lower/leaf to swarm_dispatch for scripts. Only direct sibling agents accept swarm_message. No URLs or credentials are returned.",
			InputSchema: peerArgs(nil),
		},
		ReadOnly: true,
		Execute: func(ctx context.Context, args string, _ *tooling.Env) (string, error) {
			if err := decodePeerArgs(args, &struct{}{}); err != nil {
				return "", err
			}
			joins, err := swarm.ListPeerJoins(ctx)
			if err != nil {
				return "", err
			}
			return peerResult(struct {
				Joins []swarm.PeerJoin `json:"joins"`
			}{joins})
		},
	}
}

func peerRelayProperty() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": "Parent relay name or join selector from swarm_peers, never a URL. May be omitted only when there is one active join.",
	}
}

func peerArgs(properties map[string]any) map[string]any {
	args := map[string]any{"type": "object", "additionalProperties": false}
	if properties != nil {
		args["properties"] = properties
	}
	return args
}

func decodePeerArgs(args string, out any) error {
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	if !strings.HasPrefix(strings.TrimSpace(args), "{") {
		return errors.New("expected a JSON object")
	}
	dec := json.NewDecoder(strings.NewReader(args))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid peer tool arguments")
	}
	return nil
}

func peerResult(value any) (string, error) {
	out, err := json.Marshal(value)
	return string(out), err
}
