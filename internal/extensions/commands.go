package extensions

import "sort"

func ListCommands(home string) []CommandManifest {
	var out []CommandManifest
	if home == "" {
		return out
	}
	entries, err := NewStore(home).List()
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.Enabled && entry.API == 2 {
			out = append(out, entry.Contributes.Commands...)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func FindCommand(home, name string) (Entry, bool) {
	entries, err := NewStore(home).List()
	if err != nil {
		return Entry{}, false
	}
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 {
			continue
		}
		for _, command := range entry.Contributes.Commands {
			if command.Name == name {
				return entry, true
			}
		}
	}
	return Entry{}, false
}
