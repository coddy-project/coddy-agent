package llm

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// A bad preset must not cost the other presets, or the rest of the catalog.
// An explicit empty array means no selector. An absent or unreadable array
// leaves model-id detection in charge.
func (m codexModelCacheEntry) reasoning() (*[]string, string, string) {
	var presets []json.RawMessage
	if json.Unmarshal(m.SupportedReasoningLevels, &presets) != nil || presets == nil {
		return nil, "", ""
	}
	levels := make([]string, 0, len(presets))
	seen := make(map[string]bool)
	for _, raw := range presets {
		var preset struct {
			Effort string `json:"effort"`
		}
		if json.Unmarshal(raw, &preset) != nil {
			continue
		}
		level := strings.TrimSpace(preset.Effort)
		// Reserve command pseudo-levels and the backend-only spelling. A local
		// mode can only be offered once the adapter translates it on the wire.
		if len(level) > 64 || !catalogModelIDRe.MatchString(level) || strings.ToLower(level) != level || seen[level] {
			continue
		}
		switch level {
		case config.ReasoningDefault, config.ReasoningOff, "on", "disabled":
			continue
		}
		if level == "persistent" && codexReasoningEffort(level) == level {
			continue
		}
		seen[level] = true
		levels = append(levels, level)
	}
	if len(presets) > 0 && len(levels) == 0 {
		return nil, "", ""
	}
	var def, multi string
	_ = json.Unmarshal(m.DefaultReasoningLevel, &def)
	_ = json.Unmarshal(m.MultiAgentReasoningEffort, &multi)
	if !seen[def] {
		def = ""
	}
	return &levels, def, config.CodexUltraEffort(levels, multi)
}

// Ultra combines an ordinary effort with proactive delegation. The model
// must see only tools its current mode and permission policy already allow.
func (p *codexProvider) requestEffort(messages []Message, tools []ToolDefinition) (string, []Message) {
	if p.reasoningEffort != "ultra" {
		return codexReasoningEffort(p.reasoningEffort), messages
	}
	effort := p.ultraEffort
	if effort == "" {
		effort = config.ReasoningMedium
	}
	for _, tool := range tools {
		if tool.Name == "spawn_agent" {
			instruction := Message{Role: RoleSystem, Content: "<multi_agent_mode>Proactively use spawn_agent for independent tasks that benefit from parallel work. Follow the user's constraints, avoid duplicating work, and verify and integrate the results before answering.</multi_agent_mode>"}
			messages = slices.Concat([]Message{instruction}, messages)
			break
		}
	}
	return codexReasoningEffort(effort), messages
}
