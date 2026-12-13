package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const ToolRunEvals = "run_evals_tool"

func RunEvalsTool() *Tool {
	return &Tool{
		Definition: llm.ToolDefinition{
			Name:        ToolRunEvals,
			Description: `Run a JavaScript async function body to combine many tool calls without model steps. Use await tools.call("server__tool", args) for enabled MCP tools (structured data, parsed JSON or text), or read (regular text files up to 4 MiB), grep, glob, print_tree (strings). Use await parallelMap(items, 8, async item => ...) for bounded parallelism. Return a compact JSON value. No direct filesystem, network or shell. Calls may have side effects and are not rolled back; await every call. For syntax and examples, load the run-evals skill if available.`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code":            map[string]any{"type": "string", "description": `Example: const rows = await tools.call("crm__list", {}); return rows.filter(r => r.balance > 0).length;`},
					"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 3600, "description": "Time limit in seconds (default 60, maximum 3600)."},
				},
				"required": []string{"code"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *Env) (string, error) {
			if env == nil || env.RunEvals == nil {
				return "", errors.New("run_evals_tool requires an agent turn")
			}
			args, err := tooling.ParseArgs[struct {
				Code    string `json:"code"`
				Timeout *int   `json:"timeout_seconds"`
			}](argsJSON)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Code) == "" {
				return "", errors.New("code is required")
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
