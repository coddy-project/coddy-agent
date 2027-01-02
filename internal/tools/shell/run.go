package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// RunCommandTool returns the run_command built-in tool.
func RunCommandTool() *tooling.Tool {
	return RunCommandToolForShell(platform.CurrentShell())
}

// RunCommandToolForShell returns run_command bound to a detected shell.
func RunCommandToolForShell(commandShell platform.Shell) *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        "run_command",
			Description: shellDescription(commandShell),
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"description": tooling.TaskDescriptionSchema("command"),
					"command": map[string]interface{}{
						"type":        "string",
						"description": "Shell command to execute",
					},
					"cwd": map[string]interface{}{
						"type": "string", "description": "Optional directory for this command only, absolute or relative to the session workspace",
					},
					"permission_rationale": map[string]interface{}{
						"type":        "string",
						"description": "Optional text shown in the permission dialog instead of raw arguments",
					},
					"timeout_seconds": map[string]interface{}{
						"type": "integer",
						"description": "Command timeout in seconds. Foreground default 30. A foreground command that outlives it is not killed: it is handed to the background task pool and the tool answers with the new task id plus the output so far, " +
							"so never re-run the same command with a larger timeout_seconds - the first copy is still running. A background task derives its limit from expected_seconds when this is omitted",
					},
					"background": map[string]interface{}{
						"type": "boolean",
						"description": "Run the command as a background task and return a task id immediately instead of waiting for output. " +
							"Use it for work that takes longer than a few seconds (builds, test suites, installs, watchers, servers, batch downloads) so you can keep working while it runs. " +
							"The finished task wakes you with its outcome by default; follow or collect it sooner with background_list, background_output, and background_wait; terminate with background_stop",
					},
					"notify_on_finish": map[string]interface{}{
						"type": "boolean",
						"description": "For a background command, or a foreground one handed to the background after its timeout, wake yourself with its outcome when it finishes (default true where a waker is available). " +
							"Set false explicitly to prevent a wake. A completed result you collect with background_wait or background_output, or a task you stop, does not wake you again",
					},
					"expected_seconds": map[string]interface{}{
						"type": "integer",
						"description": "Your own estimate of how long a background command needs. It drives the status ticker the user sees and, when timeout_seconds is omitted, the hard timeout. " +
							"Estimate honestly: too low only marks the task overdue, it does not kill it",
					},
				},
				"required": []string{"command"},
			},
		},
		RequiresPermission: true,
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			return executeRunCommandWithShell(ctx, argsJSON, env, commandShell)
		},
	}
}

func shellDescription(commandShell platform.Shell) string {
	switch commandShell.Kind {
	case platform.ShellPwsh, platform.ShellPowerShell:
		return "Execute a PowerShell command in the working directory. Use native commands such as Get-ChildItem, Select-String, and Get-Process. " +
			"Multi-line commands are supported. To pass text literally, single-quote it ('...') or use a here-string (@'...'@): inside double quotes PowerShell treats the backtick as an escape character, " +
			"so a value containing backticks, or Markdown such as `code` or **bold**, is altered or fails to parse. Bash heredocs (<< 'EOF') are not PowerShell syntax; write the text to a file and pass the path instead. " +
			"Returns stdout and stderr already captured together, so never add 2>&1: in PowerShell that operator wraps each error line in an ErrorRecord and mangles the message you were trying to read."
	case platform.ShellCmd:
		return "Execute a cmd.exe command in the working directory. Use Windows commands such as dir, findstr, and tasklist. " +
			"Returns stdout and stderr already captured together, so 2>&1 is never needed."
	case platform.ShellBash:
		return "Execute a bash command in the working directory using POSIX command syntax. " +
			"Returns stdout and stderr already captured together, so 2>&1 is never needed."
	default:
		return "Execute an sh command in the working directory using POSIX command syntax. " +
			"Returns stdout and stderr already captured together, so 2>&1 is never needed."
	}
}

type runCommandArgs struct {
	Description         string `json:"description"`
	Command             string `json:"command"`
	CWD                 string `json:"cwd"`
	PermissionRationale string `json:"permission_rationale"`
	TimeoutSeconds      int    `json:"timeout_seconds"`
	Background          bool   `json:"background"`
	ExpectedSeconds     int    `json:"expected_seconds"`
	NotifyOnFinish      *bool  `json:"notify_on_finish"`
}

func (a runCommandArgs) wantsWake() bool {
	return a.NotifyOnFinish == nil || *a.NotifyOnFinish
}

