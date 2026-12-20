//go:build cli

package cli

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func TestUsagePiMonth(t *testing.T) {
	u := &acp.ProviderUsageUpdate{
		Provider: "pi", ProviderType: "acp", Plan: "Google AI Ultra",
		Windows: []acp.UsageWindow{{ID: "month", Label: "month", UsedPercent: 63.4, ResetsAt: "2026-10-01T08:00:00Z"}},
	}
	segs := usageFooterSegments(u, "pi/default", usageNow)
	if got := plain(renderUsageLine(newTheme("dark"), segs, 120)); got != "Google AI Ultra • month 63%" {
		t.Fatalf("footer = %q", got)
	}
	report := strings.Join(usageReportLines(u, "pi/default", usageNow), "\n")
	for _, want := range []string{"Google AI Ultra", "month", "63%", "resets Oct 1 08:00"} {
		if !strings.Contains(report, want) {
			t.Fatalf("missing %q in /usage: %s", want, report)
		}
	}
}

func TestUsagePiUnauthorizedPointsAtThePiLogin(t *testing.T) {
	u := &acp.ProviderUsageUpdate{Provider: "pi", ProviderType: "acp", Error: "unauthorized"}
	segs := usageFooterSegments(u, "pi/default", usageNow)
	footer := plain(renderUsageLine(newTheme("dark"), segs, 120))
	report := strings.Join(usageReportLines(u, "pi/default", usageNow), "\n")
	for _, text := range []string{footer, report} {
		if !strings.Contains(text, "/login google-ai-ultra inside Pi") || strings.Contains(text, "/login pi") {
			t.Fatalf("unexpected Pi login hint: %s", text)
		}
	}
}
