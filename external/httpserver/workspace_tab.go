//go:build http

package httpserver

import (
	"regexp"
	"slices"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type workspaceTabRequest struct {
	Owner  string   `json:"owner"`
	SHA256 string   `json:"sha256"`
	ID     string   `json:"id"`
	Tools  []string `json:"tools"`
}

var tabID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var tabTool = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,256}$`)

func (t workspaceTabRequest) resolve(home string) *session.WorkspaceTab {
	if !tabID.MatchString(t.ID) || len(t.Tools) > 256 {
		return nil
	}
	seen := map[string]bool{}
	for _, name := range t.Tools {
		if !tabTool.MatchString(name) || seen[name] {
			return nil
		}
		seen[name] = true
	}
	e, ok := extensions.FindEnabledEntry(home, t.Owner)
	if !ok || e.API != 4 || e.SHA256 != t.SHA256 || e.UI.Entry == "" {
		return nil
	}
	for _, scope := range []string{"ui.page", "workspace.switch", "sessions.read"} {
		if !slices.Contains(e.Permissions, scope) {
			return nil
		}
	}
	return &session.WorkspaceTab{Key: e.ID + "/" + t.ID, Tools: t.Tools}
}
