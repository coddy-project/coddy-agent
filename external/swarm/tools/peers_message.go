//go:build swarm

package swarmtools

import (
	"context"
	"errors"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func peerMessageTool() *tooling.Tool {
	args := peerArgs(map[string]any{
		"relay":   peerRelayProperty(),
		"to":      map[string]any{"type": "string", "description": "One direct sibling name from swarm_peers, not a path."},
		"message": map[string]any{"type": "string", "description": "Plain text of at most 2048 UTF-8 bytes."},
	})
	args["required"] = []any{"to", "message"}
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        "swarm_message",
			Description: "Queue a plain text message in a direct sibling's relay inbox. Send only what the user wants shared with that peer. This never starts a session, executes a command, or invokes the recipient's tools.",
			InputSchema: args,
		},
		RequiresPermission: true,
		Execute: func(ctx context.Context, args string, env *tooling.Env) (string, error) {
			if env != nil && (env.SubagentDepth > 0 || env.Confined) {
				return "", errors.New("cannot send a swarm message from a child or confined workspace")
			}
			var in struct {
				Relay string `json:"relay"`
				swarm.PeerSendRequest
			}
			if err := decodePeerArgs(args, &in); err != nil {
				return "", err
			}
			if err := swarm.SendPeerMessage(ctx, in.Relay, in.PeerSendRequest); err != nil {
				return "", err
			}
			return peerResult(swarm.PeerSendResponse{Sent: true})
		},
	}
}
