package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
)

// ForgetVerifiedCopy removes only the saved definition. Verify must check
// copy ownership and must not mutate the registry or acquire its write lock.
func ForgetVerifiedCopy(home, id, revision string, verify func(string, Group) error) error {
	if id == "" || revision == "" || verify == nil {
		return &RevisionConflict{}
	}
	cwd, _, err := LookupProject(home, id, "")
	if err != nil {
		return err
	}
	path, err := groupPath(home, cwd)
	if err != nil {
		return err
	}
	return withGroupWriteLock(path, func() error {
		current, data, err := readGroup(path)
		if err != nil {
			return err
		}
		if data == nil || current.ID != id || current.Revision != revision {
			return &RevisionConflict{}
		}
		resolved, err := directory(cwd)
		if err != nil {
			return err
		}
		if resolved != filepath.Clean(cwd) {
			return &RevisionConflict{}
		}
		if err := validateSavedPaths(current); err != nil {
			return err
		}
		if err := verify(cwd, current); err != nil {
			return err
		}
		return os.Remove(path)
	})
}

// VisitProjectReferences projects saved definitions in one registry scan. The
// primary path is empty unless it is bound to the record's storage key. A
// legacy record can still contribute its saved secondary folders.
func VisitProjectReferences(ctx context.Context, home string, visit func(id, cwd string, g Group)) error {
	return visitGroupRecords(ctx, home, func(name, key string, data []byte) error {
		var record struct {
			Group
			PrimaryPath string `json:"_primaryPath"`
		}
		if err := json.Unmarshal(data, &record); err != nil {
			return fmt.Errorf("workspace group %s: %w", name, err)
		}
		g := record.Group
		if g.Name == "" {
			return nil
		}
		id := g.ID
		if id == "" || g.Revision == "" {
			id = identityFromKey(key, g.Name)
		}
		cwd := record.PrimaryPath
		path, err := groupPath(home, cwd)
		if !filepath.IsAbs(cwd) || err != nil || filepath.Base(path) != name {
			cwd = ""
		} else {
			cwd = mcp.TrustWorkspace(cwd)
			g = groupForEdit(cwd, g, data)
		}
		visit(id, cwd, g)
		return nil
	})
}
