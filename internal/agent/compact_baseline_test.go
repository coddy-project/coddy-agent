package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestAutoCompactUsesMeasuredBaseline(t *testing.T) {
	for _, tc := range []struct {
		name                string
		threshold, measured int
		want                bool
	}{
		{"below default", 0, 839, false},
		{"at default", 0, 840, true},
		{"below explicit threshold", 80, 689, false},
		{"at explicit threshold", 80, 690, true},
		{"missing measurement", 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := seededCompactState(t, 3)
			p := &compactCannedProvider{t: t, summary: "summary"}
			keep := 1
			a := compactTestAgent(t, st, config.Compaction{KeepRecentTurns: &keep, ThresholdPercent: tc.threshold}, p)
			a.cfg.Models[0].MaxContextTokens = 1000
			// The local estimate alone would always trigger. The last 100 estimated
			// tokens add 110 to the measured input, including the growth margin.
			st.SetLastContextBreakdown(&session.ContextBreakdown{EstimatedTotal: 980, ProviderEstimateTokens: 880, ProviderInputTokens: tc.measured, ProviderModel: st.EffectiveModelID(a.cfg)})
			if got := a.maybeAutoCompact(context.Background()); got != tc.want {
				t.Errorf("compacted = %t, want %t", got, tc.want)
			}
			wantCalls := 0
			if tc.want {
				wantCalls = 1
			}
			if len(p.requests) != wantCalls {
				t.Errorf("summarizer calls = %d, want %d", len(p.requests), wantCalls)
			}
		})
	}
}

func TestPromptCacheRouteWindowUsage(t *testing.T) {
	b := &session.ContextBreakdown{EstimatedTotal: 229679, ProviderEstimateTokens: 204313, ProviderInputTokens: 121747, ProviderModel: "fake/model"}
	if got := routeContextTokens(b, b.ProviderModel); got != 149650 {
		t.Errorf("primary = %d, want 149650", got)
	}
	m := routeInputMeasurement{b.ProviderInputTokens, b.ProviderEstimateTokens}
	if got := m.contextTokens(b.EstimatedTotal); got != 149650 {
		t.Errorf("fallback = %d, want 149650", got)
	}
	b.ResponsesEstimate = true
	if got := routeContextTokens(b, b.ProviderModel); got != b.EstimatedTotal {
		t.Errorf("Responses projection was recalibrated: %d", got)
	}
}

func TestPromptCacheMeasuredFoldFits(t *testing.T) {
	st := seededCompactState(t, 2)
	a := compactTestAgent(t, st, config.Compaction{}, nil)
	a.cfg.Models[0].MaxContextTokens = 1000 // 100 reserved for output.
	req := []llm.Message{
		{Role: llm.RoleSystem, Content: strings.Repeat("a", 300)},
		{Role: llm.RoleUser, Content: strings.Repeat("b", 2700)},
		{Role: llm.RoleUser, Content: strings.Repeat("c", 30), Ephemeral: true},
	}
	for _, tc := range []struct {
		model           string
		input, estimate int
		want            bool
	}{
		{"fake/model", 890, 1100, true},
		{"fake/model", 891, 1100, false},
		{"fake/model", 890, 800, false},
		{"fake/other", 500, 1100, false},
	} {
		st.SetLastContextBreakdown(&session.ContextBreakdown{
			ProviderModel: tc.model, ProviderInputTokens: tc.input, ProviderEstimateTokens: tc.estimate,
			EstimatedTotal: 1200, Conversation: 1100,
		})
		if got := a.cachedFoldFits("fake/model", req); got != tc.want {
			t.Errorf("cachedFoldFits for %+v = %t", tc, got)
		}
	}
}

func checkMeasuredPrefix(t *testing.T, fallback bool) {
	t.Helper()
	const window, threshold = 30000, 24000
	st := seededCompactState(t, 2)
	chat := scripted(func(_ []llm.Message, _ []llm.ToolDefinition, cb func(llm.StreamChunk)) *llm.Response {
		r := answerStep("Ready.")(nil, nil, cb)
		r.InputTokens, r.CachedInputTokens, r.UsageKnown = 12000, 10000, true
		return r
	}, answerStep("Done."))
	a := compactTestAgent(t, st, config.Compaction{ThresholdPercent: 80}, chat)
	a.cfg.Models[0].MaxContextTokens = window
	a.subagent = &session.SubagentMeta{PromptTemplate: "Fixture instructions."}
	sender := &compactionUsageSender{}
	a.server = sender
	fold := &compactCannedProvider{t: t, summary: "Summary."}
	a.cfg.Compaction.Model = "fake/fold"
	a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fake/fold", MaxContextTokens: 128000})
	if fallback {
		a.cfg.Models[0].MaxContextTokens = 128000
		a.cfg.Models = append(a.cfg.Models, config.ModelEntry{Model: "fake/fallback", MaxContextTokens: window})
		a.subagent.FallbackModels = []string{"fake/fallback"}
	}
	a.providerFactory = func(in llm.ProviderInput) (llm.Provider, error) {
		if in.Model == "fold" {
			return fold, nil
		}
		if fallback && in.Model != "fallback" {
			return &failingStreamProvider{err: errors.New("primary unavailable")}, nil
		}
		return chat, nil
	}
	for _, n := range []int{60000, 18000} {
		if _, err := a.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: strings.Repeat("a", n)}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(fold.requests) != 0 {
		t.Fatalf("premature summarizer calls: %d", len(fold.requests))
	}
	if len(chat.requests) != 2 || len(chat.requests[1]) <= len(chat.requests[0]) {
		t.Fatalf("expected two growing requests, got %d calls", len(chat.requests))
	}
	for i, m := range withoutTurnContext(chat.requests[0]) {
		if !sameSentMessage(m, chat.requests[1][i]) {
			t.Fatalf("prefix changed at message %d", i)
		}
	}
	b := st.GetLastContextBreakdown()
	if b == nil || b.EstimatedTotal < threshold || b.ProviderInputTokens != 12000 {
		t.Fatalf("expected a measured prompt with an inflated estimate: %+v", b)
	}
	if !fallback {
		used, size, err := (&compactionFeatureState{sender: sender}).lastACPUsageUpdate()
		if err != nil || size != window || used < 18000 || used >= threshold {
			t.Fatalf("ACP used=%d size=%d err=%v", used, size, err)
		}
	}
}
