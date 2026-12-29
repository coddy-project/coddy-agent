package skills

import (
	"maps"
	"strings"
)

// Policy restricts canonical skill names across workspaces. Its zero value
// allows everything. Published policies are immutable and safe to share.
type Policy struct {
	names map[string]bool
	only  bool // true: allow only these names; false: deny these names
}

// None denies all skills, including ones discovered on a later reload.
func None() Policy { return Policy{only: true} }

// Narrow intersects a selection with the inherited policy. Keep denials by
// name even for skills not installed in the parent's current workspace.
func (p Policy) Narrow(allowed, denied []string) Policy {
	if p.Empty() || allowed == nil && len(denied) == 0 {
		return p
	}
	if allowed != nil {
		if len(allowed) == 0 {
			return None()
		}
		kept := make(map[string]bool, len(allowed))
		for _, name := range allowed {
			if p.allows(name) {
				kept[name] = true
			}
		}
		p = Policy{only: true, names: kept}
	} else if p.names == nil {
		p.names = make(map[string]bool, len(denied))
	} else {
		p.names = maps.Clone(p.names)
	}
	for _, name := range denied {
		if p.only {
			delete(p.names, name)
		} else {
			p.names[name] = true
		}
	}
	return p
}

func (p Policy) allows(name string) bool {
	if p.only {
		return p.names[name]
	}
	// YAML and spawn inputs trim names. Apply that normalization to
	// denials only: an explicit grant must still match the exact file stem.
	return len(p.names) == 0 || !p.names[strings.TrimSpace(name)]
}

// Empty reports whether no skill can pass, before any files are read.
func (p Policy) Empty() bool { return p.only && len(p.names) == 0 }

// Filter preserves catalog order and precedence without modifying the input.
func (p Policy) Filter(catalog []*Skill) []*Skill {
	if !p.only && len(p.names) == 0 {
		return catalog
	}
	if p.Empty() || len(catalog) == 0 {
		return nil
	}
	n := len(catalog)
	if p.only {
		n = min(n, len(p.names))
	}
	visible := make([]*Skill, 0, n)
	for _, sk := range catalog {
		if sk != nil && p.allows(CanonicalCommandName(sk)) {
			visible = append(visible, sk)
		}
	}
	return visible
}
