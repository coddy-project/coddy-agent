package llm

import (
	"context"
	"testing"
)

func TestFallbackStreamCursorIsLocalToOneChain(t *testing.T) {
	calls := 0
	candidate := func(name string) FallbackCandidate {
		return FallbackCandidate{Model: name, Provider: &stubProvider{streamFn: func(context.Context, []Message, []ToolDefinition, func(StreamChunk)) (*Response, error) {
			calls++
			return &Response{Content: name}, nil
		}}}
	}
	inner := NewFallbackChain([]FallbackCandidate{candidate("first"), candidate("second")}, nil)
	outer := NewFallbackChain([]FallbackCandidate{candidate("skipped"), {Provider: inner}}, nil)
	for _, start := range []int{-1, 2} {
		ctx := WithFallbackStreamAttempt(t.Context(), start, nil)
		if resp, err := outer.Stream(ctx, nil, nil, nil); err == nil || resp != nil || calls != 0 {
			t.Errorf("invalid cursor %d: resp=%+v err=%v calls=%d", start, resp, err, calls)
		}
	}
	ctx := WithFallbackStreamAttempt(t.Context(), 1, nil)
	if resp, err := outer.Stream(ctx, nil, nil, nil); err != nil || resp == nil || resp.Content != "first" || calls != 1 {
		t.Fatalf("nested chain did not start at its first candidate: resp=%+v err=%v calls=%d", resp, err, calls)
	}
}
