package workspace

import "strings"

// Group describes a primary project and its additional folders.
type Group struct {
	ID          string   `json:"id,omitempty" yaml:"-"`
	Revision    string   `json:"revision,omitempty" yaml:"-"`
	Name        string   `json:"name" yaml:"name"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	DependsOn   []string `json:"dependsOn,omitempty" yaml:"dependsOn,omitempty"`
	Folders     []Folder `json:"folders,omitempty" yaml:"folders,omitempty"`
}

// IsBound reports whether a session snapshot identifies a project. Legacy
// multi-folder snapshots can predate IDs; a primary-only binding has both.
func (g Group) IsBound() bool {
	return len(g.Folders) > 0 || (g.ID != "" && strings.TrimSpace(g.Name) != "")
}

// Folder describes an additional project folder.
type Folder struct {
	Name         string   `json:"name" yaml:"name"`
	Description  string   `json:"description,omitempty" yaml:"description,omitempty"`
	Path         string   `json:"path" yaml:"path"`
	MCPTools     []string `json:"mcpTools,omitempty" yaml:"mcpTools,omitempty"`
	Branch       string   `json:"branch,omitempty" yaml:"branch,omitempty"`
	Access       string   `json:"access,omitempty" yaml:"access,omitempty"`
	Instructions string   `json:"instructions,omitempty" yaml:"instructions,omitempty"`
	DependsOn    []string `json:"dependsOn,omitempty" yaml:"dependsOn,omitempty"`
}
