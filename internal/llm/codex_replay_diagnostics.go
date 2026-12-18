package llm

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/openai/openai-go/responses"
)

type replayRejection string

const (
	replayDisabled           replayRejection = "replay_disabled"
	replayPrefixUnavailable  replayRejection = "prefix_unavailable"
	replayScopeMismatch      replayRejection = "scope_mismatch"
	replayPrefixMismatch     replayRejection = "prefix_mismatch"
	replayRowMismatch        replayRejection = "row_mismatch"
	replayInvalidEnvelope    replayRejection = "invalid_envelope"
	replayRuntimeUnavailable replayRejection = "runtime_unavailable"
	replayLegacyDisabled     replayRejection = "legacy_disabled"
	replayLegacyInvalid      replayRejection = "legacy_invalid"
	replayLegacyModel        replayRejection = "legacy_model_mismatch"
	replayLegacyScope        replayRejection = "legacy_scope_mismatch"
)

type codexReplayAttemptKey struct{}

func codexReplayAttemptFrom(ctx context.Context) *codexReplayAttempt {
	a, _ := ctx.Value(codexReplayAttemptKey{}).(*codexReplayAttempt)
	return a
}

func (c *CodexCacheCall) withReplayAttempt(ctx context.Context) (context.Context, *codexReplayAttempt) {
	if c == nil || !c.turn.log.Enabled(ctx, slog.LevelDebug) {
		return ctx, nil
	}
	a := &codexReplayAttempt{}
	return context.WithValue(ctx, codexReplayAttemptKey{}, a), a
}

// This provenance is private to one adapter attempt. A built request can be
// vetoed locally, and a retry or estimate cannot lend it to another request.
type codexReplayAttempt struct {
	spans                        []codexReplaySpan
	rejections                   map[replayRejection]int
	runtimeMode, runtimeFallback string
	provenanceUnavailable        bool
}

type codexReplaySpan struct {
	start    int
	envelope bool
	hashes   []codexDigest
}

func (a *codexReplayAttempt) reject(reason replayRejection) {
	if a == nil || reason == "" {
		return
	}
	if a.rejections == nil {
		a.rejections = make(map[replayRejection]int)
	}
	a.rejections[reason]++
}

func (a *codexReplayAttempt) record(items []responses.ResponseInputItemUnionParam, start int, envelope bool) {
	if a == nil || start == len(items) || a.provenanceUnavailable {
		return
	}
	if len(items) > codexDiagnosticMaxItems {
		a.provenanceUnavailable = true
		a.spans = nil
		return
	}
	span := codexReplaySpan{start: start, envelope: envelope, hashes: make([]codexDigest, 0, len(items)-start)}
	for _, item := range items[start:] {
		wire, err := json.Marshal(item)
		if err != nil {
			a.provenanceUnavailable = true
			a.spans = nil
			return
		}
		span.hashes = append(span.hashes, sha256.Sum256(wire))
	}
	a.spans = append(a.spans, span)
}

func (a *codexReplayAttempt) setRuntime(messages []Message, appendOnly, dynamic bool) {
	switch {
	case appendOnly:
		a.runtimeMode = "append_only"
	case dynamic:
		a.runtimeMode = "dynamic"
	default:
		a.runtimeMode = "legacy"
		if len(messages) == 0 {
			return
		}
		tail := messages[len(messages)-1]
		if tail.Role != RoleUser || !tail.Ephemeral || tail.Runtime == nil {
			return
		}
		switch tail.Runtime.FallbackReason {
		case RuntimeFallbackUnsupportedCapability, "runtime_template", "runtime_workspace", "hook_policy_unknown",
			"todo_reader_unavailable", "background_reader_unavailable", "runtime_authority_unknown":
			a.runtimeFallback = tail.Runtime.FallbackReason
		default:
			if tail.Runtime.AppendOnly != nil {
				a.runtimeFallback = "runtime_unavailable"
			}
		}
	}
}

func (a *codexReplayAttempt) wireAttrs(attrs []any, shape *codexWireShape) []any {
	attrs = a.rejectionAttrs(attrs)
	if shape == nil {
		return attrs
	}
	var totalReasoning int
	for _, item := range shape.items {
		if item.kind == "reasoning" {
			totalReasoning++
		}
	}
	attrs = append(attrs, "reasoning_items_sent", totalReasoning)
	if a == nil {
		return attrs
	}
	attrs = append(attrs, "runtime_mode", a.runtimeMode)
	if a.runtimeFallback != "" {
		attrs = append(attrs, "runtime_fallback_reason", a.runtimeFallback)
	}
	if a.provenanceUnavailable {
		return append(attrs, "replay_provenance", "unavailable")
	}
	var envelopes, replayItems, replayReasoning, legacyReasoning int
	for _, span := range a.spans {
		if span.start+len(span.hashes) > len(shape.items) {
			return append(attrs, "replay_provenance", "unmatched")
		}
		var reasoning int
		for i, hash := range span.hashes {
			item := shape.items[span.start+i]
			if item.hash != hash {
				return append(attrs, "replay_provenance", "unmatched")
			}
			if item.kind == "reasoning" {
				reasoning++
			}
		}
		if span.envelope {
			envelopes++
			replayItems += len(span.hashes)
			replayReasoning += reasoning
		} else {
			legacyReasoning += reasoning
		}
	}
	return append(attrs, "replay_envelopes_sent", envelopes, "replay_items_sent", replayItems,
		"replay_reasoning_items_sent", replayReasoning, "legacy_reasoning_items_sent", legacyReasoning)
}

func (a *codexReplayAttempt) rejectionAttrs(attrs []any) []any {
	if a == nil || len(a.rejections) == 0 {
		return attrs
	}
	return append(attrs, slog.Any("local_rejections", a.rejections))
}

func (c *CodexCacheCall) logReplayPreparation(ctx context.Context, a *codexReplayAttempt, err error) {
	if a == nil || !c.turn.log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	status := "not_dispatched"
	if errors.Is(err, ErrResponsesInputThreshold) {
		status = "input_threshold"
	} else if errors.Is(err, ErrResponsesAuxiliaryIncompatible) {
		status = "auxiliary_incompatible"
	}
	attrs := a.rejectionAttrs([]any{"call_id", c.callID, "step", c.step, "route", c.route, "status", status})
	c.turn.log.DebugContext(ctx, "codex cache replay preparation", attrs...)
}

func (c *CodexCacheCall) logReplayCaptureOmission(ctx context.Context, reason string) {
	c.turn.log.DebugContext(ctx, "codex cache replay capture", "call_id", c.callID, "send", c.sends-1, "captured_envelopes", 0, "reason", reason)
}
