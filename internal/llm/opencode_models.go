package llm

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm/models"
)

// OpenCode publishes a separate output ceiling. Preserve it even when the
// prompt shares that window and the suggested completion budget is smaller.
func (m *ModelEntry) readOpenCodeMetadata(limit, capabilities, cost json.RawMessage) {
	var bounds struct {
		Input  json.RawMessage `json:"input"`
		Output json.RawMessage `json:"output"`
	}
	if json.Unmarshal(limit, &bounds) == nil {
		m.MaxOutputTokens = positiveTokenCount(bounds.Output)
		m.ContextWindow, m.MaxTokens = models.TokenBudgets(m.ContextWindow, positiveTokenCount(bounds.Input), m.MaxOutputTokens)
	}
	m.ReasoningLevels, m.ReasoningDefault = openCodeReasoning(capabilities)
	m.Price = openCodePrice(cost)
}

func openCodeReasoning(raw json.RawMessage) (*[]string, string) {
	var caps struct {
		Reasoning struct {
			Supported *bool           `json:"supported"`
			Effort    []string        `json:"effort"`
			Default   json.RawMessage `json:"default"`
		} `json:"reasoning"`
	}
	if json.Unmarshal(raw, &caps) != nil {
		return nil, ""
	}
	r := caps.Reasoning
	if r.Supported != nil && !*r.Supported {
		return &[]string{}, ""
	}
	if r.Effort == nil {
		return nil, ""
	}
	levels := []string{}
	for _, value := range r.Effort {
		// "off" remains an operator opt-in, independent of the gateway toggle.
		level := strings.ToLower(strings.TrimSpace(value))
		switch level {
		case "minimal", "none", "low", "medium", "high", "xhigh", "max":
			if !slices.Contains(levels, level) {
				levels = append(levels, level)
			}
		}
	}
	if len(levels) == 0 && len(r.Effort) > 0 {
		return nil, ""
	}
	var def struct{ Type, Value string }
	if json.Unmarshal(r.Default, &def) == nil && def.Type == "effort" {
		level := strings.ToLower(strings.TrimSpace(def.Value))
		if slices.Contains(levels, level) {
			return &levels, level
		}
	}
	return &levels, ""
}

// Statistics estimates base text costs per million tokens. A missing input
// or output price cannot be treated as a free model. A zero rate is valid.
func openCodePrice(raw json.RawMessage) *models.Price {
	var cost struct {
		Text struct {
			Input struct {
				Price *float64 `json:"price"`
				Cache struct {
					Read *float64 `json:"read"`
				} `json:"cache"`
			} `json:"input"`
			Output struct {
				Price *float64 `json:"price"`
			} `json:"output"`
		} `json:"text"`
	}
	if json.Unmarshal(raw, &cost) != nil {
		return nil
	}
	in, out, cached := cost.Text.Input.Price, cost.Text.Output.Price, cost.Text.Input.Cache.Read
	if in == nil || out == nil || *in < 0 || *out < 0 || cached != nil && *cached < 0 {
		return nil
	}
	return &models.Price{Input: *in, Output: *out, Cached: cached}
}

// AddOpenCodeDefaults seeds new rows in both login and console onboarding.
// Existing model settings belong to the operator.
func (m ModelEntry) AddOpenCodeDefaults(entry map[string]any) {
	if m.MaxTokens > 0 {
		entry["max_tokens"] = m.MaxTokens
	}
	if m.ReasoningLevels != nil {
		entry["reasoning_levels"] = *m.ReasoningLevels
	}
	if m.ReasoningDefault != "" {
		entry["reasoning_default"] = m.ReasoningDefault
	}
}
