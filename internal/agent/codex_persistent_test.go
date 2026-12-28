package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func persistentConfig(c *config.Config) {
	c.Providers[0].Type = "codex"
	c.Models[0].ReasoningLevels = &[]string{"high", "persistent"}
	c.Models[0].ReasoningDefault = "persistent"
}

func TestCodexPersistentClockRenewal(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := persistentClock{start: start, budget: llm.CodexTurnBudget{Duration: time.Hour, Refresh: 30 * time.Minute}}
	for _, tc := range []struct{ after, deadline int }{{0, 60}, {29, 60}, {30, 90}, {59, 90}, {75, 135}} {
		got := c.sample(start.Add(time.Duration(tc.after) * time.Minute))
		if want := start.Add(time.Duration(tc.deadline) * time.Minute); !got.Deadline.Equal(want) {
			t.Errorf("after %d minutes deadline %v, want %v", tc.after, got.Deadline, want)
		}
	}
	c.budget.Refresh = 0
	if got := c.sample(start.Add(3 * time.Hour)); !got.Deadline.Equal(start.Add(135 * time.Minute)) {
		t.Fatal("fixed deadline renewed")
	}
}

func TestCodexPersistentFirstTokenBudget(t *testing.T) {
	a, _ := outputLimitAgent(t, &scriptedProvider{}, persistentConfig)
	rm := &config.ResolvedLLM{ProviderType: "codex", Model: "model", Stream: true}
	in := a.turnProviderInputWithReasoning(rm, "persistent")
	if in.CallBudget != 5*time.Minute || in.StreamIdleTimeout != 5*time.Minute {
		t.Errorf("call=%s idle=%s", in.CallBudget, in.StreamIdleTimeout)
	}
	if got := a.turnProviderInput(rm); got.CallBudget != 90*time.Second || got.ReasoningEffort != "" {
		t.Errorf("a helper inherited the session effort or budget: %q, %v", got.ReasoningEffort, got.CallBudget)
	}
	if got := a.firstTokenTimeout("codex", "high"); got != 90*time.Second {
		t.Errorf("high first token timeout=%s", got)
	}
	if got := a.firstTokenTimeout("openai", "persistent"); got != 90*time.Second {
		t.Errorf("public API timeout=%s", got)
	}
	for _, ms := range []int{0, 1800} {
		a.cfg.Agent.LLMFirstTokenTimeoutMS = &ms
		a.cfg.Agent.LLMStreamIdleTimeoutMS = &ms
		in = a.turnProviderInputWithReasoning(rm, "persistent")
		want := time.Duration(ms) * time.Millisecond
		if in.CallBudget != want || in.StreamIdleTimeout != want {
			t.Errorf("explicit %d: call=%s idle=%s", ms, in.CallBudget, in.StreamIdleTimeout)
		}
	}
}

func TestCodexPersistentSleep(t *testing.T) {
	for _, wake := range []string{"stop", "steer", "timeout"} {
		t.Run(wake, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &scriptedProvider{steps: []scriptStep{toolStep(llm.ToolCall{ID: "sleep1", Name: llm.CodexClockSleep, InputJSON: `{"duration_ms":43200000}`}), answerStep("finished")}}
				sender := &outputLimitSender{}
				a, st := outputLimitAgentWith(t, p, persistentConfig, sender)
				st.OpenMessageQueue()
				defer st.CloseMessageQueue()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan struct{})
				var stop string
				var err error
				go func() {
					defer close(done)
					stop, err = a.Run(ctx, []acp.ContentBlock{{Type: "text", Text: "wait"}})
				}()
				synctest.Wait()
				if statuses := sender.toolStatuses("sleep1"); !slices.Contains(statuses, "in_progress") {
					t.Fatalf("tool never started: %v", statuses)
				}
				switch wake {
				case "stop":
					cancel()
				case "steer":
					if _, err := st.EnqueueMessage("Go ahead."); err != nil {
						t.Fatal(err)
					}
				case "timeout":
					time.Sleep(12 * time.Hour)
				}
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Fatal("turn still waiting")
				}
				if err != nil {
					t.Fatal(err)
				}
				if wake == "stop" {
					if stop != string(acp.StopReasonCancelled) || p.calls != 1 || !slices.Contains(sender.toolStatuses("sleep1"), "cancelled") {
						t.Errorf("stop=%s calls=%d status=%v", stop, p.calls, sender.toolStatuses("sleep1"))
					}
					var cancelledResult bool
					for _, msg := range st.GetMessages() {
						if msg.Role == llm.RoleTool && msg.ToolCallID == "sleep1" && msg.ToolCancelled {
							cancelledResult = true
						}
					}
					if !cancelledResult {
						t.Error("cancelled sleep result missing replay marker")
					}
					return
				}
				if stop != string(acp.StopReasonEndTurn) || p.calls != 2 {
					t.Fatalf("stop=%s calls=%d", stop, p.calls)
				}
				var received, interrupted bool
				for _, m := range p.requests[1] {
					if m.Role == llm.RoleUser && strings.Contains(m.Content, "Go ahead.") {
						received = true
					}
					if m.Role == llm.RoleTool && m.ToolCallID == "sleep1" && strings.Contains(m.Content, "interrupted by new input") {
						interrupted = true
					}
				}
				if received != (wake == "steer") || interrupted != received {
					t.Errorf("received=%t interrupted=%t", received, interrupted)
				}
			})
		})
	}
}

