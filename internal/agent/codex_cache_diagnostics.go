package agent

import (
	"context"
	"log/slog"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type evictionKind int

const (
	readAge evictionKind = iota
	readStale
	grepAge
	grepStale
	listingAge
	listingStale
	commandAge
	evictionKindCount
)

type evictionCounts [evictionKindCount]int

type evictionProjection struct {
	readGrep, listing evictionGate
	counts            evictionCounts
}

type evictionGate struct {
	window         int
	source, reason string
}

func (g *evictionGate) record(due bool, reason string, window int, source string) bool {
	if g != nil {
		g.reason, g.window = reason, window
		g.source = "unresolved"
		switch source {
		case session.ContextWindowFromConfig:
			g.source = "config"
		case session.ContextWindowFromProvider:
			g.source = "provider"
		case session.ContextWindowDefault:
			g.source = "default"
		}
	}
	return due
}

func (a *Agent) evictionThreshold(msgs []llm.Message, diag *evictionGate, start, window int, source string) bool {
	if window <= 0 {
		return diag.record(true, "unknown", window, source)
	}
	if a.evictionEstimate(msgs)*100 >= start*window {
		return diag.record(true, "threshold", window, source)
	}
	return diag.record(false, "below_threshold", window, source)
}

func (a *Agent) codexProjection(ctx context.Context, d *llm.CodexCacheDiagnostics, transport llmTransport, msgs []llm.Message, callID uint64) ([]llm.Message, bool) {
	// Fallbacks can send the same projection to a different provider/account.
	// Their bodies and those of auxiliary calls are outside this comparison.
	var p evictionProjection
	out := a.projectToolResults(msgs, &p, nil)
	if d != nil && transport.in.Type == "codex" && !transport.mayFallback && a.cacheLog != nil && a.cacheLog.Enabled(ctx, slog.LevelDebug) {
		p.log(ctx, a.cacheLog, callID)
	}
	return out, p.counts[readAge] > 0 || p.counts[grepAge] > 0
}

func (p evictionProjection) log(ctx context.Context, log *slog.Logger, callID uint64) {
	log.DebugContext(ctx, "codex cache projection", "call_id", callID,
		"working_window_tokens", p.readGrep.window, "working_window_source", p.readGrep.source, "read_grep_gate", p.readGrep.reason,
		"listing_window_tokens", p.listing.window, "listing_window_source", p.listing.source, "listing_gate", p.listing.reason,
		"read_age", p.counts[readAge], "read_stale", p.counts[readStale],
		"grep_age", p.counts[grepAge], "grep_stale", p.counts[grepStale],
		"listing_age", p.counts[listingAge], "listing_stale", p.counts[listingStale],
		"command_age", p.counts[commandAge])
}
