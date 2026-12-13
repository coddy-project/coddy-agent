package workspace

import (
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

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
)

const maxDefinitionBytes = 1 << 20

var ErrDefinitionTooLarge = errors.New("saved workspace project exceeds 1 MiB")

type GroupIdentity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func identityFromKey(key, name string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + name))
	return hex.EncodeToString(sum[:])
}

// Identity returns the stable identity for a named snapshot of a primary workspace.
func Identity(cwd, name string) string {
	sum := sha256.Sum256([]byte(mcp.TrustWorkspace(cwd)))
	return identityFromKey(hex.EncodeToString(sum[:]), name)
}

// ListGroups reads only managed definitions, without inspecting their folders.
func ListGroups(home string) ([]GroupIdentity, error) {
	groups := []GroupIdentity{}
	dir := filepath.Join(home, "workspace-groups")
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return groups, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("workspace group store is not a directory")
	}
	root, err := os.OpenRoot(dir)
	if os.IsNotExist(err) {
		return groups, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	d, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	opened, err := d.Stat()
	if err != nil {
		_ = d.Close()
		return nil, err
	}
	if !os.SameFile(info, opened) {
		_ = d.Close()
		return nil, fmt.Errorf("workspace group store changed during lookup")
	}
	entries, err := d.ReadDir(-1)
	closeErr := d.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	for _, entry := range entries {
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
			return nil, fmt.Errorf("workspace group %s: %w", name, err)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxDefinitionBytes+1))
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if len(data) > maxDefinitionBytes {
			return nil, fmt.Errorf("workspace group %s exceeds size limit", name)
		}
		var group Group
		if err := json.Unmarshal(data, &group); err != nil {
			return nil, fmt.Errorf("workspace group %s: %w", name, err)
		}
		if group.Name != "" {
			groups = append(groups, GroupIdentity{ID: identityFromKey(key, group.Name), Name: group.Name})
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Name != groups[j].Name {
			return groups[i].Name < groups[j].Name
		}
		return groups[i].ID < groups[j].ID
	})
	return groups, nil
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
	g.ID = ""
	g, err := Validate(cwd, g)
	if err != nil {
		return err
	}
	path, err := groupPath(home, cwd)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > maxDefinitionBytes {
		return ErrDefinitionTooLarge
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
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
	path, err := groupPath(home, cwd)
	if err != nil {
		return Group{}, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Group{}, nil
	}
	if err != nil {
		return Group{}, err
	}
	var g Group
	if err = json.Unmarshal(data, &g); err != nil {
		return Group{}, err
	}
	for _, folder := range g.Folders {
		resolved, err := directory(folder.Path)
		if err != nil {
			return Group{}, fmt.Errorf("saved folder %q: %w", folder.Name, err)
		}
		if !filepath.IsAbs(folder.Path) || filepath.Clean(folder.Path) != resolved {
			return Group{}, fmt.Errorf("saved folder %q no longer resolves to its saved path %q", folder.Name, folder.Path)
		}
	}
	return g, nil
}

// Delete removes the saved definition, if any.
func Delete(home, cwd string) error {
	path, err := groupPath(home, cwd)
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
