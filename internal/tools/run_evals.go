package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const (
	ToolRunEvals    = "run_evals_tool"
	ToolComputerUse = "computer_use"
)

func runEvalsTool(desktop bool, scripts config.ComputerUseScriptsConfig) *Tool {
	properties := map[string]any{
		"code":            map[string]any{"type": "string", "description": `Example: const rows = await tools.call("crm__list", {}); return rows.filter(r => r.balance > 0).length;`},
		"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 3600, "description": "Time limit in seconds (default 60, maximum 3600)."},
	}
	if desktop {
		properties["computer_use"] = map[string]any{"type": "boolean", "description": "Request access to computer.*. Use return await computer.screenshot() first. Await actions sequentially. Only the last frame attaches."}
		properties["max_actions"] = map[string]any{"type": "integer", "minimum": 1, "maximum": scripts.MaxActions, "description": fmt.Sprintf("Desktop actions allowed with computer_use:true (default %d, maximum %d).", scripts.DefaultActions, scripts.MaxActions)}
	}
	return &Tool{
		Definition: llm.ToolDefinition{
			Name:        ToolRunEvals,
			Description: `Run an async JavaScript function body. Use await tools.call(name, args) for any tool offered this turn except run_evals_tool itself. Built-ins (including webfetch and http_request) and extensions return strings; MCP server__tool returns structured data, parsed JSON or text. For MCP resources use await tools.readResource(server, uri), tools.listResources(server, cursor?) or tools.callWithLinks(name, args) for {value, links}. Toolsets, permissions and hooks apply. Calls needing approval reject; make those calls directly. Use await parallelMap(items, 8, async item => ...) for independent calls. Await every call and return compact JSON. No direct filesystem, network or shell APIs. Side effects are not rolled back. Load the run-evals skill for examples.`,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": properties,
				"required":   []string{"code"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *Env) (string, error) {
			if env == nil || env.RunEvals == nil {
				return "", errors.New("run_evals_tool requires an agent turn")
			}
			args, err := tooling.ParseArgs[struct {
				Code        string `json:"code"`
				Timeout     *int   `json:"timeout_seconds"`
				ComputerUse bool   `json:"computer_use"`
				MaxActions  *int   `json:"max_actions"`
			}](argsJSON)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Code) == "" {
				return "", errors.New("code is required")
			}
			if args.ComputerUse && !desktop {
				return "", errors.New("computer_use is disabled or not built in")
			}
			if args.MaxActions != nil && (!args.ComputerUse || *args.MaxActions < 1 || *args.MaxActions > scripts.MaxActions) {
				return "", fmt.Errorf("max_actions requires computer_use:true and must be 1..%d", scripts.MaxActions)
			}
			timeout := 60
			if args.Timeout != nil {
				timeout = *args.Timeout
			}
			if timeout < 1 || timeout > 3600 {
				return "", errors.New("timeout_seconds must be between 1 and 3600")
			}
			return env.RunEvals(ctx, args.Code, timeout)
		},
	}
}
