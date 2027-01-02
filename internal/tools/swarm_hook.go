//go:build swarm

package tools

import (
	"github.com/EvilFreelancer/coddy-agent/external/swarm/tools"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func registerSwarmTools(r *Registry, cfg *config.Config) {
	swarmtools.RegisterTools(r.Register, cfg)
}
