package fs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const globMaxFiles = 100

type fileWithMtime struct {
	path  string
	mtime int64
}

// GlobTool lists files matching a glob pattern under a path (ripgrep --files), sorted by modification time (newest first).
func GlobTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        "glob",
			Description: "Find files matching a glob pattern. Results are sorted by modification time (newest first), capped at 100 paths.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"pattern": map[string]interface{}{
						"type":        "string",
						"description": "Glob pattern (e.g. **/*.go, *.ts)",
					},
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Directory to search (default: working directory)",
					},
				},
				"required": []string{"pattern"},
			},
		},
		Execute: executeGlob,
	}
}

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func executeGlob(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[globArgs](argsJSON)
	if err != nil {
		return "", err
	}
	pattern := strings.TrimSpace(args.Pattern)
	if pattern == "" {
		return "", fmt.Errorf("glob: pattern is required")
	}

	searchPath := env.CWD
	if args.Path != "" {
		searchPath = ResolvePath(args.Path, env.CWD)
	}
	// A confined turn checks the root and prunes denied subtrees before their
	// entries are listed or can consume the result budget.
	if env.ReadPathAllowed != nil && !env.ReadPathAllowed(searchPath) {
		return "", fmt.Errorf("glob: path is outside the permitted workspace")
	}
	st, err := os.Stat(searchPath)
	if err != nil {
		return "", fmt.Errorf("glob: %w", err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("glob: path must be a directory: %s", searchPath)
	}

	rgArgs := []string{"--files", "--glob", pattern}
	ignoreNames := make([]string, 0, len(env.WorkspaceIgnoreDirs))
	for name := range env.WorkspaceIgnoreDirs {
		ignoreNames = append(ignoreNames, name)
	}
	sort.Strings(ignoreNames)
	for _, name := range ignoreNames {
		rgArgs = append(rgArgs, "--glob", rgIgnoreDirGlob(name))
	}
	// A confined turn does not follow a link out of its working directory.
	if !env.Confined {
		rgArgs = append(rgArgs, "--follow")
	}
	rgArgs = append(rgArgs, searchPath)

	storeRoot := sessionStoreRoot(env.SessionDir)
	var paths []string
	if env.EvalScript {
		paths, err = nativeGlobLimited(ctx, searchPath, pattern, storeRoot, env.ReadPathAllowed, globMaxFiles+1, env.WorkspaceIgnoreDirs)
		if err != nil {
			return "", fmt.Errorf("glob: %w", err)
		}
	} else if rgPath, lookupErr := exec.LookPath("rg"); env.ReadPathAllowed == nil && lookupErr == nil {
		cmd := exec.CommandContext(ctx, rgPath, rgArgs...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		platform.AdaptCommand(cmd)
		if err := cmd.Run(); err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				if exitErr.ExitCode() == 1 {
					return "(no files matched)", nil
				}
				return "", fmt.Errorf("glob: %s", stderr.String())
			}
			// Fall through to the built-in walker if rg disappeared after lookup.
			paths, err = nativeGlob(ctx, searchPath, pattern, storeRoot, env.ReadPathAllowed, env.WorkspaceIgnoreDirs)
			if err != nil {
				return "", fmt.Errorf("glob: %w", err)
			}
		} else {
			for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
				line = strings.TrimSpace(line)
				if line != "" {
					paths = append(paths, line)
				}
			}
		}
	} else {
		paths, err = nativeGlob(ctx, searchPath, pattern, storeRoot, env.ReadPathAllowed, env.WorkspaceIgnoreDirs)
		if err != nil {
			return "", fmt.Errorf("glob: %w", err)
		}
	}
	// Hide Coddy's own session store (before the cap) so other sessions' files
	// neither leak into results nor crowd out real workspace files.
	paths = dropStorePaths(paths, storeRoot)
	if len(paths) == 0 {
		return "(no files matched)", nil
	}

	truncated := false
	if len(paths) > globMaxFiles {
		truncated = true
		paths = paths[:globMaxFiles]
	}

	files := make([]fileWithMtime, 0, len(paths))
	for _, p := range paths {
		fi, statErr := os.Stat(p)
		if statErr != nil {
			continue
		}
		files = append(files, fileWithMtime{path: p, mtime: fi.ModTime().Unix()})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].mtime > files[j].mtime
	})

	var b strings.Builder
	for i, f := range files {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(f.path)
	}
	out := b.String()
	if truncated {
		out += "\n\n(truncated to " + fmt.Sprintf("%d", globMaxFiles) + " files)"
	}
	return out, nil
}