func TestCodexPersistentRejectsInvalidToolArguments(t *testing.T) {
	a, _ := outputLimitAgent(t, &scriptedProvider{}, persistentConfig)
	for _, tc := range []llm.ToolCall{
		{Name: llm.CodexClockSleep, InputJSON: `{"duration_ms":0}`},
		{Name: llm.CodexClockSleep, InputJSON: `{"duration_ms":43200001}`},
		{Name: llm.CodexClockSleep, InputJSON: `{"duration_ms":0.5}`},
		{Name: llm.CodexClockSleep, InputJSON: `{"duration_ms":1,"ignore_cancel":true}`},
		{Name: llm.CodexClockSleep, InputJSON: `{"duration_ms":2,"duration_ms":1}`},
		{Name: llm.CodexClockSleep, InputJSON: `{"DURATION_MS":1}`},
		{Name: llm.CodexClockSleep, InputJSON: `{"duration_m\u017f":1}`},
		{Name: persistentQuestion, InputJSON: `{"questions":[{"title":"A","title":"B"}]}`},
		{Name: persistentQuestion, InputJSON: `{"questions":[{"Title":"A"}]}`},
		{Name: llm.CodexClockTime, InputJSON: `{}{}`},
		{Name: persistentQuestion, InputJSON: `{"questions":[]}`},
		{Name: persistentQuestion, InputJSON: `{"questions":[{"title":"Choose","options":[]}]}`},
		{Name: persistentQuestion, InputJSON: `{"questions":[{"title":"Choose","options":["A"," "]}]}`},
		{Name: persistentMessage, InputJSON: `{"message":" "}`},
	} {
		if _, err := a.runPersistentTool(t.Context(), tc); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
}

func TestCodexPersistentMessagesDoNotWaitForAnAnswer(t *testing.T) {
	p := &scriptedProvider{steps: []scriptStep{
		toolStep(llm.ToolCall{ID: "notify", Name: persistentMessage, InputJSON: `{"message":"First check complete."}`}),
		toolStep(llm.ToolCall{ID: "ask", Name: persistentQuestion, InputJSON: `{"questions":[{"title":"Which test?","options":["A","B"]},{"title":"When?"}]}`}),
		answerStep("Ready"),
	}}
	sender := &outputLimitSender{}
	a, _ := outputLimitAgentWith(t, p, persistentConfig, sender)
	if stop, err := runOutputLimitTurn(a); err != nil || stop != string(acp.StopReasonEndTurn) {
		t.Fatalf("stop=%s err=%v", stop, err)
	}
	var updates []string
	for _, msg := range a.state.GetMessages() {
		if msg.AgentUpdate != "" {
			if msg.Role != llm.RoleTool || msg.Content != `{"accepted":true}` {
				t.Fatalf("unexpected async acknowledgement: %+v", msg)
			}
			updates = append(updates, msg.AgentUpdate)
		}
	}
	if len(updates) != 2 || updates[0] != "First check complete." || updates[1] != "Which test?\n- A\n- B\n\nWhen?" {
		t.Errorf("stored updates = %q", updates)
	}
	got := strings.Join(agentChunks(sender), "")
	if !strings.Contains(got, "First check complete.") || !strings.Contains(got, "Which test?\n- A\n- B\n\nWhen?") || !strings.Contains(got, "Ready") || sender.permissionRequests() != 0 {
		t.Errorf("chunks=%q", got)
	}
}

func TestCodexPersistentBoundsContinuation(t *testing.T) {
	for _, tc := range []struct {
		text        string
		steps, want int
		stop        acp.StopReason
	}{
		{"progress", 2, 2, acp.StopReasonMaxTurns},
		{"", 20, 3, acp.StopReasonRefused},
	} {
		p := &outputLimitProvider{steps: []outputLimitStep{{text: tc.text, stop: "continue"}}}
		a, _ := outputLimitAgent(t, p, persistentConfig)
		a.cfg.Agent.MaxTurns = tc.steps
		stop, err := runOutputLimitTurn(a)
		if p.calls != tc.want || stop != string(tc.stop) || (err != nil) != (tc.stop == acp.StopReasonRefused) {
			t.Errorf("stop=%s calls=%d err=%v", stop, p.calls, err)
		}
	}
}

func TestCodexPersistentControlsFollowToolsetAndMode(t *testing.T) {
	for _, tc := range []struct {
		name, provider, level string
		restricted            bool
	}{
		{"restricted", "codex", "persistent", true},
		{"ordinary", "codex", "high", false},
		{"other provider", "openai", "persistent", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &scriptedProvider{steps: []scriptStep{toolStep(llm.ToolCall{ID: "fake1", Name: persistentMessage, InputJSON: `{"message":"unoffered message"}`}), answerStep("done")}}
			sender := &outputLimitSender{}
			a, _ := outputLimitAgentWith(t, p, func(c *config.Config) {
				persistentConfig(c)
				c.Providers[0].Type = tc.provider
				c.Models[0].ReasoningDefault = tc.level
				if tc.restricted {
					c.Models[0].Toolset = "narrow"
					c.Toolsets = []config.Toolset{{Name: "narrow", Tools: []string{"read"}}}
				}
			}, sender)
			if _, err := runOutputLimitTurn(a); err != nil {
				t.Fatal(err)
			}
			for _, def := range persistentTools() {
				if p.everOffered(def.Name) {
					t.Errorf("offered %s", def.Name)
				}
			}
			if strings.Contains(strings.Join(agentChunks(sender), ""), "unoffered message") {
				t.Fatal("unoffered call reached the user")
			}
		})
	}
}

