//go:build http

package httpserver

import (
	"encoding/json"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestSessionStatsProjection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		b     *session.ContextBreakdown
		model string
		want  float64
	}{
		{"anchored", &session.ContextBreakdown{SystemPrompt: 100, Conversation: 400, EstimatedTotal: 500, ProviderInputTokens: 700, ProviderEstimateTokens: 400, ProviderModel: "model"}, "model", 800},
		{"other model", &session.ContextBreakdown{EstimatedTotal: 500, ProviderInputTokens: 700, ProviderEstimateTokens: 400, ProviderModel: "model"}, "other", 500},
		{"zero", &session.ContextBreakdown{}, "model", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := &session.SessionStats{TokenUsageTotal: session.TokenUsageTotals{TotalTokens: 1234}, ContextBreakdown: tc.b}
			data, err := json.Marshal(sessionStatsDTO(stats, tc.model))
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				TokenUsageTotal struct {
					TotalTokens int `json:"totalTokens"`
				} `json:"tokenUsageTotal"`
				ContextBreakdown map[string]interface{} `json:"contextBreakdown"`
			}
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if got.ContextBreakdown["windowUsage"] != tc.want {
				t.Fatalf("windowUsage = %v, want %v", got.ContextBreakdown["windowUsage"], tc.want)
			}
			if got.ContextBreakdown["estimatedTotal"] != float64(tc.b.EstimatedTotal) || got.ContextBreakdown["conversation"] != float64(tc.b.Conversation) || got.TokenUsageTotal.TotalTokens != 1234 {
				t.Fatalf("raw stats changed: %s", data)
			}
		})
	}
}
