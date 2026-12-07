//go:build http

package httpserver

import (
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const ownedByCoddySession = "coddy"

// httpModelListed reports whether sel is accepted as POST /v1 model (profile or configured completion ref).
func httpModelListed(cfg *config.Config, sel string) bool {
	if cfg == nil {
		return false
	}
	if session.IsValidMode(sel) {
		return true
	}
	if cfg.FindModelEntry(sel) != nil {
		return true
	}
	if strings.Contains(sel, "/") {
		_, ok := extensions.FindMode(cfg.Paths.Home, sel)
		return ok
	}
	return false
}

// httpModelIsCoddyProfile reports whether sel names a session mode rather than
// a provider/model backend selector. A caller handling a live config passes it:
// custom mode ids and model refs both may contain a slash.
func httpModelIsCoddyProfile(sel string, configs ...*config.Config) bool {
	if session.IsValidMode(sel) {
		return true
	}
	if len(configs) == 0 || configs[0] == nil || configs[0].FindModelEntry(sel) != nil {
		return false
	}
	_, ok := extensions.FindMode(configs[0].Paths.Home, sel)
	return ok
}

func (s *Server) httpModelIsCoddyProfile(sel string) bool {
	return httpModelIsCoddyProfile(sel, s.activeCfg())
}
