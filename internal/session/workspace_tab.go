package session

import (
	"context"
	"fmt"
	"slices"
)

// WorkspaceTab is a snapshot taken when the chat starts. An omitted tool
// list follows the host, while [] must still mean no tools after a restart.
type WorkspaceTab struct {
	Key   string   `json:"key"`
	Tools []string `json:"tools"`
}

func (s *State) WorkspaceTab() *WorkspaceTab {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.workspaceTab == nil {
		return nil
	}
	return &WorkspaceTab{Key: s.workspaceTab.Key, Tools: slices.Clone(s.workspaceTab.Tools)}
}

func (s *State) restoreWorkspaceTab(tab *WorkspaceTab) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspaceTab = tab
}

func (m *Manager) BindWorkspaceTab(ctx context.Context, st *State, dir string, tab WorkspaceTab) error {
	ctx, finish, err := m.BeginSessionWork(ctx, st.ID)
	if err != nil {
		return err
	}
	defer finish()
	if err = m.admissible(st.ID, st); err != nil {
		return err
	}
	if len(st.GetMessages()) != 0 || st.WorkspaceTab() != nil || !SameWorkspacePath(st.GetCWD(), dir) {
		return fmt.Errorf("workspace tab requires a new chat in its own folder")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	tab.Tools = slices.Clone(tab.Tools)
	st.restoreWorkspaceTab(&tab)
	if m.store != nil && !st.bundleDeferred.Load() {
		if err = m.store.Save(st); err != nil {
			st.restoreWorkspaceTab(nil)
			return fmt.Errorf("save workspace tab: %w", err)
		}
	}
	return nil
}

func tabRestriction(tab *WorkspaceTab, r *TurnRestriction) *TurnRestriction {
	if tab == nil || tab.Tools == nil {
		return r
	}
	var out TurnRestriction
	if r != nil {
		out = *r
	}
	if out.Note == "" {
		out.Note = "This tool is unavailable in the current workspace tab."
	}
	out.AllowedTools = make([]string, 0, len(tab.Tools))
	for _, name := range tab.Tools {
		if r.Allows(name) {
			out.AllowedTools = append(out.AllowedTools, name)
		}
	}
	return &out
}
