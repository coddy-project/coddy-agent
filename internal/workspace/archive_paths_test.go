package workspace

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
)

func TestSavedPrimaryPathsRejectsForgedHint(t *testing.T) {
	home, cwd, forged := t.TempDir(), t.TempDir(), t.TempDir()
	if err := Save(home, cwd, Group{Name: "project"}); err != nil {
		t.Fatal(err)
	}
	group, err := LoadForEdit(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	groups, hint, err := FindGroupsByName(home, "project")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].ID != group.ID || hint != mcp.TrustWorkspace(cwd) {
		t.Fatalf("groups = %#v, hint = %q", groups, hint)
	}
	path, err := groupPath(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	record["_primaryPath"] = forged
	data, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, hint, err = FindGroupsByName(home, "project")
	if err != nil {
		t.Fatal(err)
	}
	if hint != "" {
		t.Fatalf("accepted forged hint: %q", hint)
	}
}
