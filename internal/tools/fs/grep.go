package fs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const defaultGrepMaxResults = 100

// GrepTool returns the grep built-in: recursive content search that uses a
// system ripgrep when available and the built-in Go engine otherwise.
func GrepTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name: "grep",
			Description: "Search file contents recursively with regular expressions. " +
				"Uses system ripgrep when available and a built-in cross-platform search engine otherwise. " +
				"Returns path:line:content records. Output is capped by tools.output_limits.grep; if it is " +
				"truncated, narrow the pattern or path. Results are ephemeral: once you move on, an unmarked " +
				"grep collapses to a placeholder and is dropped as stale after you write to a file it matched. " +
				"Set keep:true (or call keep_result) to pin results you will need later.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"pattern": map[string]interface{}{
						"type":        "string",
						"description": "Search pattern (regex or literal string)",
					},
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Directory or file to search (default: working directory)",
					},
					"glob": map[string]interface{}{
						"type":        "string",
						"description": "File glob filter, including ** patterns (e.g. '*.go' or '**/*.ts')",
					},
					"case_sensitive": map[string]interface{}{
						"type":        "boolean",
						"description": "Enable case-sensitive matching (default: false)",
					},
					"max_results": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum total number of matching lines (default: 100)",
					},
					"keep": map[string]interface{}{
						"type":        "boolean",
						"description": "Pin these results in context: they survive eviction until you write to a matched file (default: false).",
					},
				},
				"required": []string{"pattern"},
			},
		},
		Execute: executeGrep,
	}
}

type grepArgs struct {
	Pattern       string `json:"pattern"`
	Path          string `json:"path"`
	Glob          string `json:"glob"`
	CaseSensitive bool   `json:"case_sensitive"`
	MaxResults    int    `json:"max_results"`
	// Keep pins these results against context eviction. It is consumed by the
	// agent's context-projection pass (internal/agent), not by executeGrep.
	Keep bool `json:"keep"`
}

type grepRunner struct {
	lookPath func(string) (string, error)
	run      func(context.Context, string, []string) (output string, exitCode int, err error)
}

func defaultGrepRunner() grepRunner {
	return grepRunner{lookPath: exec.LookPath, run: runSystemRipgrep}
}

func executeGrep(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	return executeGrepWithRunner(ctx, argsJSON, env, defaultGrepRunner())
}

func executeGrepWithRunner(ctx context.Context, argsJSON string, env *tooling.Env, runner grepRunner) (string, error) {
	args, err := tooling.ParseArgs[grepArgs](argsJSON)
	if err != nil {
		return "", err
	}

	searchPath := env.CWD
	if strings.TrimSpace(args.Path) != "" {
		searchPath = ResolvePath(args.Path, env.CWD)
	}
	if env.ReadPathAllowed != nil && !env.ReadPathAllowed(searchPath) {
		return "", fmt.Errorf("grep: path is outside the permitted workspace")
	}
	info, err := os.Stat(searchPath)
	if err != nil {
		return "", fmt.Errorf("grep: %w", err)
	}
	if err := validateSearchGlob(args.Glob); err != nil {
		return "", fmt.Errorf("grep: invalid glob: %w", err)
	}
	maxResults := args.MaxResults
	if maxResults <= 0 {
		maxResults = defaultGrepMaxResults
	}
	storeRoot := sessionStoreRoot(env.SessionDir)

	// System ripgrep receives the pattern untouched: its regex engine is a
	// superset of what the built-in engine validates, so pre-validating here
	// would reject patterns ripgrep handles fine. A confined search uses the
	// built-in walker, which checks each path before opening it. Filtering
	// ripgrep's output would read private files first and could let their
	// matches consume the result limit.
	if !env.EvalScript && env.ReadPathAllowed == nil && runner.lookPath != nil && runner.run != nil {
		if rgPath, lookupErr := runner.lookPath("rg"); lookupErr == nil {
			record := observeFilePath(env, searchPath, info)
			output, exitCode, runErr := runner.run(ctx, rgPath, systemRGArgs(args, searchPath, maxResults, env.WorkspaceIgnoreDirs))
			switch {
			case runErr != nil:
				// A binary can disappear between LookPath and execution. Use the
				// built-in implementation rather than making search unavailable.
			case exitCode == 0:
				// --max-count caps per file; enforce the documented total here.
				output = dropStoreLines(output, storeRoot)
				record()
				return grepResultOrEmpty(limitSearchLines(output, maxResults)), nil
			case exitCode == 1:
				record()
				return "no matches found", nil
			default:
				return "", fmt.Errorf("grep: system ripgrep exited with code %d: %s", exitCode, strings.TrimSpace(output))
			}
		}
	}

	matcher, err := compileGrepMatcher(args.Pattern, args.CaseSensitive)
	if err != nil {
		return "", fmt.Errorf("grep: invalid regular expression: %w", err)
	}
	record := observeFilePath(env, filepath.Clean(searchPath), info)
	maxBytes := 0
	if env.EvalScript {
		maxBytes = 2 * 1024 * 1024
	}
	output, err := nativeGrepSearchBounded(ctx, searchPath, args.Glob, storeRoot, matcher, maxResults, env.ReadPathAllowed, maxBytes, env.WorkspaceIgnoreDirs)
	if err != nil {
		return "", fmt.Errorf("grep: %w", err)
	}
	record()
	return grepResultOrEmpty(output), nil
}

// compileGrepMatcher compiles the pattern for the built-in engine. Go RE2
// syntax covers the ripgrep constructs models actually emit (\d, \w, \b,
// classes, alternation), so the two backends stay interchangeable for
// common patterns.
func compileGrepMatcher(pattern string, caseSensitive bool) (*regexp.Regexp, error) {
	if caseSensitive {
		return regexp.Compile(pattern)
	}
	return regexp.Compile("(?i:" + pattern + ")")
}

// rgIgnoreDirGlob embeds a literal directory name in a globset pattern. The
// manifest accepts names, not patterns, so glob metacharacters in a real
// directory name must not become matching syntax.
func rgIgnoreDirGlob(name string) string {
	var escaped strings.Builder
	for _, r := range name {
		if strings.ContainsRune(`\*?[]{}!`, r) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return "!**/" + escaped.String() + "/"
}

func systemRGArgs(args grepArgs, searchPath string, maxResults int, ignoreDirs map[string]bool) []string {
	rgArgs := []string{
		"--line-number",
		"--no-heading",
		"--color=never",
		"--max-count=" + strconv.Itoa(maxResults),
	}
	if !args.CaseSensitive {
		rgArgs = append(rgArgs, "--ignore-case")
	}
	if strings.TrimSpace(args.Glob) != "" {
		rgArgs = append(rgArgs, "--glob", args.Glob)
	}
	names := make([]string, 0, len(ignoreDirs))
	for name := range ignoreDirs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rgArgs = append(rgArgs, "--glob", rgIgnoreDirGlob(name))
	}
	return append(rgArgs, "--", args.Pattern, searchPath)
}

func runSystemRipgrep(ctx context.Context, executable string, args []string) (string, int, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	platform.AdaptCommand(cmd)
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return stderr.String(), exitErr.ExitCode(), nil
		}
		return "", -1, err
	}
	return stdout.String(), 0, nil
}

// grepResultOrEmpty normalizes empty/whitespace-only grep output to the canonical
// "no matches found" sentinel.
func grepResultOrEmpty(result string) string {
	if strings.TrimSpace(result) == "" {
		return "no matches found"
	}
	return result
}
