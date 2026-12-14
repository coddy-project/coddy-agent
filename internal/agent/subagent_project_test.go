package agent

import (
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestSubagentProjectNameCollisions(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "one", "shared")
	extra := filepath.Join(root, "two", "shared")
	group := workspace.Group{Folders: []workspace.Folder{{Name: "legacy", Path: extra, Access: "workspace"}}}
	for _, tc := range []struct{ name, want string }{
		{"main", primary}, {filepath.ToSlash(primary), primary}, {filepath.ToSlash(extra), extra}, {"legacy", extra},
	} {
		got, err := subagentProjectCWD(primary, group, tc.name)
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
	if _, err := subagentProjectCWD(primary, group, "shared"); err == nil {
		t.Fatal("ambiguous basename accepted")
	}
}

func TestSubagentProjectResolution(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "backend")
	group := workspace.Group{Folders: []workspace.Folder{{Name: "backend", Path: target, Access: "workspace"}, {Name: "docs", Path: filepath.Join(root, "docs"), Access: "reference"}}}
	for _, tc := range []struct {
		name, want string
		ok         bool
	}{
		{"main", root, true}, {"backend", target, true}, {"docs", "", false}, {"missing", "", false}, {target, "", false},
	} {
		got, err := subagentProjectCWD(root, group, tc.name)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q, ok=%v", tc.name, got, err, tc.want, tc.ok)
		}
	}
	group.Folders = append(group.Folders, workspace.Folder{Name: "backend", Path: target, Access: "workspace"})
	if _, err := subagentProjectCWD(root, group, "backend"); err == nil {
		t.Error("ambiguous name accepted")
	}
	group.Folders = []workspace.Folder{{Name: "relative", Path: "relative/path", Access: "workspace"}}
	if _, err := subagentProjectCWD(root, group, "relative"); err == nil {
		t.Error("relative path accepted")
	}
}
