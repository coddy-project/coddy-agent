package extensions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

type ToolResult struct {
	Content string          `json:"content"`
	IsError bool            `json:"is_error,omitempty"`
	Display json.RawMessage `json:"display,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Images  []ToolImage     `json:"images,omitempty"`
	Error   *HostError      `json:"error,omitempty"`
}

type ToolImage struct {
	MIME string `json:"mime"`
	Data string `json:"data"`
	Name string `json:"name,omitempty"`
}

type toolCallPayload struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

func RegisterTools(registry *tooling.Registry, home string, host Host) (int, error) {
	if registry == nil || home == "" {
		return 0, nil
	}
	entries, err := NewStore(home).List()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 {
			continue
		}
		for _, declaration := range entry.Contributes.Tools {
			if _, exists := registry.Get(declaration.Name); exists {
				return count, fmt.Errorf("extension tool %s collides with another tool", declaration.Name)
			}
			tool, err := extensionTool(entry, declaration, home, host)
			if err != nil {
				return count, err
			}
			registry.Register(tool)
			count++
		}
	}
	return count, nil
}

func extensionTool(entry Entry, declaration ToolManifest, home string, host Host) (*tooling.Tool, error) {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        declaration.Name,
			Description: declaration.Description,
			InputSchema: declaration.InputSchema,
		},
		RequiresPermission: declaration.PermissionRequired(),
		ReadOnly:           declaration.Effect == "read",
		Kind:               declaration.Kind,
		Source:             "extension:" + entry.ID,
		Modes:              append([]string(nil), declaration.Modes...),
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			timeout := time.Duration(declaration.TimeoutSeconds) * time.Second
			callCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			callCtx = WithHostUses(callCtx, declaration.Uses)
			runtime, err := RuntimeForHome(home)
			if err != nil {
				return "", err
			}
			if !json.Valid([]byte(argsJSON)) {
				return "", fmt.Errorf("tool arguments must be JSON")
			}
			session := SessionContext{}
			if env != nil {
				session.ID = env.SessionID
				session.CWD = env.CWD
				session.PermissionMode = env.PermissionMode
			}
			response, err := runtime.InvokeSession(callCtx, entry, "tool.call", session, toolCallPayload{
				Tool: declaration.Name, Arguments: json.RawMessage(argsJSON),
			}, host)
			if err != nil {
				return "", err
			}
			var result ToolResult
			if err := json.Unmarshal(response, &result); err != nil {
				return "", fmt.Errorf("extension returned an invalid tool result: %w", err)
			}
			if result.Error != nil {
				return "", errors.New(result.Error.Message)
			}
			if env != nil && env.AttachResultDisplay != nil && (len(result.Display) > 0 || len(result.Data) > 0) {
				if err := env.AttachResultDisplay(result.Display, result.Data); err != nil {
					return "", err
				}
			}
			if len(result.Images) > 4 {
				return "", fmt.Errorf("extension returned more than four images")
			}
			for _, image := range result.Images {
				data, err := base64.StdEncoding.DecodeString(image.Data)
				if err != nil || len(data) > 2<<20 {
					return "", fmt.Errorf("extension returned an invalid or oversized image")
				}
				if env == nil || env.AttachImage == nil {
					return "", fmt.Errorf("the session cannot accept tool images")
				}
				if err := env.AttachImage(image.Name, image.MIME, data); err != nil {
					return "", err
				}
			}
			if result.IsError {
				return "", errors.New(result.Content)
			}
			return result.Content, nil
		},
	}, nil
}
