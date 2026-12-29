package agent

import (
	"context"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func withRuntimeContext(messages []llm.Message, runtime turnRuntimeContext) []llm.Message {
	if strings.TrimSpace(runtime.legacy) == "" {
		return messages
	}
	out := withTurnContext(messages, runtime.legacy)
	out[len(out)-1].Runtime = &llm.RuntimeContext{
		Instructions: runtime.instructions, UserData: runtime.userData, AppendOnly: runtime.appendOnly,
		AppendOnlyInstructions: runtime.appendOnlyInstructions, AppendOnlyAuthority: runtime.appendOnlyAuthority,
		AppendOnlyUserData: runtime.appendOnlyUserData,
		FallbackReason:     runtime.fallbackReason,
	}
	return out
}

// prepareResponsesContext shares the outbound message projection with the
// send. The estimator never starts an attempt or repeats provider credentials.
func (a *Agent) prepareResponsesContext(ctx context.Context, transport llmTransport, messages []llm.Message, tools []llm.ToolDefinition, runtime turnRuntimeContext, images bool, diagnostics *llm.CodexCacheDiagnostics, callID uint64) ([]llm.Message, llm.ResponsesProjection, bool) {
	projected, evicted := a.codexProjection(ctx, diagnostics, transport, messages, callID)
	out := withRuntimeContext(withToolImages(withToolRules(projected), a.acceptedModelReadsImages(transport.model), a.loadToolImage), runtime)
	out, _ = session.RepairMissingToolResults(out)
	if images {
		ctx = llm.WithImageGeneration(ctx)
	}
	send, _ := a.turnSend()
	return out, llm.EstimateAppendOnlyResponsesProjection(ctx, transport.provider, out, tools, send.ResponsesProjection), evicted
}

// useResponsesEstimate replaces the canonical estimate, rather than charging
// the same assistant row both as canonical text and as original wire input.
func (a *Agent) useResponsesEstimate(projection llm.ResponsesProjection) {
	a.useRouteResponsesEstimate(a.state.EffectiveModelID(a.cfg), projection)
}

func (a *Agent) useRouteResponsesEstimate(model string, projection llm.ResponsesProjection) {
	rs, ok := a.state.(rulesState)
	if !ok || !projection.Valid() {
		return
	}
	b := rs.GetLastContextBreakdown()
	if b == nil {
		b = &session.ContextBreakdown{}
	}
	if !b.ResponsesEstimate || b.ProviderModel != model {
		b.ProviderInputTokens, b.ProviderEstimateTokens = 0, 0
	}
	b.ProviderModel = model
	// The Responses projector separates conversation from standing instructions
	// and schema/options. Distribute that overhead using the existing categories.
	input := projection.EstimatedInputTokens()
	overhead := projection.EstimatedTokens() - input
	categories := []*int{&b.ToolDefinitions, &b.Rules, &b.Skills, &b.MCP, &b.Subagents}
	legacy := b.SystemPrompt
	for _, n := range categories {
		legacy += *n
	}
	b.SystemPrompt = overhead
	if legacy > 0 {
		for _, n := range categories {
			*n = *n * overhead / legacy
			b.SystemPrompt -= *n
		}
	}
	b.Conversation = input
	b.ResponsesEstimate = true
	b.CanonicalConversationAtProjection = a.canonicalConversationEstimate()
	b.ResponsesConversation = input
	a.setContextBreakdown(b, false)
}

func (a *Agent) canonicalConversationEstimate() int {
	msgs, _, _ := a.compactionSnapshot(false)
	return conversationTokens(a.prunedForLLM(session.MessagesForLLM(msgs)), a.modelReadsImages())
}
