package agent

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func subagentProjectCWD(primary string, group workspace.Group, name string) (string, error) {
	if name == "main" {
		return primary, nil
	}
	names := rules.WorkspaceDisplayNames(primary, group)
	primaryMatch := name == names["main"]
	var selected *workspace.Folder
	for i := range group.Folders {
		folder := &group.Folders[i]
		if folder.Name != name && names[strings.ToLower(folder.Name)] != name {
			continue
		}
		if selected != nil || primaryMatch {
			return "", fmt.Errorf("spawn_agent: project %q is ambiguous", name)
		}
		selected = folder
	}
	if primaryMatch {
		return primary, nil
	}
	if selected == nil || selected.Access != "workspace" || !filepath.IsAbs(selected.Path) || strings.TrimSpace(selected.Path) != selected.Path {
		return "", fmt.Errorf("spawn_agent: project %q is not an attached workspace project", name)
	}
	return filepath.Clean(selected.Path), nil
}

func (a *Agent) projectMCPNames(names []string, mode string) []string {
	out := make([]string, 0, len(names))
	st := sessionStatePtr(a.state)
	if st == nil || !a.modeAllowsMCP(mode) {
		return out
	}
	for _, name := range names {
		server, tool, ok := strings.Cut(name, "__")
		if !ok || server == "" || tool == "" || strings.Contains(tool, "__") || strings.TrimSpace(name) != name {
			continue
		}
		if !a.subagentAllows(name) || !toolsetAllows(a.activeToolset(), name) || !st.GetTurnRestriction().Allows(name) {
			continue
		}
		out = append(out, name)
	}
	return out
}
