package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

// Use the transport that offered this batch. The operator can change the
// next step's reasoning level while the current response is streaming.
func (a *Agent) codexPersistent() bool {
	a.offerMu.RLock()
	defer a.offerMu.RUnlock()
	return a.offer != nil && a.offer.persistent
}

// Persistent can spend the entire Codex stream idle interval preparing its
// first output. A configured first-token limit (including zero) still wins.
func (a *Agent) firstTokenTimeout(provider, effort string) time.Duration {
	if provider == "codex" && effort == config.ReasoningPersistent && a.cfg.Agent.LLMFirstTokenTimeoutMS == nil {
		return 5 * time.Minute
	}
	return a.cfg.Agent.EffectiveLLMFirstTokenTimeout()
}

// Slow Codex reasoning needs a longer wait for output, not a larger
// allowance for sleeping through rate limits (ProviderInput.CallBudget).
func (a *Agent) firstTokenStepTimeout(in llm.ProviderInput) time.Duration {
	effort := in.ReasoningEffort
	if in.Type == "codex" && effort == "ultra" {
		effort = in.CodexUltraEffort
	}
	if in.Type == "codex" && a.cfg.Agent.LLMFirstTokenTimeoutMS == nil {
		switch effort {
		case config.ReasoningHigh, "xhigh", "max":
			return 5 * time.Minute
		}
	}
	return a.firstTokenTimeout(in.Type, effort)
}

type persistentClock struct {
	start  time.Time
	model  string
	budget llm.CodexTurnBudget
}

func (c *persistentClock) sample(now time.Time) *llm.CodexTime {
	if c.budget.Refresh > 0 && now.Sub(c.start) >= c.budget.Refresh {
		c.start = now
	}
	return &llm.CodexTime{Now: now, Deadline: c.start.Add(c.budget.Duration)}
}

// Only the working history carries these reminders. Rebuilding the projection
// preserves earlier timestamps, and a retry reuses its step's reading.
func (a *Agent) addCodexTime(c *persistentClock, model string, messages []llm.Message) {
	if !a.codexPersistent() || len(messages) == 0 {
		return
	}
	last := &messages[len(messages)-1]
	if last.CodexTime != nil {
		return
	}
	if c.model != model {
		c.model = model
		c.budget = llm.CodexTurnBudget{}
		if st := sessionStatePtr(a.state); st != nil {
			c.budget = st.CodexTurnBudget(a.cfg, model)
		}
		if c.budget.Duration == 0 {
			c.budget = llm.CodexTurnBudget{Duration: 24 * time.Hour, Refresh: 12 * time.Hour}
		}
	}
	last.CodexTime = c.sample(a.now())
}

const (
	persistentMessage  = tools.ToolPersistentMessage
	persistentQuestion = tools.ToolPersistentQuestion
	maxSleepMillis     = 43_200_000
)

func persistentTool(name string) bool {
	switch name {
	case llm.CodexClockTime, llm.CodexClockSleep, persistentMessage, persistentQuestion:
		return true
	}
	return false
}

func persistentTools() []llm.ToolDefinition {
	type schema = map[string]any
	object := func(properties schema, required ...string) schema {
		shape := schema{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			shape["required"] = required
		}
		return shape
	}
	text := schema{"type": "string", "minLength": 1}
	question := object(schema{"title": text, "options": schema{"type": "array", "items": text, "minItems": 1}}, "title")
	return []llm.ToolDefinition{
		{Name: llm.CodexClockTime, Description: "Read the current UTC time.", InputSchema: object(schema{})},
		{Name: llm.CodexClockSleep, Description: "Wait for an external event. A new steer message wakes the wait early. Returns the elapsed time.", InputSchema: object(schema{"duration_ms": schema{"type": "integer", "minimum": 1, "maximum": maxSleepMillis}}, "duration_ms")},
		{Name: persistentMessage, Description: "Send a short progress update to the user without ending this turn.", InputSchema: object(schema{"message": text}, "message")},
		{Name: persistentQuestion, Description: "Ask the user a question and continue independent work. The user can reply in chat. Wait for an actual reply before taking any dependent action.", InputSchema: object(schema{"questions": schema{"type": "array", "items": question, "minItems": 1}}, "questions")},
	}
}

