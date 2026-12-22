package session

import (
	"math"
	"unicode/utf8"
)

// ContextBreakdown estimates token usage by prompt category.
type ContextBreakdown struct {
	SystemPrompt    int `json:"systemPrompt"`
	ToolDefinitions int `json:"toolDefinitions"`
	Rules           int `json:"rules"`
	Skills          int `json:"skills"`
	MCP             int `json:"mcp"`
	Subagents       int `json:"subagents"`
	Conversation    int `json:"conversation"`
	EstimatedTotal  int `json:"estimatedTotal"`
	// ResponsesEstimate marks an in-process estimate from the provider's wire
	// projector, rather than from canonical conversation rows.
	ResponsesEstimate                 bool `json:"-"`
	ResponsesConversation             int  `json:"-"`
	CanonicalConversationAtProjection int  `json:"-"`
	// ProviderInputTokens anchors the last provider-reported prompt size to the
	// estimate taken immediately before that request. Later additions are
	// estimated relative to that point, including across session reloads.
	ProviderInputTokens    int    `json:"providerInputTokens,omitempty"`
	ProviderEstimateTokens int    `json:"providerEstimateTokens,omitempty"`
	ProviderModel          string `json:"providerModel,omitempty"`
	// AgentUsage is the context fill an agent provider reported of itself
	// (the ACP usage_update). The agent measures its own context, which the
	// transcript estimate does not cover; for the model it was reported under
	// it wins the ring over WindowUsage's estimate.
	AgentUsage *AgentContextUsage `json:"agentUsage,omitempty"`
}

// AgentContextUsage is a provider agent's own report of its context fill.
type AgentContextUsage struct {
	// Model is the session model the report belongs to; a report from a
	// model the session no longer runs on must not serve the ring.
	Model string `json:"model,omitempty"`
	Used  int    `json:"used"`
	Size  int    `json:"size"`
}

// ReportedUsage is the context fill the agent itself measured: it only
// answers for the model the report belongs to, so a stale report from a
// model the session no longer runs on serves neither Used nor Size.
func (b *ContextBreakdown) ReportedUsage(model string) *AgentContextUsage {
	if b.AgentUsage == nil || model == "" || b.AgentUsage.Model != model {
		return nil
	}
	return b.AgentUsage
}

// WindowUsage uses a measurement only for the same model and canonical input.
// Append-only Responses requests already have a separate wire projection.
func (b *ContextBreakdown) WindowUsage(model string) int {
	if u := b.ReportedUsage(model); u != nil {
		return u.Used
	}
	if b.ResponsesEstimate || b.ProviderModel == "" || b.ProviderModel != model {
		return b.EstimatedTotal
	}
	return ProjectedWindowUsage(b.EstimatedTotal, b.ProviderEstimateTokens, b.ProviderInputTokens)
}

// ProjectedWindowUsage pairs a route's input count with its estimate at send.
// Allow up to 10% on unseen growth, without turning a correction into a
// higher estimate than before. A smaller estimate after eviction
// does not prove how many tokens the provider will save.
func ProjectedWindowUsage(estimate, atSend, input int) int {
	if input <= 0 || atSend <= 0 {
		return estimate
	}
	if estimate <= atSend {
		return input
	}
	growth := estimate - atSend
	margin := min(1+(growth-1)/10, max(0, atSend-input))
	if input > math.MaxInt-growth-margin {
		return math.MaxInt
	}
	return input + growth + margin
}

// EstimateTokens approximates tokens for existing bounded compaction requests.
func EstimateTokens(s string) int {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

// EstimateContextTokens is deliberately conservative for the automatic
// trigger. Tokenizers often spend about one token per non-ASCII rune, and
// code needs more room than the four-runes-per-token prose heuristic.
func EstimateContextTokens(s string) int {
	if s == "" {
		return 0
	}
	return EstimateFromCounts(TextCounts(s))
}

// TextCounts counts the ASCII runes of s and the others, an invalid byte
// counting as one other rune, as ranging over s does. Counts can be added
// without joining the text when boundaries cannot complete a UTF-8 sequence
// across pieces (for example, when ASCII separators stand between them).
func TextCounts(s string) (ascii, other int) {
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			ascii++
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		other++
		i += size
	}
	return ascii, other
}

// EstimateFromCounts is EstimateContextTokens for a text whose runes were
// counted with TextCounts. ASCII prose is near four bytes per token; code is
// denser and non-ASCII text (especially Cyrillic) is often around one token
// per rune.
func EstimateFromCounts(ascii, other int) int {
	if ascii == 0 && other == 0 {
		return 0
	}
	return (ascii+2)/3 + other
}

// Sum sets EstimatedTotal from parts.
func (b *ContextBreakdown) Sum() {
	if b == nil {
		return
	}
	b.EstimatedTotal = b.SystemPrompt + b.ToolDefinitions + b.Rules + b.Skills +
		b.MCP + b.Subagents + b.Conversation
}