func executeRunCommandWithShell(ctx context.Context, argsJSON string, env *tooling.Env, commandShell platform.Shell) (string, error) {
	args, err := tooling.ParseArgs[runCommandArgs](argsJSON)
	if err != nil {
		return "", err
	}
	args.Description = tooling.TaskDescription(args.Description)
	if env == nil {
		return "", fmt.Errorf("run_command requires a workspace environment")
	}
	if args.CWD != "" {
		cwd := args.CWD
		if !filepath.IsAbs(cwd) {
			cwd = filepath.Join(env.CWD, cwd)
		}
		cwd = filepath.Clean(cwd)
		fi, err := os.Stat(cwd)
		if err != nil || !fi.IsDir() {
			return "", fmt.Errorf("command cwd is not a directory: %s", cwd)
		}
		copyEnv := *env
		copyEnv.CWD = cwd
		env = &copyEnv
	}

	if args.Background {
		return startBackgroundCommand(ctx, args, env)
	}

	timeout := defaultForegroundTimeoutSeconds
	if args.TimeoutSeconds > 0 {
		timeout = args.TimeoutSeconds
	}

	started := time.Now()
	sc, err := startForegroundContext(ctx, args.Command, env, commandShell)
	if err != nil {
		return fmt.Sprintf("command failed: %v", err), nil
	}

	remaining := time.Duration(timeout)*time.Second - time.Since(started)
	if remaining < 0 {
		remaining = 0
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()

	select {
	case <-sc.waited:
		return sc.completedResult(), nil

	case <-ctx.Done():
		if sc.finished() {
			return sc.completedResult(), nil
		}
		return sc.terminate(cancelledNotice(sc)), nil

	case <-timer.C:
		// A command can exit in the same instant the timer fires, and select
		// picks at random among ready cases: ask before declaring it long-lived.
		if sc.finished() {
			return sc.completedResult(), nil
		}
		adopted, adoptErr := adoptForeground(ctx, sc, args, env)
		if adopted != nil {
			return joinNotice(adoptionNotice(adopted.snap, timeout, args.Description), adopted.prefix), nil
		}
		return sc.terminate(terminationNotice(timeout, adoptErr)), nil
	}
}

// joinNotice keeps the notice ahead of the output. The tool output ceiling
// truncates from the end, so a notice placed after a long log is the first
// thing the model loses.
func joinNotice(notice, output string) string {
	if output == "" {
		return notice
	}
	return notice + "\n\n" + output
}

// adoptionNotice tells the model that nothing was cancelled, names the task it
// now owns, and closes the door on the retry loop a bare timeout used to invite.
func adoptionNotice(snap bgtask.Snapshot, timeout int, title string) string {
	if title != "" {
		title = "Task title: " + title + "\n"
	}
	wake := "Nothing will wake you when it finishes here; collect the result yourself."
	if snap.NotifyOnFinish {
		wake = "You will be woken with the outcome when it finishes, so you need not wait for it."
	}
	return fmt.Sprintf(
		"Command still running after %s. It was NOT cancelled: it now runs as background task %s (hard timeout %s).\n"+
			"%sFollow it with %s task_id=%q, %s, or terminate it with %s. Its stdout and stderr are both captured there, so an error will show up in that output.\n"+
			"Do NOT start this work a second time while %s runs: not the same command with a larger timeout_seconds, not a variant with different flags, not another tool that does the same job. "+
			"A second copy fights this one for the same ports, locks and files, and wrecks what the first one is halfway through. Wait for it, read its output, or stop it first.\n"+
			"%s\n"+
			"Output captured so far:",
		humanSeconds(timeout), snap.ID, humanSeconds(snap.TimeoutSeconds), title,
		ToolBackgroundOutput, snap.ID, ToolBackgroundWait, ToolBackgroundStop, snap.ID, wake,
	)
}

// terminationNotice explains the one case where a long-lived command really is
// killed: nothing was available to take ownership of it.
func terminationNotice(timeout int, reason error) string {
	because := ""
	if reason != nil {
		because = fmt.Sprintf(" (could not hand it over: %v)", reason)
	}
	return fmt.Sprintf(
		"Command exceeded its %s foreground timeout and its whole process group was terminated%s.\n"+
			"Re-run it with background: true and an honest expected_seconds estimate, not with a larger timeout_seconds.\n"+
			"Output captured before the timeout:",
		humanSeconds(timeout), because,
	)
}

// cancelledNotice covers a turn the operator stopped.
func cancelledNotice(sc *startedCommand) string {
	elapsed := int(time.Since(sc.startedAt).Round(time.Second) / time.Second)
	return fmt.Sprintf(
		"Command cancelled after %s; its whole process group was terminated.\nOutput captured before the cancellation:",
		humanSeconds(elapsed),
	)
}
