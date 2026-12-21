package product

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

type pointer struct{ Current, Previous string }

type Release struct {
	Profile   Profile
	Home, Dir string
	Entries   []extensions.Entry
	order     []string
}

func (r Release) ConfigPath() string { return filepath.Join(r.Dir, "config.yaml") }

var active sync.Map

func ForHome(home string) (Public, bool) {
	if v, ok := active.Load(filepath.Clean(home)); ok {
		return v.(Public), true
	}
	return Public{}, false
}

// WithActive holds the product lock through the command. No running service
// can see a mix of releases or race a config migration.
func WithActive(base, id string, fn func(Release) error) error {
	return locked(base, id, func(dir string, ptr pointer) error {
		r, err := open(dir, id, ptr.Current)
		if err != nil {
			return err
		}
		return fn(r)
	})
}

func (r Release) Bind() func() {
	unbind := extensions.BindProduct(r.Home, r.Dir, r.Profile.SHA256, r.order, r.Profile.Dependencies)
	active.Store(r.Home, r.Profile.Public)
	return func() { active.Delete(r.Home); unbind() }
}

func locked(base, id string, fn func(string, pointer) error) error {
	if !validID(id) {
		return fmt.Errorf("invalid product id")
	}
	dir := filepath.Join(base, "products", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	unlock, ok, err := platform.TryLockFile(filepath.Join(dir, ".lock"))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("product %s is running or being updated", id)
	}
	defer unlock()
	var ptr pointer
	b, err := os.ReadFile(filepath.Join(dir, "active.json"))
	if err == nil {
		if err = decode(b, &ptr); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return fn(dir, ptr)
}

func save(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(path, b, 0600)
}

func open(dir, id, name string) (Release, error) {
	r, err := snapshot(dir, id, name)
	if err == nil {
		r.order, err = r.Profile.resolve(r.Entries)
	}
	return r, err
}

// Upgrading from a previous build can require replacing packages which
// no longer support this version of Coddy. Never execute them during staging.
func snapshot(dir, id, name string) (Release, error) {
	var r Release
	if name == "" || !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return r, fmt.Errorf("no installed release of %s", id)
	}
	r.Dir = filepath.Join(dir, name)
	r.Home = filepath.Join(dir, "state")
	b, err := os.ReadFile(filepath.Join(r.Dir, "profile.json"))
	if err != nil {
		return r, err
	}
	if err = decode(b, &r.Profile); err != nil {
		return r, err
	}
	if r.Profile.ID != id {
		return r, fmt.Errorf("unexpected product id")
	}
	r.Entries, err = extensions.NewStore(r.Dir).List()
	if err != nil {
		return r, err
	}
	for _, e := range r.Entries {
		if hash, ok := r.Profile.SHA256[e.ID]; ok && hash != e.SHA256 {
			return r, fmt.Errorf("digest mismatch for %s", e.ID)
		}
	}
	return r, nil
}

func Rollback(base, id string) error {
	return locked(base, id, func(dir string, ptr pointer) error {
		if _, err := open(dir, id, ptr.Previous); err != nil {
			return err
		}
		return save(filepath.Join(dir, "active.json"), pointer{Current: ptr.Previous, Previous: ptr.Current})
	})
}

// Install is the operator's explicit approval of the selected local release.
// Stage a complete generation from the bytes that passed validation, then
// commit it by replacing just the active pointer.
func Install(base, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("supply the absolute path of a trusted product.json")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	p, err := load(root, filepath.Base(path))
	if err != nil {
		return "", err
	}
	err = locked(base, p.ID, func(dir string, ptr pointer) error {
		var old Release
		if ptr.Current != "" {
			var err error
			old, err = snapshot(dir, p.ID, ptr.Current)
			if err != nil {
				return err
			}
		}
		stage, err := os.MkdirTemp(dir, "release-")
		if err != nil {
			return err
		}
		committed := false
		defer func() {
			if !committed {
				_ = os.RemoveAll(stage)
			}
		}()
		store := extensions.NewStore(stage)
		pins := map[string]string{}
		var total int
		for _, id := range p.Extensions {
			if !validID(id) || pins[id] != "" {
				return fmt.Errorf("invalid or duplicate extension %q", id)
			}
			data, err := read(root, "extensions/"+id+".zip", extensions.MaxArchive)
			if err != nil {
				return err
			}
			total += len(data)
			if total > 256<<20 {
				return fmt.Errorf("product archives exceed 256 MiB")
			}
			e, err := store.Install(data)
			if err != nil {
				return fmt.Errorf("%s: %w", id, err)
			}
			if e.ID != id {
				return fmt.Errorf("wrong extension id for %s", id)
			}
			pins[id] = e.SHA256
		}
		for id, hash := range p.SHA256 {
			if hash == "" || hash != pins[id] {
				return fmt.Errorf("digest mismatch for %s", id)
			}
		}
		p.SHA256 = pins
		if err = save(filepath.Join(stage, "profile.json"), p); err != nil {
			return err
		}
		r, err := open(dir, p.ID, filepath.Base(stage))
		if err != nil {
			return err
		}
		if err = r.migrate(old); err != nil {
			return err
		}
		for _, id := range r.order {
			if _, err = store.SetEnabled(id, pins[id], true); err != nil {
				return err
			}
		}
		if err = save(filepath.Join(dir, "active.json"), pointer{Current: filepath.Base(stage), Previous: ptr.Current}); err != nil {
			return err
		}
		committed = true
		return nil
	})
	return p.ID, err
}
