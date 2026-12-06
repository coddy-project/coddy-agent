package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const ToolSubagentSteer = "subagent_steer"

func subagentFilesSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": session.MaxTransferFiles, "items": map[string]any{"type": "string"}, "description": "Files to copy to the child: workspace-relative regular files, or asset:<basename> for an upload saved in this chat (use the saved basename, including any numeric suffix). Up to 8 MiB total. Requires read access and operator approval."}
}

type steerSubagentArgs struct {
	SessionID string   `json:"session_id"`
	Message   string   `json:"message"`
	Files     []string `json:"files"`
}

func SubagentSteerTool() *tooling.Tool {
	return &tooling.Tool{Definition: llm.ToolDefinition{
		Name:        ToolSubagentSteer,
		Description: "Queue a message or files for your own running child. Does not steer siblings or resume finished children. Success means queued in the current run, not read.",
		InputSchema: map[string]any{"type": "object", "required": []string{"session_id"}, "properties": map[string]any{
			"session_id": map[string]any{"type": "string", "description": "Child session ID from spawn_agent"},
			"message":    map[string]any{"type": "string", "description": "Steering text; required if there are no files"},
			"files":      subagentFilesSchema(),
		}},
	}, Execute: func(ctx context.Context, args string, env *tooling.Env) (string, error) {
		req, err := tooling.ParseArgs[steerSubagentArgs](args)
		if err != nil {
			return "", err
		}
		if env == nil || env.SteerSubagent == nil {
			return "", fmt.Errorf("subagent steering is unavailable")
		}
		if strings.TrimSpace(req.Message) == "" && len(req.Files) == 0 {
			return "", fmt.Errorf("provide a message, files, or both")
		}
		if err := env.SteerSubagent(ctx, strings.TrimSpace(req.SessionID), req.Message, req.Files); err != nil {
			return "", err
		}
		return "Queued steering in the child's current run.", nil
	}}
}

// SubagentCallTransfersFiles runs on the arguments that will actually execute,
// after hook rewrites, and uses the same parser as the tools.
func SubagentCallTransfersFiles(name, args string) bool {
	switch name {
	case ToolSpawnAgent:
		v, err := tooling.ParseArgs[spawnAgentArgs](args)
		return err == nil && len(v.Files) > 0
	case ToolSubagentSteer:
		v, err := tooling.ParseArgs[steerSubagentArgs](args)
		return err == nil && len(v.Files) > 0
	default:
		return false
	}
}
