package skills

import "slices"

// AllowsName reports whether an allowlist admits a canonical command name.
// A nil allowlist admits all skills; an explicit empty one admits none.
func AllowsName(allowlist []string, name string) bool {
	return allowlist == nil || name != "" && slices.Contains(allowlist, name)
}

// FilterAllowed keeps the catalog's order and precedence without modifying it.
func FilterAllowed(catalog []*Skill, allowlist []string) []*Skill {
	if allowlist == nil {
		return catalog
	}
	if len(allowlist) == 0 {
		return nil
	}
	var visible []*Skill
	for _, sk := range catalog {
		if sk != nil && AllowsName(allowlist, CanonicalCommandName(sk)) {
			visible = append(visible, sk)
		}
	}
	return visible
}
