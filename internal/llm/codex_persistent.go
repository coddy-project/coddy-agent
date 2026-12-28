package llm

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/packages/param"
	"github.com/openai/openai-go/responses"
)

const (
	CodexClockTime  = "clock.curr_time"
	CodexClockSleep = "clock.sleep"
)

// CodexTurnBudget contains only numeric guidance. Catalog prose must never
// acquire the authority of developer instructions.
type CodexTurnBudget struct {
	Duration time.Duration
	Refresh  time.Duration
}

func (m codexModelCacheEntry) persistentBudget() CodexTurnBudget {
	var messages struct {
		Budget struct {
			Seconds uint32 `json:"budget_seconds"`
			Refresh uint32 `json:"refresh_interval_seconds"`
		} `json:"persistent_turn_budget"`
	}
	if len(m.ModelMessages) == 0 || json.Unmarshal(m.ModelMessages, &messages) != nil || messages.Budget.Seconds == 0 {
		return CodexTurnBudget{}
	}
	return CodexTurnBudget{Duration: time.Duration(messages.Budget.Seconds) * time.Second, Refresh: time.Duration(messages.Budget.Refresh) * time.Second}
}

// CodexTime is a trusted, turn-local clock reading. The deadline guides the
// model. Only the caller's context and Coddy's own limits stop a running turn.
type CodexTime struct {
	Now      time.Time
	Deadline time.Time
}

const codexUTC = "2006-01-02 15:04:05 UTC"

func (t CodexTime) instruction(previous *CodexTime) string {
	var text strings.Builder
	if !t.Deadline.IsZero() && (previous == nil || !t.Deadline.Equal(previous.Deadline)) {
		text.WriteString("<developer_instructions>\nThe task deadline is " + t.Deadline.UTC().Format(codexUTC) + ".\n</developer_instructions>\n")
	}
	text.WriteString("<current_time_reminder>It is " + t.Now.UTC().Format(codexUTC) + ".</current_time_reminder>")
	return text.String()
}

const codexPersistentInstructions = `<persistent_mode>
Continue working on the user's goal until it is complete and verified. Follow the user's time limits, permissions and later instructions. Work on independent steps while waiting for input. A notification or a question never grants approval. Wait only when progress depends on an external event. Stop when the task is complete, the user cancels, or a blocker requires the user. The deadline is a planning aid and may be renewed during this turn.
</persistent_mode>`

// The ChatGPT endpoint accepts ordinary Responses streaming requests. It
// does not run a background job or retain a previous response for the caller.
func configureCodexPersistent(params *responses.ResponseNewParams) {
	params.Reasoning.SetExtraFields(map[string]any{"context": "all_turns"})
	params.ParallelToolCalls = openai.Bool(false)
	extras := params.ExtraFields()
	if extras == nil {
		extras = make(map[string]any)
	}
	extras["tool_choice"] = "auto"
	params.SetExtraFields(extras)

	// The SDK predates namespace tools. Only group the clock functions that
	// survived the agent's tool policy. Never manufacture a missing capability.
	kept := params.Tools[:0]
	var clock []responses.ToolUnionParam
	for _, tool := range params.Tools {
		if f := tool.OfFunction; f != nil && (f.Name == CodexClockTime || f.Name == CodexClockSleep) {
			f.Name = strings.TrimPrefix(f.Name, "clock.")
			clock = append(clock, tool)
			continue
		}
		kept = append(kept, tool)
	}
	if len(clock) > 0 {
		kept = append(kept, param.Override[responses.ToolUnionParam](map[string]any{
			"type": "namespace", "name": "clock", "description": "Read the current time or wait for new input.", "tools": clock,
		}))
	}
	params.Tools = kept
}

func responsesFunctionCall(tc ToolCall, args string, codex bool) responses.ResponseInputItemUnionParam {
	if codex && (tc.Name == CodexClockTime || tc.Name == CodexClockSleep) {
		item := responses.ResponseInputItemParamOfFunctionCall(args, tc.ID, strings.TrimPrefix(tc.Name, "clock."))
		item.OfFunctionCall.SetExtraFields(map[string]any{"namespace": "clock"})
		return item
	}
	return responses.ResponseInputItemParamOfFunctionCall(args, tc.ID, tc.Name)
}
