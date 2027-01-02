//go:build swarm

package swarmtools

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func nodesTool(c clients) *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        "swarm_nodes",
			Description: "List reachable routes, node kinds and online state before delegating with swarm_dispatch. A route like inner/west identifies a worker behind a second relay.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"relay": c.relayProperty()}},
		},
		ReadOnly: true,
		Execute: func(ctx context.Context, args string, _ *tooling.Env) (string, error) {
			var in struct{ Relay string }
			if err := json.Unmarshal([]byte(args), &in); err != nil {
				return "", err
			}
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			r, err := c.connect(ctx, in.Relay)
			if err != nil {
				return "", err
			}
			var topo struct {
				Nodes []struct {
					UUID, Kind string
					Online     bool
				}
				Routes   map[string]struct{ Path []string }
				Warnings []string
			}
			if err := r.request(ctx, "/swarm/topology", nil, "", &topo); err != nil {
				return "", err
			}
			type node struct {
				Node   string `json:"node"`
				Kind   string `json:"kind"`
				Online bool   `json:"online"`
			}
			nodes := make([]node, 0, len(topo.Nodes))
			for _, n := range topo.Nodes {
				if path := topo.Routes[n.UUID].Path; len(path) > 0 {
					nodes = append(nodes, node{strings.Join(path, "/"), n.Kind, n.Online})
				}
			}
			sort.Slice(nodes, func(i, j int) bool { return nodes[i].Node < nodes[j].Node })
			out, err := json.Marshal(map[string]any{"nodes": nodes, "warnings": topo.Warnings, "can_target_relay": r.agent})
			return string(out), err
		},
	}
}
