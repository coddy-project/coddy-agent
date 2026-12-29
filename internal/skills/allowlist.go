package skills

import "slices"

// FilterAllowed keeps the catalog's order and precedence without modifying it.
func FilterAllowed(catalog []*Skill, allowlist []string) []*Skill {
	if allowlist == nil {
		return catalog
	}
	if len(allowlist) == 0 || len(catalog) == 0 {
		return nil
	}
	// A short selection is cheaper to scan than to index (BenchmarkFilterAllowed).
	var index map[string]bool
	if len(allowlist) > 16 {
		index = make(map[string]bool, len(allowlist))
		for _, name := range allowlist {
			index[name] = true
		}
	}
	visible := make([]*Skill, 0, min(len(catalog), len(allowlist)))
	for _, sk := range catalog {
		if sk == nil {
			continue
		}
		name := CanonicalCommandName(sk)
		if index[name] || index == nil && slices.Contains(allowlist, name) {
			visible = append(visible, sk)
		}
	}
	return visible
}
