package llm

import (
	"context"
	"errors"
)

// FallbackCandidate is one model of a FallbackChain: the provider built for
// it and the models[].model id it was built from, for the log line.
type FallbackCandidate struct {
	Provider Provider
	Model    string
}

// fallbackChain tries its candidates in order and moves to the next one only
// when a call failed before producing any output. A model that is down,
// unauthorised or out of quota fails before its first byte and falls back; a
// stream that broke after text or a tool call was already delivered does not,
// because the caller has consumed that output and a second model would answer
// the same request twice. That is what the memory subagent's round-level
// fallback did (issue #247), minus the round streamed twice.
type fallbackChain struct {
	candidates []FallbackCandidate
	onFallback func(from, to string, err error)
}

type fallbackStreamAttemptKey struct{}

type fallbackStreamAttempt struct {
	start   int
	prepare func(context.Context, int, FallbackCandidate) (context.Context, error)
}

// HasFallbackCandidates reports whether the provider is a fallback chain.
func HasFallbackCandidates(provider Provider) bool {
	_, ok := provider.(*fallbackChain)
	return ok
}

// WithFallbackStreamAttempt prepares the context of each candidate reached by
// Stream. A preparation error pauses dispatch instead of failing over. Start
// resumes at that candidate after rebuilding a request that was not sent.
func WithFallbackStreamAttempt(ctx context.Context, start int, prepare func(context.Context, int, FallbackCandidate) (context.Context, error)) context.Context {
	return context.WithValue(ctx, fallbackStreamAttemptKey{}, fallbackStreamAttempt{start, prepare})
}

// NewFallbackChain wraps candidates into one Provider. Entries without a
// provider are dropped; a chain of one is that provider itself. onFallback,
// when set, is told about every move to the next model.
func NewFallbackChain(candidates []FallbackCandidate, onFallback func(from, to string, err error)) Provider {
	kept := make([]FallbackCandidate, 0, len(candidates))
	for _, c := range candidates {
		if c.Provider != nil {
			kept = append(kept, c)
		}
	}
	switch len(kept) {
	case 0:
		return nil
	case 1:
		return kept[0].Provider
	}
	return &fallbackChain{candidates: kept, onFallback: onFallback}
}

func (c *fallbackChain) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	if a := responsesAuxiliaryFrom(ctx); a != nil {
		return c.responsesAuxiliary(a.proof, func(p Provider) (*Response, error) { return p.Complete(ctx, messages, tools) })
	}
	var lastErr error
	for i, cand := range c.candidates {
		resp, err := cand.Provider.Complete(ctx, messages, tools)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		// A cancelled caller is not a failed model, and the last candidate has
		// nobody behind it.
		if errors.Is(err, ErrResponsesInputThreshold) || ImageGenerationEnabled(ctx) || (resp != nil && len(resp.GeneratedImages) > 0) {
			return resp, err
		}
		if ctx.Err() != nil || i+1 == len(c.candidates) {
			return nil, err
		}
		c.moved(cand.Model, c.candidates[i+1].Model, err)
	}
	return nil, lastErr
}

func (c *fallbackChain) Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (*Response, error) {
	if a := responsesAuxiliaryFrom(ctx); a != nil {
		return c.responsesAuxiliary(a.proof, func(p Provider) (*Response, error) { return p.Stream(ctx, messages, tools, onChunk) })
	}
	var lastErr error
	attempt, _ := ctx.Value(fallbackStreamAttemptKey{}).(fallbackStreamAttempt)
	if attempt.start < 0 || attempt.start >= len(c.candidates) {
		return nil, errors.New("fallback stream: invalid candidate index")
	}
	if attempt.start != 0 || attempt.prepare != nil {
		// The cursor and hook apply only to this chain, not its children.
		ctx = context.WithValue(ctx, fallbackStreamAttemptKey{}, fallbackStreamAttempt{})
	}
	for i, cand := range c.candidates {
		if i < attempt.start {
			continue
		}
		candidateCtx := ctx
		if attempt.prepare != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var err error
			candidateCtx, err = attempt.prepare(ctx, i, cand)
			if err != nil {
				return nil, err
			}
			if err := candidateCtx.Err(); err != nil {
				return nil, err
			}
		}
		produced := false
		observe := func(ch StreamChunk) {
			if chunkHasOutput(ch) {
				produced = true
			}
			if onChunk != nil {
				onChunk(ch)
			}
		}
		resp, err := cand.Provider.Stream(candidateCtx, messages, tools, observe)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if errors.Is(err, ErrResponsesInputThreshold) || ImageGenerationEnabled(ctx) || produced || ctx.Err() != nil || i+1 == len(c.candidates) {
			// The partial response travels with the error, as the provider
			// gave it: the loop keeps what was streamed.
			return resp, err
		}
		c.moved(cand.Model, c.candidates[i+1].Model, err)
	}
	return nil, lastErr
}

func (c *fallbackChain) responsesAuxiliary(proof ResponsesProjection, send func(Provider) (*Response, error)) (*Response, error) {
	for _, cand := range c.candidates {
		if !matchesResponsesProjectionRoute(cand.Provider, proof) {
			continue
		}
		resp, err := send(cand.Provider)
		if errors.Is(err, errResponsesAuxiliaryTransformed) || !errors.Is(err, ErrResponsesAuxiliaryIncompatible) {
			return resp, err
		}
	}
	return nil, ErrResponsesAuxiliaryIncompatible
}

func (c *fallbackChain) moved(from, to string, err error) {
	if c.onFallback != nil {
		c.onFallback(from, to, err)
	}
}

// chunkHasOutput reports whether a chunk carried anything the caller can
// have acted on: text, reasoning, or a tool call, named or complete.
func chunkHasOutput(ch StreamChunk) bool {
	return ch.GeneratedImage != nil || ch.ImageGenerationStarted || ch.PrivateReasoningStarted || ch.TextDelta != "" || ch.ReasoningDelta != "" || ch.ToolCall != nil || ch.ToolCallNamed != nil || ch.ToolCallDelta != nil
}
