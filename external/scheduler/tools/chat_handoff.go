//go:build scheduler

package schedtools

import (
	"context"
	"errors"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/external/scheduler/internal/chatjson"
	schedservice "github.com/EvilFreelancer/coddy-agent/external/scheduler/service"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

type ChatRequest struct {
	SessionID string `json:"session_id"`
	NewChat   bool   `json:"new_chat"`
	Task      string `json:"task"`
	RequestID string `json:"request_id"`
}

// ChatHandoffTool belongs to a single authorized run, never the global registry.
func ChatHandoffTool(grant schedservice.ChatGrant, submit func(context.Context, ChatRequest, *tooling.Env) (string, error)) *tooling.Tool {
	properties := map[string]any{
		"task":       map[string]any{"type": "string", "description": "Task and relevant findings, at most 16 KiB. Do not send secrets."},
		"request_id": map[string]any{"type": "string", "description": "Unique key within this run (up to 128 bytes). Reuse it with unchanged arguments for a retry."},
	}
	required := []any{"task", "request_id"}
	description := "Hand off work to an independent local chat in this job's working folder. "
	if grant.SessionID != "" {
		description += "The server selects the designated chat. Send only task and request_id. "
	} else if !grant.NewOnly {
		properties["session_id"] = map[string]any{"type": "string", "description": "Exact ID of an existing authorized chat from session_search."}
		description += "Continue an eligible chat by exact session_id. "
		if !grant.Create {
			required = append(required, "session_id")
		}
	}
	if grant.Create {
		properties["new_chat"] = map[string]any{"type": "boolean", "description": "Set true to start a new chat in the authorized job folder. Do not also specify a session_id."}
		description += "Start a new chat with new_chat=true. "
		if grant.NewOnly {
			required = append(required, "new_chat")
		}
	}
	return &tooling.Tool{Definition: llm.ToolDefinition{
		Name:        "coddy_scheduler_chat_handoff",
		Description: description + "The receipt reports admission (started or queued), not a final answer. Never redirect a refused task.",
		InputSchema: map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false},
	}, Execute: func(ctx context.Context, raw string, env *tooling.Env) (string, error) {
		var req ChatRequest
		fields := map[string]any{"task": &req.Task, "request_id": &req.RequestID}
		if grant.SessionID != "" {
			req.SessionID = grant.SessionID
		} else if !grant.NewOnly {
			fields["session_id"] = &req.SessionID
		}
		if grant.Create {
			fields["new_chat"] = &req.NewChat
		}
		if err := chatjson.Decode([]byte(raw), fields); err != nil {
			return "", err
		}
		// With both choices available, an empty ID or false flag still
		// counts as an explicit (and conflicting) second destination.
		both := grant.Create && !grant.NewOnly && fields["session_id"] == nil && fields["new_chat"] == nil
		if both || req.NewChat == (req.SessionID != "") || !req.NewChat && session.ValidateFolderSessionID(req.SessionID) != nil {
			return "", errors.New("use the authorized destination: an exact session_id or new_chat=true, never both")
		}
		req.RequestID = strings.TrimSpace(req.RequestID)
		req.Task = strings.TrimSpace(req.Task)
		if req.RequestID == "" || len(req.RequestID) > 128 || req.Task == "" || len(req.Task) > 16<<10 {
			return "", errors.New("request_id (1-128 bytes) and task (1-16384 bytes) are required")
		}
		return submit(ctx, req, env)
	}}
}
