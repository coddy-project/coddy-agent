package agent

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

var errCanonicalInputThreshold = errors.New("canonical input reached the automatic compaction threshold")

type routeInputMeasurement struct {
	tokens, estimate int
}

func (m routeInputMeasurement) contextTokens(estimate int) int {
	return session.ProjectedWindowUsage(estimate, m.estimate, m.tokens)
}

func (a *Agent) lastContextBreakdown() *session.ContextBreakdown {
	if rs, ok := a.state.(rulesState); ok {
		return rs.GetLastContextBreakdown()
	}
	return nil
}

// setContextBreakdown stores and publishes the current model-window estimate.
// Provider token usage is intentionally separate: ACP usage_update is current
// context state, while Coddy's token_usage update tracks completed LLM calls.
func (a *Agent) setContextBreakdown(b *session.ContextBreakdown, persist bool) {
	if a == nil || b == nil {
		return
	}
	rs, ok := a.state.(rulesState)
	if !ok {
		return
	}
	cp := *b
	cp.Sum()
	if previous := rs.GetLastContextBreakdown(); previous != nil && cp.ProviderInputTokens == 0 && cp.ResponsesEstimate == previous.ResponsesEstimate &&
		(cp.ProviderModel == "" || cp.ProviderModel == previous.ProviderModel) &&
		(previous.ProviderModel == a.state.EffectiveModelID(a.cfg) ||
			a.subagent != nil && slices.Contains(a.subagent.FallbackModels, previous.ProviderModel)) {
		cp.ProviderInputTokens = previous.ProviderInputTokens
		cp.ProviderEstimateTokens = previous.ProviderEstimateTokens
		cp.ProviderModel = previous.ProviderModel
	}
	rs.SetLastContextBreakdown(&cp)

	if persist {
		if sd := strings.TrimSpace(a.state.GetPersistedSessionDir()); sd != "" {
			if err := session.WriteSessionContextBreakdown(sd, contextBreakdownForStats(&cp)); err != nil {
				a.log.Warn("persist context usage", "error", err)
			}
		}
	}

	if a.server == nil || a.cfg == nil {
		return
	}
	size, _ := a.contextWindow()
	model := a.state.EffectiveModelID(a.cfg)
	if u := cp.ReportedUsage(model); u != nil && u.Size > 0 {
		size = u.Size
	}
	if size <= 0 {
		return
	}
	used := cp.WindowUsage(model)
	extensionviews.Publish(a.extensionHome(), a.state.GetID(), "usage.changed", map[string]any{"used": used, "size": size})
	_ = a.server.SendSessionUpdate(a.state.GetID(), acp.UsageUpdate{
		SessionUpdate: acp.UpdateTypeUsage,
		Used:          used,
		Size:          size,
	})
}

// noteAgentContextUsage keeps the context fill the provider's agent reported
// of itself (the acp provider's usage_update) as the session's ring value:
// the agent measures its own context, which Coddy's transcript estimate
// does not. It publishes and persists like any other breakdown change.
func (a *Agent) noteAgentContextUsage(u llm.AgentUsageUpdate) {
	if a == nil || a.cfg == nil || u.Used < 0 || u.Size <= 0 {
		return
	}
	rs, ok := a.state.(rulesState)
	if !ok {
		return
	}
	b := rs.GetLastContextBreakdown()
	if b == nil {
		b = &session.ContextBreakdown{}
	}
	b.AgentUsage = &session.AgentContextUsage{
		Model: a.state.EffectiveModelID(a.cfg),
		Used:  u.Used,
		Size:  u.Size,
	}
	a.setContextBreakdown(b, true)
}

// The on-disk breakdown loses projection provenance. Keep the display estimate,
// but do not let restored state apply the wire measurement to canonical input.
func contextBreakdownForStats(b *session.ContextBreakdown) *session.ContextBreakdown {
	if b == nil {
		return nil
	}
	cp := *b
	if cp.ResponsesEstimate {
		cp.ProviderInputTokens = 0
		cp.ProviderEstimateTokens = 0
		cp.ProviderModel = ""
	}
	return &cp
}

// contextWindowState is implemented by session.State: the window of the
// session's model as its manager resolved it (session.State.ContextWindow),
// and the window of any other configured model on the same cache.
type contextWindowState interface {
	ContextWindow(cfg *config.Config) (tokens int, source string)
	ContextWindowFor(cfg *config.Config, modelRef string) (tokens int, source string)
}

// contextWindowAwaiter is implemented by session.State: it reads the window
// of a model the session just switched to through its manager, waiting a
// bounded moment for a provider listing that has never answered.
type contextWindowAwaiter interface {
	AwaitContextWindow(ctx context.Context, cfg *config.Config, modelRef string)
}

