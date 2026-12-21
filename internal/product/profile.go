// Package product installs explicitly named distributions. A checkout is
// never searched for a product file, packages or startup settings.
package product

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

type Branding struct {
	Logo  string `json:"logo,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Title string `json:"window_title,omitempty"`
	Theme string `json:"default_theme,omitempty"`
}

type Defaults struct {
	Mode     string `json:"mode,omitempty"`
	Language string `json:"language,omitempty"`
}

// Public is the only part sent to clients. Assets are image data URLs.
type Public struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Branding Branding `json:"branding"`
	Defaults Defaults `json:"defaults"`
}

type Profile struct {
	Public
	Extensions   []string                       `json:"extensions"`
	SHA256       map[string]string              `json:"sha256,omitempty"`
	Versions     map[string]string              `json:"versions,omitempty"`
	Dependencies map[string]map[string]string   `json:"dependencies,omitempty"`
	Coddy        string                         `json:"coddy,omitempty"`
	Migrations   []Migration                    `json:"migrations,omitempty"`
	Portable     map[string]map[string][]string `json:"portable,omitempty"`
}

type Migration struct {
	Extension string            `json:"extension"`
	From      string            `json:"from"`
	Rename    map[string]string `json:"rename"`
}

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
var imagePattern = regexp.MustCompile(`^assets/[A-Za-z0-9_.-]+[.](png|svg)$`)

func validID(s string) bool { return len(s) <= 32 && idPattern.MatchString(s) && filepath.IsLocal(s) }

func decode(data []byte, target any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing profile data")
	}
	return nil
}

// OpenRoot confines all package and image reads to the selected distribution.
func read(root *os.Root, name string, max int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > max {
		return nil, fmt.Errorf("invalid profile file %s", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if int64(len(b)) > max {
		return nil, fmt.Errorf("oversized profile file %s", name)
	}
	return b, err
}

func load(root *os.Root, name string) (Profile, error) {
	var p Profile
	b, err := read(root, name, 256<<10)
	if err != nil {
		return p, err
	}
	if err = decode(b, &p); err != nil {
		return p, err
	}
	if !validID(p.ID) || strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 || len(p.Branding.Title) > 160 || len(p.Extensions) > 64 {
		return p, fmt.Errorf("invalid product identity or package count")
	}
	switch p.Defaults.Language {
	case "", "en", "ru":
	default:
		return p, fmt.Errorf("unknown default language")
	}
	switch p.Defaults.Mode {
	case "", "agent", "ask", "plan":
	default:
		return p, fmt.Errorf("unknown default mode")
	}
	for _, asset := range []*string{&p.Branding.Icon, &p.Branding.Logo} {
		if *asset == "" {
			continue
		}
		if !imagePattern.MatchString(*asset) {
			return p, fmt.Errorf("expected assets/name.svg or assets/name.png")
		}
		data, err := read(root, *asset, 128<<10)
		if err != nil {
			return p, err
		}
		mime := "image/png"
		if strings.HasSuffix(*asset, ".svg") {
			mime = "image/svg+xml"
		} else if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
			return p, fmt.Errorf("invalid PNG")
		}
		*asset = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	return p, nil
}

func compatible(v, spec string) bool {
	if spec == "" {
		return true
	}
	value := "v" + strings.TrimPrefix(v, "v")
	terms := strings.Fields(spec)
	if !semver.IsValid(value) || len(terms) == 0 {
		return false
	}
	for _, term := range terms {
		target := strings.TrimLeft(term, "<>=")
		op := strings.TrimSuffix(term, target)
		target = "v" + strings.TrimPrefix(target, "v")
		if !semver.IsValid(target) {
			return false
		}
		n := semver.Compare(value, target)
		matches := op == ">=" && n >= 0 || op == "<=" && n <= 0 || op == "<" && n < 0 || op == ">" && n > 0 || (op == "" || op == "=") && n == 0
		if !matches {
			return false
		}
	}
	return true
}

// Resolve a deterministic dependency order before any code may load.
func (p Profile) resolve(entries []extensions.Entry) ([]string, error) {
	byID := map[string]extensions.Entry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	if !compatible(version.Get(), p.Coddy) {
		return nil, fmt.Errorf("product requires Coddy %s", p.Coddy)
	}
	for id := range p.Dependencies {
		if p.SHA256[id] == "" {
			return nil, fmt.Errorf("unknown dependent %s", id)
		}
	}
	for id := range p.Versions {
		if p.SHA256[id] == "" {
			return nil, fmt.Errorf("unknown version constraint %s", id)
		}
	}
	state := map[string]int{}
	var order []string
	var visit func(string) error
	visit = func(id string) error {
		if state[id] == 2 {
			return nil
		}
		if state[id] == 1 {
			return fmt.Errorf("dependency cycle at %s", id)
		}
		state[id] = 1
		e, ok := byID[id]
		if !ok || e.SHA256 != p.SHA256[id] || !compatible(e.Version, p.Versions[id]) || !compatible(version.Get(), e.Engines.Coddy) {
			return fmt.Errorf("missing, changed or incompatible package %s", id)
		}
		var deps []string
		for dep := range p.Dependencies[id] {
			deps = append(deps, dep)
		}
		sort.Strings(deps)
		for _, dep := range deps {
			spec := p.Dependencies[id][dep]
			if p.SHA256[dep] == "" || !compatible(byID[dep].Version, spec) {
				return fmt.Errorf("%s requires %s %s", id, dep, spec)
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[id] = 2
		order = append(order, id)
		return nil
	}
	for _, id := range p.Extensions {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return order, nil
}
