package workspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const maxDefinitionBytes = 1 << 20

var ErrDefinitionTooLarge = errors.New("saved workspace project exceeds 1 MiB")

var groupWriteFallback sync.Mutex

type GroupIdentity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type GroupVersion struct {
	GroupIdentity
	Revision string `json:"revision"`
}

// RevisionConflict reports the current version, or nil if no record exists.
type RevisionConflict struct {
	Current *GroupVersion
}

func (*RevisionConflict) Error() string { return "saved workspace project has changed" }

// InvalidDefinition reports a group that could not be validated before saving.
type InvalidDefinition struct{ Err error }

func (e *InvalidDefinition) Error() string { return e.Err.Error() }

func (e *InvalidDefinition) Unwrap() error { return e.Err }

func identityFromKey(key, name string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + name))
	return hex.EncodeToString(sum[:])
}

// Identity returns the stable identity for a named snapshot of a primary workspace.
func Identity(cwd, name string) string {
	sum := sha256.Sum256([]byte(mcp.TrustWorkspace(cwd)))
	return identityFromKey(hex.EncodeToString(sum[:]), name)
}

// ProjectID returns the shared ID, or the identity of a legacy named snapshot.
func ProjectID(cwd string, g Group) string {
	if g.ID != "" {
		return g.ID
	}
	name := g.Name
	if name == "" && cwd != "" {
		name = filepath.Base(filepath.Clean(cwd))
	}
	return Identity(cwd, name)
}

// ListGroups reads only managed definitions, without inspecting their folders.
func ListGroups(home string) ([]GroupIdentity, error) {
	groups, _, err := listGroups(home, "", "")
	return groups, err
}

// FindGroupsByName returns matching identities and a trust-key-verified private path hint.
// The caller must validate the hint against LoadForEdit and the selected ID.
func FindGroupsByName(home, name string) ([]GroupIdentity, string, error) {
	if name == "" {
		return nil, "", fmt.Errorf("project name is required")
	}
	return listGroups(home, name, "")
}

// LookupProject reads a saved definition even if a folder has since gone
// missing. Inventory callers must check each root before opening it.
func LookupProject(home, id, path string) (string, Group, error) {
	if id == "" {
		return "", Group{}, os.ErrNotExist
	}
	if path == "" {
		_, hint, err := listGroups(home, "", id)
		if err != nil {
			return "", Group{}, err
		}
		path = hint
	}
	if !filepath.IsAbs(path) {
		return "", Group{}, os.ErrNotExist
	}
	path = mcp.TrustWorkspace(path)
	file, err := groupPath(home, path)
	if err != nil {
		return "", Group{}, err
	}
	g, data, err := readGroup(file)
	if err != nil {
		return "", Group{}, err
	}
	if data == nil || ProjectID(path, g) != id {
		return "", Group{}, os.ErrNotExist
	}
	return path, groupForEdit(path, g, data), nil
}

