//go:build http

package httpserver

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/product"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// coddyInfoGet says which build serves this API and on which machine. The web
// UI shows the version in the start screen's footer, for the server the page
// is talking to - the local one, a remote or a node through a relay - and
// names the machine the page runs on by its host name on the swarm map, where
// the connection to a relay starts.
//
// It also names the permission mode a new session starts under: the one
// chosen last on any surface (session.Manager.DefaultPermissionMode, ask
// until one is chosen), the configuredPermissionMode of every settings
// snapshot. The start
// screen has no session to read a snapshot from, yet its permission chip has
// to show the mode the first turn will run under, and a mode picked there is
// sent with the first message only when it differs from this one. A session
// switched anywhere moves it, and the client hears of that through the
// snapshot event: session_settings carries it.
func (s *Server) coddyInfoGet(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	permissionMode := config.PermModeAsk
	if s.mgr != nil {
		permissionMode = s.mgr.DefaultPermissionMode()
	} else if cfg := s.activeCfg(); cfg != nil {
		permissionMode = cfg.Tools.ResolvedPermMode()
	}
	// The toolsets[] presets by name: a start screen, which has no session
	// snapshot yet, offers a toolset selector only while there is one.
	toolsets := []string{}
	if cfg := s.activeCfg(); cfg != nil {
		toolsets = append(toolsets, cfg.ToolsetNames()...)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	answer := map[string]interface{}{
		"object":         "coddy.info",
		"version":        version.Get(),
		"hostname":       host,
		"permissionMode": permissionMode,
		"toolsets":       toolsets,
		"capabilities":   s.nodeCapabilities(r),
		"extension_features": []string{
			"workspace.tabs.v1", "api.methods.v1", "assets.bytes", "backend.wazero", "tools.v1", "modes.v1", "commands.v1", "mentions.v1", "prompt.context", "events.v1", "host.llm", "channels.telnet", "schedules.wasm", "events.sessions", "sessions.actions", "tools.call", "questions.v1", "messages.transform",
		},
	}
	// Whether this home records usage at all. The rail asks before any
	// statistics route, so the page it offers is one the server would answer.
	if s.mgr != nil && strings.TrimSpace(s.mgr.Cfg().Paths.Home) != "" {
		answer["statistics"] = s.mgr.Statistics().Collecting()
	}
	// The deployment's UI defaults, only while the variables name them: the
	// theme a fresh browser opens on and the gallery file it shows until the
	// person picks a background of their own.
	ui := map[string]string{}
	if cfg := s.activeCfg(); cfg != nil {
		if p, ok := product.ForHome(cfg.Paths.Home); ok {
			answer["product"] = p
			if p.Branding.Theme != "" {
				ui["theme"] = p.Branding.Theme
			}
		}
	}
	if theme := strings.TrimSpace(os.Getenv(config.UIThemeEnvVar)); theme != "" {
		ui["theme"] = theme
	}
	if wallpaper := strings.TrimSpace(os.Getenv(config.UIWallpaperEnvVar)); wallpaper != "" {
		ui["wallpaper"] = wallpaper
	}
	if len(ui) > 0 {
		answer["ui"] = ui
	}
	_ = json.NewEncoder(w).Encode(answer)
}
