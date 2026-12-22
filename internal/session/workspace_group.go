package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// UseSavedWorkspaceGroup opts new local sessions into the operator's saved
// definition.
func (m *Manager) UseSavedWorkspaceGroup(on bool) { m.useSavedGroup.Store(on) }

func (m *Manager) newWorkspaceGroup(cwd string) (*workspace.Group, error) {
	if !m.useSavedGroup.Load() {
		return nil, nil
	}
	g, err := workspace.LoadForEdit(m.activeCfg().Paths.Home, cwd)
	if err != nil {
		return nil, err
	}
	if g.Revision == "" {
		return nil, fmt.Errorf("no saved workspace group for %s", cwd)
	}
	resolved, err := workspace.Resolve(cwd, g)
	if err != nil {
		return nil, err
	}
	resolved.Name = workspaceGroupName(cwd, resolved.Name)
	resolved.ID = workspace.ProjectID(cwd, g)
	return &resolved, nil
}

// ApplyWorkspaceGroup freezes effective roots separately from ACP editor
// roots. Do not start a conversation while a branch is being resolved.
func (m *Manager) ApplyWorkspaceGroup(ctx context.Context, st *State, g workspace.Group) error {
	ctx, finish, err := m.BeginSessionWork(ctx, st.ID)
	if err != nil {
		return err
	}
	defer finish()
	if err = m.admissible(st.ID, st); err != nil {
		return err
	}
	if len(st.GetMessages()) != 0 {
		return ErrSessionTurnBusy
	}
	old := st.groupSnapshot()
	var next *workspace.Group
	if g.Revision != "" {
		if g.ID == "" {
			return fmt.Errorf("linked workspace group requires an ID")
		}
		id := g.ID
		g, err = workspace.LoadForEdit(m.activeCfg().Paths.Home, st.GetCWD())
		if err != nil {
			return err
		}
		if g.ID != id {
			return fmt.Errorf("saved workspace group not found")
		}
	}
	if len(g.Folders) > 0 || g.Name != "" || g.Revision != "" {
		resolved, err := workspace.Resolve(st.GetCWD(), g)
		if err != nil {
			return err
		}
		cwd := st.GetCWD()
		resolved.Name = workspaceGroupName(cwd, resolved.Name)
		if g.Revision != "" {
			resolved.ID = workspace.ProjectID(cwd, g)
		} else {
			resolved.ID = workspace.Identity(cwd, resolved.Name)
		}
		next = &resolved
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	st.setGroupSnapshot(next)
	if m.store != nil && !st.bundleDeferred.Load() {
		if err = m.store.Save(st); err != nil {
			st.setGroupSnapshot(old)
			return fmt.Errorf("save workspace group: %w", err)
		}
	}
	return nil
}

// refreshWorkspaceGroup runs under the session turn lock before prompt setup.
func (m *Manager) refreshWorkspaceGroup(st *State) error {
	old := st.groupSnapshot()
	if old == nil || st.Subagent() != nil {
		return nil
	}
	if old.ID == "" && old.Name == "" && len(old.Folders) == 0 {
		return nil
	}
	cwd := st.GetCWD()
	id := workspace.ProjectID(cwd, *old)
	g, found, err := workspace.LoadShared(m.activeCfg().Paths.Home, cwd, id)
	if err != nil {
		return fmt.Errorf("load saved workspace group: %w", err)
	}
	// Forgetting or replacing a project leaves the last effective snapshot
	// attached to the chat. A different ID must never grant it new access.
	if !found || g.Revision == old.Revision {
		return nil
	}
	resolved, err := workspace.Resolve(cwd, g)
	if err != nil {
		return fmt.Errorf("resolve saved workspace group: %w", err)
	}
	resolved.Name = workspaceGroupName(cwd, resolved.Name)
	resolved.ID = workspace.ProjectID(cwd, g)
	st.setGroupSnapshot(&resolved)
	if m.store != nil && !st.bundleDeferred.Load() {
		if err := m.store.Save(st); err != nil {
			st.setGroupSnapshot(old)
			return fmt.Errorf("save workspace group: %w", err)
		}
	}
	return nil
}

func workspaceGroupName(cwd, name string) string {
	if name != "" {
		return name
	}
	if cwd == "" {
		return ""
	}
	return filepath.Base(filepath.Clean(cwd))
}

// Published snapshots are immutable. Only public readers need a deep copy.
func (s *State) setGroupSnapshot(g *workspace.Group) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspaceGroup = g
}