func listGroups(home, selected, selectedID string) ([]GroupIdentity, string, error) {
	var hint, hintKey string
	groups := []GroupIdentity{}
	err := visitGroupRecords(context.Background(), home, func(name, key string, data []byte) error {
		var group Group
		if err := json.Unmarshal(data, &group); err != nil {
			return fmt.Errorf("workspace group %s: %w", name, err)
		}
		if group.Name != "" && (selected == "" || group.Name == selected) {
			id := identityFromKey(key, group.Name)
			if group.Revision != "" && group.ID != "" {
				id = group.ID
			}
			if selectedID != "" && selectedID != id {
				return nil
			}
			if selected != "" || selectedID != "" {
				var record struct {
					PrimaryPath string `json:"_primaryPath"`
				}
				if json.Unmarshal(data, &record) == nil {
					hint, hintKey = record.PrimaryPath, name
				}
			}
			groups = append(groups, GroupIdentity{ID: id, Name: group.Name})
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Name != groups[j].Name {
			return groups[i].Name < groups[j].Name
		}
		return groups[i].ID < groups[j].ID
	})
	if selected != "" || selectedID != "" {
		if len(groups) != 1 || !filepath.IsAbs(hint) {
			hint = ""
		} else if path, err := groupPath(home, hint); err != nil || filepath.Base(path) != hintKey {
			hint = ""
		}
	}
	return groups, hint, nil
}

// visitGroupRecords reads each recognized registry record once.
func visitGroupRecords(ctx context.Context, home string, visit func(name, key string, data []byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Join(home, "workspace-groups")
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("workspace group store is not a directory")
	}
	root, err := os.OpenRoot(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	opened, err := d.Stat()
	if err != nil {
		_ = d.Close()
		return err
	}
	if !os.SameFile(info, opened) {
		_ = d.Close()
		return fmt.Errorf("workspace group store changed during lookup")
	}
	entries, err := d.ReadDir(-1)
	closeErr := d.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		key := strings.TrimSuffix(name, ".json")
		if len(key) != 64 || name != key+".json" {
			continue
		}
		if _, err := hex.DecodeString(key); err != nil || strings.ToLower(key) != key {
			continue
		}
		f, err := gitws.OpenRegularIn(root, name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("workspace group %s: %w", name, err)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxDefinitionBytes+1))
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if len(data) > maxDefinitionBytes {
			return fmt.Errorf("workspace group %s exceeds size limit", name)
		}
		if err := visit(name, key, data); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func groupPath(home, cwd string) (string, error) {
	if strings.TrimSpace(home) == "" || strings.TrimSpace(cwd) == "" {
		return "", fmt.Errorf("home and project path are required")
	}
	key := mcp.TrustWorkspace(cwd)
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(home, "workspace-groups", hex.EncodeToString(sum[:])+".json"), nil
}

// Save stores validated source paths without materializing branch worktrees.
func Save(home, cwd string, g Group) error {
	g.ID, g.Revision = "", ""
	g, err := Validate(cwd, g)
	if err != nil {
		return err
	}
	path, err := groupPath(home, cwd)
	if err != nil {
		return err
	}
	return withGroupWriteLock(path, func() error { return writeGroup(path, cwd, g) })
}

// SaveGuarded compares the revision and writes under the same project lock.
// An empty expected revision allows creation only; replacing always requires
// the current revision when a record already exists.
func SaveGuarded(home, cwd string, g Group, expectedRevision string, replace bool) (Group, error) {
	return saveGuarded(home, cwd, g, expectedRevision, replace, nil)
}

// CreateWithSessions assigns a fresh ID and revision to a new project before
// publishing its definition. A failed restore never replaces an existing one.
func CreateWithSessions(home, cwd string, g Group, prepare func(Group) error) (Group, error) {
	return saveGuarded(home, cwd, g, "", false, prepare)
}

func saveGuarded(home, cwd string, g Group, expectedRevision string, replace bool, prepare func(Group) error) (Group, error) {
	path, err := groupPath(home, cwd)
	if err != nil {
		return Group{}, err
	}
	var saved Group
	err = withGroupWriteLock(path, func() error {
		current, data, err := readGroup(path)
		if err != nil {
			return err
		}
		if data == nil && expectedRevision != "" {
			return &RevisionConflict{}
		}
		if data != nil {
			current = groupForEdit(cwd, current, data)
			if current.Revision != expectedRevision {
				return &RevisionConflict{Current: &GroupVersion{
					GroupIdentity: GroupIdentity{ID: current.ID, Name: current.Name},
					Revision:      current.Revision,
				}}
			}
		}
		g.ID, g.Revision = "", ""
		g, err = Validate(cwd, g)
		if err != nil {
			return &InvalidDefinition{Err: err}
		}
		g.ID = ProjectID(cwd, g)
		if data != nil {
			if !replace {
				g.ID = current.ID
			} else if g.ID == current.ID {
				g.ID = Identity(cwd, rand.Text())
			}
		}
		g.Revision = rand.Text()
		if prepare != nil {
			if err := prepare(g); err != nil {
				return err
			}
		}
		if err := writeGroup(path, cwd, g); err != nil {
			return err
		}
		saved = g
		return nil
	})
	return saved, err
}

func withGroupWriteLock(path string, write func() error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("workspace group store is not a directory")
	}
	if !platform.FileLockingAvailable {
		groupWriteFallback.Lock()
		defer groupWriteFallback.Unlock()
	}
	// An import checks names across primary folders before publishing its
	// definition. Keep the per-record lock too for older writers.
	release, err := platform.LockFile(filepath.Join(dir, ".projects.lock"))
	if err != nil {
		return err
	}
	defer release()
	unlock, err := platform.LockFile(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	return write()
}

func writeGroup(path, cwd string, g Group) error {
	data, err := json.MarshalIndent(struct {
		Group
		PrimaryPath string `json:"_primaryPath,omitempty"`
	}{g, mcp.TrustWorkspace(cwd)}, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > maxDefinitionBytes {
		return ErrDefinitionTooLarge
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".group-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err = tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Load reads only the operator's saved definition; an absent definition is empty.
func Load(home, cwd string) (Group, error) {
	return loadSavedGroup(home, cwd, false)
}

// LoadForEdit adds the current ID and revision to the saved definition. Legacy
// definitions receive a deterministic revision in this read view only.
func LoadForEdit(home, cwd string) (Group, error) {
	return loadSavedGroup(home, cwd, true)
}

func loadSavedGroup(home, cwd string, edit bool) (Group, error) {
	path, err := groupPath(home, cwd)
	if err != nil {
		return Group{}, err
	}
	g, data, err := readGroup(path)
	if err != nil || data == nil {
		return Group{}, err
	}
	if err := validateSavedPaths(g); err != nil {
		return Group{}, err
	}
	if edit {
		g = groupForEdit(cwd, g, data)
	}
	return g, nil
}

// LoadShared reads a current shared definition only for the supplied project
// ID; legacy or unrelated records do not trigger folder validation.
func LoadShared(home, cwd, id string) (Group, bool, error) {
	if id == "" {
		return Group{}, false, nil
	}
	path, err := groupPath(home, cwd)
	if err != nil {
		return Group{}, false, err
	}
	g, _, err := readGroup(path)
	if err != nil || g.Revision == "" || g.ID != id {
		return Group{}, false, err
	}
	if _, err := directory(cwd); err != nil {
		return Group{}, false, err
	}
	if err := validateSavedPaths(g); err != nil {
		return Group{}, false, err
	}
	return g, true, nil
}

func groupForEdit(cwd string, g Group, data []byte) Group {
	g.ID = ProjectID(cwd, g)
	if g.Revision == "" {
		sum := sha256.Sum256(data)
		g.Revision = hex.EncodeToString(sum[:])
	}
	return g
}

func readGroup(path string) (Group, []byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if os.IsNotExist(err) {
		return Group{}, nil, nil
	}
	if err != nil {
		return Group{}, nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := gitws.OpenRegularIn(root, filepath.Base(path))
	if os.IsNotExist(err) {
		return Group{}, nil, nil
	}
	if err != nil {
		return Group{}, nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxDefinitionBytes+1))
	if err != nil {
		return Group{}, nil, err
	}
	if len(data) > maxDefinitionBytes {
		return Group{}, nil, ErrDefinitionTooLarge
	}
	var g Group
	if err = json.Unmarshal(data, &g); err != nil {
		return Group{}, nil, err
	}
	if g.Revision == "" {
		g.ID = ""
	}
	return g, data, nil
}

func validateSavedPaths(g Group) error {
	for _, folder := range g.Folders {
		resolved, err := directory(folder.Path)
		if err != nil {
			return fmt.Errorf("saved folder %q: %w", folder.Name, err)
		}
		if !filepath.IsAbs(folder.Path) || filepath.Clean(folder.Path) != resolved {
			return fmt.Errorf("saved folder %q no longer resolves to its saved path %q", folder.Name, folder.Path)
		}
	}
	return nil
}

// Delete removes the saved definition, if any.
func Delete(home, cwd string) error {
	path, err := groupPath(home, cwd)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Dir(path)); os.IsNotExist(err) {
		return nil
	}
	return withGroupWriteLock(path, func() error {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
}
