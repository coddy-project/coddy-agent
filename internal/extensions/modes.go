package extensions

import (
	"sort"
	"strings"
)

type ModeInfo struct {
	ID          string            `json:"id"`
	Base        string            `json:"base"`
	Label       map[string]string `json:"label,omitempty"`
	Description string            `json:"description,omitempty"`
	Color       string            `json:"color,omitempty"`
	Source      string            `json:"source"`
}

func ListModes(home string) []ModeInfo {
	out := []ModeInfo{
		{ID: "agent", Base: "agent", Label: map[string]string{"en": "Agent"}, Description: "Execute tasks with full tool access", Source: "builtin"},
		{ID: "plan", Base: "plan", Label: map[string]string{"en": "Plan"}, Description: "Plan and design without code execution", Source: "builtin"},
		{ID: "ask", Base: "ask", Label: map[string]string{"en": "Ask"}, Description: "Answer questions with read-only research tools", Source: "builtin"},
	}
	if home == "" {
		return out
	}
	entries, err := NewStore(home).List()
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 {
			continue
		}
		for _, mode := range entry.Contributes.Modes {
			out = append(out, ModeInfo{
				ID: mode.ID, Base: mode.Base, Label: mode.Label,
				Description: mode.Description, Color: mode.Color, Source: "extension:" + entry.ID,
			})
		}
	}
	sort.SliceStable(out[3:], func(i, j int) bool { return out[i+3].ID < out[j+3].ID })
	return out
}

func FindMode(home, id string) (ModeManifest, bool) {
	for _, mode := range ListModes(home) {
		if mode.ID != id || mode.Source == "builtin" {
			continue
		}
		entries, err := NewStore(home).List()
		if err != nil {
			return ModeManifest{}, false
		}
		for _, entry := range entries {
			if !entry.Enabled || entry.API != 2 {
				continue
			}
			for _, candidate := range entry.Contributes.Modes {
				if candidate.ID == id {
					return candidate, true
				}
			}
		}
	}
	return ModeManifest{}, false
}

func BaseMode(home, id string) string {
	switch id {
	case "agent", "plan", "ask":
		return id
	}
	if mode, ok := FindMode(home, id); ok {
		return mode.Base
	}
	if strings.Contains(id, "/") {
		return "ask"
	}
	return "agent"
}

func WorkspaceIgnoreDirs(home string) map[string]bool {
	ignored := map[string]bool{}
	if home == "" {
		return ignored
	}
	entries, err := NewStore(home).List()
	if err != nil {
		return ignored
	}
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 {
			continue
		}
		for _, name := range entry.Contributes.Workspace.IgnoreDirs {
			ignored[name] = true
		}
	}
	return ignored
}

func ModePrompt(home, id string) (text string, inherit bool, ok bool) {
	mode, ok := FindMode(home, id)
	if !ok {
		return "", true, false
	}
	return strings.TrimSpace(mode.Prompt.Text), mode.Prompt.InheritsBase(), true
}