func (s *State) groupSnapshot() *workspace.Group {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.workspaceGroup
}

// A materialized path is canonical. A missing checkout or a new link in
// its place is not the directory the operator authorized.
func groupPathAvailable(path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (s *State) WorkspaceGroup() workspace.Group {
	snapshot := s.groupSnapshot()
	if snapshot == nil {
		return workspace.Group{}
	}
	g := *snapshot
	g.Folders = slices.Clone(g.Folders)
	g.DependsOn = slices.Clone(g.DependsOn)
	for i := range g.Folders {
		g.Folders[i].DependsOn = slices.Clone(g.Folders[i].DependsOn)
		g.Folders[i].MCPTools = slices.Clone(g.Folders[i].MCPTools)
		if !groupPathAvailable(g.Folders[i].Path) {
			g.Folders[i].Instructions = "off"
			g.Folders[i].MCPTools = nil
			if g.Folders[i].Access == "workspace" {
				g.Folders[i].Access = "instructions"
			}
		}
	}
	return g
}

// A command or a delegated agent could write anywhere, regardless of cwd.
// A read-only folder therefore narrows the whole turn, never just path tools.
func groupRestriction(g *workspace.Group, r *TurnRestriction) *TurnRestriction {
	if !hasReadOnlyFolder(g) {
		return r
	}
	out := &TurnRestriction{AllowedTools: []string{}, ConfineToWorkspace: true, Note: "This workspace group limits the session to reading files."}
	if r != nil {
		out.AskAlways = r.AskAlways
	}
	for _, name := range []string{"read", "glob", "grep", "print_tree"} {
		if r.Allows(name) {
			out.AllowedTools = append(out.AllowedTools, name)
		}
	}
	return out
}

func hasReadOnlyFolder(g *workspace.Group) bool {
	return g != nil && slices.ContainsFunc(g.Folders, func(f workspace.Folder) bool { return f.Access == "read_only" })
}

func (s *State) ReadOnlyWorkspaceGroup() bool { return hasReadOnlyFolder(s.groupSnapshot()) }

// A project's server selection survives both full and single-server reloads.
func allowsProjectServer(tools []string, srv mcp.ManagedServer) bool {
	return tools == nil || srv.Origin == mcp.OriginProject && slices.ContainsFunc(tools, func(tool string) bool {
		server, _, ok := strings.Cut(tool, "__")
		return ok && server == srv.Config.Name
	})
}

func (s *State) projectMCPSelection() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.subagent == nil {
		return nil
	}
	return s.subagent.ProjectMCPTools
}

func (m *Manager) dialSessionConfigured(ctx context.Context, cfg *config.Config, st *State) ([]mcpDialResult, []mcpHeldServer) {
	tools := st.projectMCPSelection()
	cwd := st.GetCWD()
	if tools == nil {
		return m.dialConfigured(ctx, cfg, cwd)
	}
	targets, held := m.configuredTargets(cfg, cwd)
	targets = slices.DeleteFunc(targets, func(t mcpDialTarget) bool { return !allowsProjectServer(tools, t.Server) })
	held = slices.DeleteFunc(held, func(h mcpHeldServer) bool { return !allowsProjectServer(tools, h.Server) })
	return m.dialTargets(ctx, cwd, targets, held)
}