func TestCallResultMessageMarksCancelledSleep(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{llm.CodexClockSleep, fmt.Errorf("wrapped: %w", context.Canceled), true},
		{llm.CodexClockSleep, context.DeadlineExceeded, true},
		{llm.CodexClockSleep, fmt.Errorf("invalid input"), false},
		{llm.CodexClockSleep, nil, false},
		{"read", context.Canceled, false},
	} {
		a := &Agent{}
		msg := a.callResultMessage(llm.ToolCall{Name: tc.name}, "", tc.err, "")
		if msg.ToolCancelled != tc.want {
			t.Errorf("name %s error %v: cancelled = %v, want %v", tc.name, tc.err, msg.ToolCancelled, tc.want)
		}
	}
}

func TestSubagentPersistentReasoningProviderInputs(t *testing.T) {
	const codexFallback, otherFallback = "fake/fallback", "openai/fallback"
	a, st := outputLimitAgent(t, &scriptedProvider{}, func(cfg *config.Config) {
		persistentConfig(cfg)
		cfg.Providers = append(cfg.Providers, config.ProviderConfig{Name: "openai", Type: "openai", APIKey: "test"})
		cfg.Models = append(cfg.Models, config.ModelEntry{Model: codexFallback, MaxTokens: 200}, config.ModelEntry{Model: otherFallback, MaxTokens: 30})
	})
	a.subagent = &session.SubagentMeta{MaxTokens: 40, FallbackModels: []string{codexFallback, otherFallback}}
	for _, level := range []string{config.ReasoningPersistent, config.ReasoningHigh} {
		st.SetSelectedReasoning(level)
		tr, err := a.getProvider(string(session.ModeAgent))
		if err != nil {
			t.Fatal(err)
		}
		a.setToolOffer(tr)
		if a.codexPersistent() {
			t.Fatal("child received Persistent tools")
		}
		want := level
		if level == config.ReasoningPersistent {
			want = ""
		}
		check := func(in llm.ProviderInput, maxTokens int) {
			t.Helper()
			if in.ReasoningEffort != want || in.CallBudget != 90*time.Second || in.MaxTokens != maxTokens {
				t.Errorf("%s on %s/%s: effort=%q budget=%v max tokens=%d", level, in.Name, in.Model, in.ReasoningEffort, in.CallBudget, in.MaxTokens)
			}
		}
		check(tr.in, 40)
		check(tr.fallbackInputs[codexFallback], 40)
		check(tr.fallbackInputs[otherFallback], 30)
	}
}
