package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// ToolSessionGoal is the tool a model calls to manage its session's goal.
const ToolSessionGoal = "session_goal"

// SessionGoalTool gives the agent the controls of /goal. Set and resume are
// deferred to the current turn boundary, where the supervisor starts the new
// work without competing with the turn that made the call.
func SessionGoalTool(cfg *config.Config) *tooling.Tool {
	var models []string
	if cfg != nil {
		for i := range cfg.Models {
			ent := &cfg.Models[i]
			line := "- " + ent.Model
			if levels := cfg.ReasoningChoicesFor(ent); len(levels) > 0 {
				line += " (reasoning: " + strings.Join(levels, ", ") + ")"
			}
			models = append(models, line)
		}
	}
	description := "Read or manage the current session's goal, only when the user asks in this conversation. " +
		"Use action show with no other arguments to read it, set with objective to replace it, pause to stop automatic continuations, " +
		"resume to make it active with fresh budgets, or clear to remove it. Set and resume start work after the current turn; pause and clear take effect at once. " +
		"Model and reasoning select the supervisor that checks the goal, not the model that works on it. " +
		"Use reasoning \"default\" for the checking model's own level. then_file is the optional follow-up file of a new goal chain."
	if len(models) > 0 {
		description += "\n\nConfigured supervisor models:\n" + strings.Join(models, "\n")
	}
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        ToolSessionGoal,
			Description: description,
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{
						"type":        "string",
						"enum":        []interface{}{"show", "set", "pause", "resume", "clear"},
						"description": "show (default) reads the goal; set requires objective; resume accepts model and reasoning; pause and clear take no options",
					},
					"objective": map[string]interface{}{
						"type":        "string",
						"description": "The objective of a new goal, required for set; passed literally, including words that look like command options",
					},
					"model": map[string]interface{}{
						"type":        "string",
						"description": "A configured supervisor model id from the list above, " + tooling.ModelChoiceRule + "; omit to keep the current choice on resume",
					},
					"reasoning": map[string]interface{}{
						"type":        "string",
						"description": "A reasoning level the supervisor model offers, or \"default\", " + tooling.ModelChoiceRule + "; omit to keep the current choice on resume",
					},
					"then_file": map[string]interface{}{
						"type":        "string",
						"description": "For set only, a workspace-relative file whose text becomes the next session's goal after this one completes",
					},
				},
			},
		},
		RequiresPermission: false,
		Execute:            executeSessionGoal,
	}
}

func executeSessionGoal(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	if env == nil || env.ControlGoal == nil {
		return "", fmt.Errorf("%s is not available in this runtime", ToolSessionGoal)
	}
	if strings.TrimSpace(argsJSON) == "" {
		argsJSON = "{}"
	}
	args, err := tooling.ParseArgs[struct {
		Action    string `json:"action"`
		Objective string `json:"objective"`
		Model     string `json:"model"`
		Reasoning string `json:"reasoning"`
		ThenFile  string `json:"then_file"`
	}](argsJSON)
	if err != nil {
		return "", err
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		action = "show"
	}
	switch action {
	case "show", "set", "pause", "resume", "clear":
	default:
		return "", fmt.Errorf("action must be show, set, pause, resume or clear, got %q", args.Action)
	}
	objective := strings.TrimSpace(args.Objective)
	thenFile := strings.TrimSpace(args.ThenFile)
	model := strings.TrimSpace(args.Model)
	reasoning := strings.ToLower(strings.TrimSpace(args.Reasoning))
	if action != "set" && (objective != "" || thenFile != "") {
		return "", fmt.Errorf("objective and then_file go with set")
	}
	if (action == "show" || action == "pause" || action == "clear") && (model != "" || reasoning != "") {
		return "", fmt.Errorf("model and reasoning go with set or resume")
	}
	return env.ControlGoal(ctx, tooling.GoalControl{
		Action:    action,
		Objective: objective,
		Model:     model,
		Reasoning: reasoning,
		ThenFile:  thenFile,
	})
}
