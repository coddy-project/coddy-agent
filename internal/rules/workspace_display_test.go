package rules

import (
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceDisplayGroupNamesAndDependencies(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "primary")
	extra := filepath.Join(root, "actual")
	group := workspace.Group{Folders: []workspace.Folder{{Name: "alias", Path: extra, DependsOn: []string{"main"}}}, DependsOn: []string{"alias"}}
	name, displayed := WorkspaceDisplayGroup(primary, group)
	if name != "primary" || displayed.Folders[0].Name != "actual" || displayed.DependsOn[0] != "actual" || displayed.Folders[0].DependsOn[0] != "primary" {
		t.Fatalf("unexpected display mapping: %q, %#v", name, displayed)
	}
	if group.Folders[0].Name != "alias" || group.Folders[0].DependsOn[0] != "main" || group.DependsOn[0] != "alias" {
		t.Fatalf("stored group was mutated: %#v", group)
	}
	group.Folders[0].Name = "primary"
	name, displayed = WorkspaceDisplayGroup(primary, group)
	if name != filepath.ToSlash(primary) || displayed.Folders[0].Name != "actual" {
		t.Fatalf("alias collision was not disambiguated: %q, %#v", name, displayed)
	}
}
