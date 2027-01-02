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

const ToolGit = "git_tool"

// GitTool is intentionally absent from the read-only mode lists. Its approval
// covers one structured operation, never a command or a choice of repository.
func GitTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        ToolGit,
			Description: "Git in this session's checkout, with or without the git executable. init a new repository or clone into an empty folder. tag_create makes a lightweight tag at HEAD. status, diff (index vs files, or staged vs HEAD), log, show, branches, refs, tags, remotes (names only), worktrees. branch_create at HEAD does not switch. switch requires a clean checkout and an existing local branch. add and unstage take explicit files. commit records the entire index. merge and pull are fast-forward only on a clean checkout. fetch, pull and push use one branch on origin. No hooks, force or raw flags.",
			InputSchema: map[string]any{
				"type": "object", "additionalProperties": false, "required": []any{"action"},
				"properties": map[string]any{
					"action":   map[string]any{"type": "string", "enum": []any{"init", "clone", "tag_create", "status", "diff", "log", "show", "branches", "branch_create", "switch", "add", "unstage", "commit", "refs", "tags", "remotes", "worktrees", "fetch", "pull", "push", "merge"}},
					"paths":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "maxItems": 100, "description": "Literal, slash-separated files relative to the session folder. Required for add and unstage, optional for diff."},
					"url":      map[string]any{"type": "string", "description": "clone: source URL. fetch, pull, push: exact configured origin URL (HTTPS, ssh://git@host/path, or absolute bare repository path). Never include credentials."},
					"branch":   map[string]any{"type": "string", "description": "Optional branch for init (default main) or clone. Local name for branch_create, switch or merge; branch on origin for fetch; current branch for pull or push."},
					"revision": map[string]any{"type": "string", "description": "show: full commit hash or HEAD (default). tag_create: new tag name."},
					"message":  map[string]any{"type": "string", "description": "Required for commit."},
					"staged":   map[string]any{"type": "boolean", "description": "diff: compare the index with HEAD."},
					"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "log: number of commits, default 20."},
					"offset":   map[string]any{"type": "integer", "minimum": 0, "maximum": 100000, "description": "log: commits to skip."},
				},
			},
		},
		RequiresPermission: true,
		Execute: func(ctx context.Context, input string, env *tooling.Env) (string, error) {
			if env == nil || env.Confined || strings.TrimSpace(env.CWD) == "" {
				return "", fmt.Errorf("git_tool requires an unrestricted session workspace")
			}
			var req gitws.ToolRequest
			dec := json.NewDecoder(strings.NewReader(input))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil || strings.TrimSpace(input[dec.InputOffset():]) != "" {
				return "", fmt.Errorf("invalid git_tool arguments: use only the fields listed in the schema")
			}
			return req.Run(ctx, env.CWD)
		},
	}
}
