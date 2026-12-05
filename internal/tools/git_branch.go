package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func branchWorkspace(env *tooling.Env) (string, error) {
	if env == nil || strings.TrimSpace(env.CWD) == "" {
		return "", fmt.Errorf("git branch tools require a session workspace")
	}
	return env.CWD, nil
}

func GitBranchListTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{Name: "git_branch_list", Description: "List local branches of this session's git repository without changing it.", InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
		Execute: func(_ context.Context, _ string, env *tooling.Env) (string, error) {
			dir, err := branchWorkspace(env)
			if err != nil {
				return "", err
			}
			branches, err := gitws.ListBranches(dir)
			if err != nil {
				return "", err
			}
			out, err := json.Marshal(branches)
			return string(out), err
		},
	}
}

func GitBranchCreateTool() *tooling.Tool {
	return &tooling.Tool{
		Definition:         llm.ToolDefinition{Name: "git_branch_create", Description: "Create a new local branch at this checkout's HEAD without switching, fetching or pushing. Existing branches are never overwritten.", InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"branch": map[string]interface{}{"type": "string", "description": "New local branch name"}}, "required": []interface{}{"branch"}}},
		RequiresPermission: true,
		Execute: func(_ context.Context, input string, env *tooling.Env) (string, error) {
			var args struct {
				Branch string `json:"branch"`
			}
			if err := json.Unmarshal([]byte(input), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			dir, err := branchWorkspace(env)
			if err != nil {
				return "", err
			}
			if err := gitws.CreateBranch(dir, args.Branch); err != nil {
				return "", err
			}
			out, err := json.Marshal(map[string]string{"branch": args.Branch})
			return string(out), err
		},
	}
}