// Struct decoding accepts case aliases and keeps the last duplicate. Walk the
// original keys after type checking, including the objects in questions.
func persistentKeysValid(obj gjson.Result) bool {
	seen := make(map[string]bool)
	valid := true
	obj.ForEach(func(key, value gjson.Result) bool {
		name := key.Str
		valid = !seen[name] && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz_") == "" && value.Type != gjson.Null
		seen[name] = true
		if valid && name == "questions" {
			value.ForEach(func(_, question gjson.Result) bool {
				valid = persistentKeysValid(question)
				return valid
			})
		}
		return valid
	})
	return valid
}

func decodePersistentArgs(input string, dst any) error {
	dec := json.NewDecoder(strings.NewReader(input))
	dec.DisallowUnknownFields()
	if len(input) > 16*1024 || !strings.HasPrefix(strings.TrimSpace(input), "{") || !gjson.Valid(input) || dec.Decode(dst) != nil || !persistentKeysValid(gjson.Parse(input)) {
		return fmt.Errorf("invalid Persistent tool arguments")
	}
	return nil
}

func (a *Agent) runPersistentTool(ctx context.Context, tc llm.ToolCall) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch tc.Name {
	case llm.CodexClockTime:
		if err := decodePersistentArgs(tc.InputJSON, &struct{}{}); err != nil {
			return "", err
		}
		return "It is " + a.now().UTC().Format("2006-01-02 15:04:05 UTC") + ".", nil
	case llm.CodexClockSleep:
		var args struct {
			Millis int `json:"duration_ms"`
		}
		if err := decodePersistentArgs(tc.InputJSON, &args); err != nil || args.Millis < 1 || args.Millis > maxSleepMillis {
			return "", fmt.Errorf("duration_ms must be between 1 and %d", maxSleepMillis)
		}
		var steer <-chan struct{}
		if st := sessionStatePtr(a.state); st != nil {
			steer = st.SteerReady()
		}
		return waitForSteer(ctx, time.Duration(args.Millis)*time.Millisecond, steer)
	case persistentQuestion, persistentMessage:
		text, err := persistentUserText(tc)
		if err != nil {
			return "", err
		}
		err = a.updateSender().SendSessionUpdate(a.state.GetID(), acp.MessageChunkUpdate{
			SessionUpdate: acp.UpdateTypeAgentMessageChunk,
			MessageID:     acp.MessageID(len(a.state.GetMessages())),
			Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: "\n\n" + text + "\n\n"},
		})
		if err != nil {
			return "", err
		}
		a.callAgentUpdate = text
		return `{"accepted":true}`, nil
	}
	return "", fmt.Errorf("unknown Persistent tool %q", tc.Name)
}

func waitForSteer(ctx context.Context, d time.Duration, steer <-chan struct{}) (string, error) {
	start := time.Now()
	timer := time.NewTimer(d)
	defer timer.Stop()
	message := "Sleep completed."
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-steer:
		message = "Sleep interrupted by new input."
	case <-timer.C:
	}
	return fmt.Sprintf("Wall time: %.4f seconds\n%s", time.Since(start).Seconds(), message), nil
}

func persistentUserText(tc llm.ToolCall) (string, error) {
	if tc.Name == persistentMessage {
		var args struct {
			Message string `json:"message"`
		}
		if err := decodePersistentArgs(tc.InputJSON, &args); err != nil || strings.TrimSpace(args.Message) == "" {
			return "", fmt.Errorf("a non-empty message is required")
		}
		return args.Message, nil
	}
	var args struct {
		Questions []struct {
			Title   string   `json:"title"`
			Options []string `json:"options"`
		} `json:"questions"`
	}
	if err := decodePersistentArgs(tc.InputJSON, &args); err != nil || len(args.Questions) == 0 {
		return "", fmt.Errorf("at least one question is required")
	}
	var lines []string
	for i, q := range args.Questions {
		if strings.TrimSpace(q.Title) == "" {
			return "", fmt.Errorf("a question needs a title")
		}
		if q.Options != nil && len(q.Options) == 0 {
			return "", fmt.Errorf("provide at least one option or omit options")
		}
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, q.Title)
		for _, opt := range q.Options {
			if strings.TrimSpace(opt) == "" {
				return "", fmt.Errorf("empty question option")
			}
			lines = append(lines, "- "+opt)
		}
	}
	return strings.Join(lines, "\n"), nil
}
