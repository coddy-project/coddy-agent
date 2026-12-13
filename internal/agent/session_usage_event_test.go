package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type persistedUsageSender struct {
	outputLimitSender
	dir       string
	snapshots []session.TokenUsageTotals
	err       error
}

func (s *persistedUsageSender) SendSessionUpdate(id string, update interface{}) error {
	if _, ok := update.(acp.TokenUsageUpdate); ok {
		stats, err := session.ReadSessionStats(s.dir)
		if err != nil {
			s.err = err
		} else {
			s.snapshots = append(s.snapshots, stats.TokenUsageTotal)
		}
	}
	return s.outputLimitSender.SendSessionUpdate(id, update)
}

func TestTokenUsageEventSeparatesSessionFromCall(t *testing.T) {
	for _, stats := range []string{`{"tokenUsageTotal":{"usageKnown":false}}`, `{"tokenUsageTotal":`} {
		t.Run(stats, func(t *testing.T) {
			sender := &outputLimitSender{}
			step := func(_ []llm.Message, _ []llm.ToolDefinition, cb func(llm.StreamChunk)) *llm.Response {
				cb(llm.StreamChunk{TextDelta: "ok"})
				return &llm.Response{Content: "ok", StopReason: "end_turn", UsageKnown: true, InputTokens: 3, OutputTokens: 2}
			}
			ag, st := outputLimitAgentWith(t, scripted(step), nil, sender)
			if err := os.WriteFile(filepath.Join(st.GetPersistedSessionDir(), "stats.json"), []byte(stats), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ag.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "hello"}}); err != nil {
				t.Fatal(err)
			}
			for _, update := range sender.updates {
				if u, ok := update.(acp.TokenUsageUpdate); ok {
					b, err := json.Marshal(u)
					if err != nil {
						t.Fatal(err)
					}
					var got map[string]interface{}
					if err := json.Unmarshal(b, &got); err != nil {
						t.Fatal(err)
					}
					if got["usageKnown"] != true || got["sessionUsageKnown"] != false {
						t.Fatalf("usage flags: %s", b)
					}
					return
				}
			}
			t.Fatal("no token usage update")
		})
	}
}

func TestTokenUsageEventsAndFinalStatsAreSessionCumulative(t *testing.T) {
	sender := &persistedUsageSender{}
	first := func(_ []llm.Message, _ []llm.ToolDefinition, _ func(llm.StreamChunk)) *llm.Response {
		return &llm.Response{StopReason: "tool_use", UsageKnown: true, InputTokens: 10, OutputTokens: 2, CachedInputTokens: 5, ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "missing_tool", InputJSON: `{}`}}}
	}
	second := func(_ []llm.Message, _ []llm.ToolDefinition, cb func(llm.StreamChunk)) *llm.Response {
		cb(llm.StreamChunk{TextDelta: "ok"})
		return &llm.Response{Content: "ok", StopReason: "end_turn", UsageKnown: true, InputTokens: 20, OutputTokens: 3, CachedInputTokens: 7}
	}
	ag, st := outputLimitAgentWith(t, scripted(first, second), nil, sender)
	sender.dir = st.GetPersistedSessionDir()
	path := filepath.Join(st.GetPersistedSessionDir(), "stats.json")
	if err := os.WriteFile(path, []byte(`{"tokenUsageTotal":{"inputTokens":100,"outputTokens":20,"totalTokens":120,"cachedInputTokens":30}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "hello"}}); err != nil {
		t.Fatal(err)
	}
	var totals []map[string]interface{}
	for _, update := range sender.updates {
		u, ok := update.(acp.TokenUsageUpdate)
		if !ok {
			continue
		}
		b, err := json.Marshal(u)
		if err != nil {
			t.Fatal(err)
		}
		var value struct {
			SessionTotals map[string]interface{} `json:"sessionTotals"`
		}
		if err := json.Unmarshal(b, &value); err != nil {
			t.Fatal(err)
		}
		totals = append(totals, value.SessionTotals)
	}
	if len(totals) != 2 || totals[0]["inputTokens"] != float64(110) || totals[0]["outputTokens"] != float64(22) || totals[0]["cachedInputTokens"] != float64(35) || totals[1]["inputTokens"] != float64(130) || totals[1]["outputTokens"] != float64(25) || totals[1]["cachedInputTokens"] != float64(42) {
		t.Errorf("session cumulative events = %#v", totals)
	}
	if sender.err != nil {
		t.Fatal(sender.err)
	}
	if len(sender.snapshots) != 2 || sender.snapshots[0].InputTokens != 110 || sender.snapshots[1].InputTokens != 130 || sender.snapshots[1].CachedInputTokens != 42 {
		t.Errorf("stats at event emission = %+v", sender.snapshots)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stats struct {
		TokenUsageTotal struct {
			InputTokens, OutputTokens, CachedInputTokens int
		}
	}
	if err := json.Unmarshal(data, &stats); err != nil {
		t.Fatal(err)
	}
	if stats.TokenUsageTotal.InputTokens != 130 || stats.TokenUsageTotal.OutputTokens != 25 || stats.TokenUsageTotal.CachedInputTokens != 42 {
		t.Fatalf("final persisted totals: %s", data)
	}
}

func TestTokenUsageEventWithoutSessionStorageDoesNotClaimSessionTotals(t *testing.T) {
	sender := &outputLimitSender{}
	step := func(_ []llm.Message, _ []llm.ToolDefinition, cb func(llm.StreamChunk)) *llm.Response {
		cb(llm.StreamChunk{TextDelta: "ok"})
		return &llm.Response{Content: "ok", StopReason: "end_turn", UsageKnown: true, InputTokens: 3, OutputTokens: 2}
	}
	ag, st := outputLimitAgentWith(t, scripted(step), nil, sender)
	st.SessionDir = ""
	if _, err := ag.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "hello"}}); err != nil {
		t.Fatal(err)
	}
	for _, update := range sender.updates {
		if u, ok := update.(acp.TokenUsageUpdate); ok {
			if u.SessionUsageKnown == nil || *u.SessionUsageKnown || u.SessionTotals != nil || u.InputTokens != 3 || u.OutputTokens != 2 {
				t.Fatalf("usage update claims a full session total: %+v", u)
			}
			return
		}
	}
	t.Fatal("no token usage update")
}

func TestTokenUsageEventAfterStatsWriteFailureDoesNotClaimSessionTotals(t *testing.T) {
	sender := &outputLimitSender{}
	var st *session.State
	step := func(_ []llm.Message, _ []llm.ToolDefinition, cb func(llm.StreamChunk)) *llm.Response {
		path := filepath.Join(st.SessionDir, "stats.json")
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		cb(llm.StreamChunk{TextDelta: "ok"})
		return &llm.Response{Content: "ok", StopReason: "end_turn", UsageKnown: true, InputTokens: 3, OutputTokens: 2}
	}
	var ag *Agent
	ag, st = outputLimitAgentWith(t, scripted(step), nil, sender)
	if _, err := ag.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "hello"}}); err != nil {
		t.Fatal(err)
	}
	for _, update := range sender.updates {
		if u, ok := update.(acp.TokenUsageUpdate); ok {
			if u.SessionUsageKnown == nil || *u.SessionUsageKnown || u.SessionTotals != nil || u.InputTokens != 3 || u.OutputTokens != 2 {
				t.Fatalf("usage update claims a full session total after a failed write: %+v", u)
			}
			return
		}
	}
	t.Fatal("no token usage update")
}