// modelParametersState is implemented by session.State: the request
// parameters the provider's model listing says a model takes, nil when
// nothing is known (session.State.ModelParameters).
type modelParametersState interface {
	ModelParameters(cfg *config.Config, providerName, apiModel string) []string
}

// awaitContextWindow makes sure the window of model is known before the next
// request measures its context against it. A state without a manager behind
// it has only max_context_tokens and the default to go by, so it returns at
// once.
func (a *Agent) awaitContextWindow(ctx context.Context, model string) {
	if cw, ok := a.state.(contextWindowAwaiter); ok {
		cw.AwaitContextWindow(ctx, a.cfg, model)
	}
}

// contextWindow is the window the compaction trigger and usage_update measure
// against: the one GET /v1/models reports to the web UI for the session's
// model. A state without a manager behind it falls back to the model's
// max_context_tokens, then the default.
func (a *Agent) contextWindow() (tokens int, source string) {
	if cw, ok := a.state.(contextWindowState); ok {
		return cw.ContextWindow(a.cfg)
	}
	ent := a.cfg.FindModelEntry(a.state.EffectiveModelID(a.cfg))
	switch {
	case ent == nil:
		return 0, ""
	case ent.MaxContextTokens > 0:
		return ent.MaxContextTokens, session.ContextWindowFromConfig
	default:
		return config.DefaultContextWindowTokens, session.ContextWindowDefault
	}
}

// contextWindowFor is the window of an arbitrary configured model, resolved the
// same way: what the compaction summarizer must fit its request into, which is
// not the session's window when compaction.model names another model.
func (a *Agent) contextWindowFor(modelRef string) (tokens int, source string) {
	if strings.TrimSpace(modelRef) == "" || modelRef == a.state.EffectiveModelID(a.cfg) {
		return a.contextWindow()
	}
	if cw, ok := a.state.(contextWindowState); ok {
		return cw.ContextWindowFor(a.cfg, modelRef)
	}
	ent := a.cfg.FindModelEntry(modelRef)
	switch {
	case ent == nil:
		return 0, ""
	case ent.MaxContextTokens > 0:
		return ent.MaxContextTokens, session.ContextWindowFromConfig
	default:
		return config.DefaultContextWindowTokens, session.ContextWindowDefault
	}
}

// refreshConversationContextUsage keeps the non-conversation categories from
// the most recent rendered system prompt and recalculates the LLM-visible
// transcript after compaction or after a newly persisted message.
func (a *Agent) refreshConversationContextUsage(persist bool) {
	if a == nil {
		return
	}
	rs, ok := a.state.(rulesState)
	if !ok {
		return
	}
	b := rs.GetLastContextBreakdown()
	if b == nil {
		b = &session.ContextBreakdown{}
	}
	canonical := a.canonicalConversationEstimate()
	if b.ResponsesEstimate {
		// Between sends the current estimate changes with newly persisted rows.
		// The next preflight replaces this delta estimate with a fresh projection.
		b.Conversation = max(0, b.ResponsesConversation+canonical-b.CanonicalConversationAtProjection)
	} else {
		b.Conversation = canonical
	}
	a.setContextBreakdown(b, persist)
}

// recordProviderInputTokens ties a provider's last input count to the prompt
// estimate captured just before the request went out (estimateAtSend), so the
// anchor always describes the same prompt the provider counted. A zero count
// means the provider did not report usage on this response; the previous
// anchor is kept, because a missing reading says nothing about the context
// size - the anchor only moves on a compaction or a model change.
func (a *Agent) recordProviderInputTokens(tokens, estimateAtSend int) {
	a.recordRouteInputTokens(a.state.EffectiveModelID(a.cfg), tokens, estimateAtSend)
}

func (a *Agent) recordRouteInputTokens(model string, tokens, estimateAtSend int) {
	if tokens <= 0 {
		return
	}
	rs, ok := a.state.(rulesState)
	if !ok {
		return
	}
	b := rs.GetLastContextBreakdown()
	if b == nil {
		return
	}
	b.ProviderInputTokens = tokens
	b.ProviderEstimateTokens = estimateAtSend
	b.ProviderModel = model
	rs.SetLastContextBreakdown(b)
}

func (a *Agent) clearProviderInputTokens() {
	if rs, ok := a.state.(rulesState); ok {
		if b := rs.GetLastContextBreakdown(); b != nil {
			b.ResponsesEstimate = false
			b.ProviderInputTokens = 0
			b.ProviderEstimateTokens = 0
			b.ProviderModel = ""
			rs.SetLastContextBreakdown(b)
		}
	}
}
