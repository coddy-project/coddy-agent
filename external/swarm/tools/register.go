//go:build swarm

// Package swarmtools lets agents reach mounted workers and joined peers.
package swarmtools

import (
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func RegisterTools(register func(*tooling.Tool), cfg *config.Config) {
	if cfg == nil {
		return
	}
	c := clients{local: cfg.Swarm.Enabled, joined: len(cfg.Swarm.Join) != 0 && !cfg.Swarm.Enabled}
	if c.joined {
		register(peersTool())
		register(peerMessageTool())
		register(peerInboxTool())
	}
	for _, remote := range cfg.HTTPServer.Remotes {
		// A pairing token only permits joining. Never use it to start work.
		if strings.TrimSpace(remote.Token) != "" || remote.TokenRef != "" {
			c.remotes = append(c.remotes, remote)
		}
	}
	if c.local || len(c.remotes) > 0 {
		register(nodesTool(c))
	}
	if c.local || c.joined || len(c.remotes) > 0 {
		register(dispatchTool(c))
	}
}

type clients struct {
	local   bool
	joined  bool
	remotes []config.HTTPRemote
}

func (c clients) relayProperty() map[string]any {
	names := make([]string, 0, len(c.remotes))
	for _, remote := range c.remotes {
		names = append(names, remote.Name)
	}
	return map[string]any{
		"type":        "string",
		"description": "Configured remote name, never a URL or token. Omit for this process's relay. Configured remotes to check: " + strings.Join(names, ", "),
	}
}
