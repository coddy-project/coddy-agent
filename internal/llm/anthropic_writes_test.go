package llm

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
)

func TestPromptCacheAnthropicWriteUsage(t *testing.T) {
	const raw = `{"usage":{"input_tokens":3,"cache_read_input_tokens":11,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":5}}}`
	var message anthropic.Message
	if err := json.Unmarshal([]byte(raw), &message); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		provider   anthropicProvider
		five, hour int64
	}{
		{anthropicProvider{}, 2, 5},
		{anthropicProvider{hourCache: true}, 2, 5},
		{anthropicProvider{openCodeMessages: true}, 0, 0},
	} {
		r, err := tc.provider.parseResponse(message)
		if err != nil {
			t.Fatal(err)
		}
		if r.InputTokens != 21 || r.CachedInputTokens != 11 || r.CacheWrites.FiveMinutes != tc.five || r.CacheWrites.OneHour != tc.hour {
			t.Fatalf("usage = %+v, want 21 input, 11 cached and %d/%d writes", r, tc.five, tc.hour)
		}
	}
	message.Usage.CacheCreation = anthropic.CacheCreation{Ephemeral5mInputTokens: 7}
	p := anthropicProvider{hourCache: true}
	if got := p.responseUsage(&message.Usage).CacheWrites; got.FiveMinutes != 7 || got.OneHour != 0 {
		t.Fatalf("five-minute override = %+v", got)
	}
}

func TestPromptCacheAnthropicStreamWriteUsage(t *testing.T) {
	start := strings.Replace(anthropicStreamPrefix, `"input_tokens":3`, `"input_tokens":3,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":5}`, 1)
	for _, tc := range []struct {
		delta      string
		five, hour int64
	}{
		{`"output_tokens":2`, 2, 5},
		{`"cache_creation_input_tokens":7`, 2, 5},
		{`"cache_creation_input_tokens":9`, 9, 0},
		{`"input_tokens":4,"cache_creation_input_tokens":0`, 0, 0},
	} {
		t.Run(tc.delta, func(t *testing.T) {
			end := fmt.Sprintf(`event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{%s}}

event: message_stop
data: {"type":"message_stop"}

`, tc.delta)
			p, done := anthropicStreamStub(t, start+end)
			defer done()
			r, err := p.Stream(t.Context(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(StreamChunk) {})
			if err != nil {
				t.Fatal(err)
			}
			if r.CacheWrites.FiveMinutes != tc.five || r.CacheWrites.OneHour != tc.hour {
				t.Fatalf("writes = %+v, want %d/%d", r.CacheWrites, tc.five, tc.hour)
			}
		})
	}
}
