package gitws

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const gitToolOutputLimit = 256 << 10

type gitToolOutput struct {
	text      strings.Builder
	truncated bool
}

func (o *gitToolOutput) Write(p []byte) (int, error) {
	n := min(len(p), gitToolOutputLimit-o.text.Len())
	o.text.Write(p[:n])
	o.truncated = o.truncated || n < len(p)
	return len(p), nil
}

// A Git command can otherwise run repository-supplied hooks, filters, a
// filesystem monitor, an external diff, signing programs or a lazy fetch.
func (q ToolRequest) native(ctx context.Context, dir string) (string, error) {
	options := []string{"--no-pager", "--literal-pathspecs", "--no-optional-locks",
		"-c", "core.fsmonitor=false", "-c", "submodule.recurse=false",
		"-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "color.ui=false"}
	transfer := q.Action == "clone" || q.remoteAction() && q.Revision == ""
	protocol := ""
	if transfer {
		switch {
		case filepath.IsAbs(q.URL):
			protocol = "file"
		case strings.HasPrefix(q.URL, "ssh://"):
			protocol = "ssh"
		default:
			protocol = "https"
		}
		options = append(options, "-c", "credential.helper=", "-c", "http.followRedirects=false", "-c", "push.followTags=false", "-c", "fetch.prune=false", "-c", "fetch.writeCommitGraph=false")
	}
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="+protocol, "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
		if transfer {
			cmd.Env = append(cmd.Env, "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=yes", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
			platform.DetachFromTerminal(cmd)
			cmd.Cancel = func() error { return platform.TerminateProcessGroup(cmd, time.Second) }
		}
		cmd.WaitDelay = time.Second
		platform.AdaptCommand(cmd)
		var out, stderr gitToolOutput
		cmd.Stdout = &out
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if _, ok := err.(*exec.ExitError); ok {
				return "", fmt.Errorf("git %s: %s", args[0], redactURLCredentials(strings.TrimSpace(stderr.text.String())))
			}
			return "", err
		}
		if out.truncated {
			// Never make a policy decision from partial configuration.
			if args[0] == "config" || args[0] == "check-attr" {
				return "", fmt.Errorf("git configuration exceeds the inspection limit")
			}
			return out.text.String() + "\n[output truncated]", nil
		}
		return strings.TrimRight(out.text.String(), "\r\n"), nil
	}
	if q.Action == "status" || q.Action == "diff" || q.writes() || transfer {
		keys, err := run("config", "--null", "--list", "--name-only")
		if err != nil {
			return "", err
		}
		for key := range strings.SplitSeq(keys, "\x00") {
			if transfer && (strings.HasPrefix(key, "url.") || strings.HasPrefix(key, "http.") && key != "http.followredirects" || strings.HasPrefix(key, "credential.") && key != "credential.helper" || key == "core.sshcommand" || key == "remote.origin.vcs") {
				return "", fmt.Errorf("refusing Git transport overrides")
			}
			if q.writes() && key == "core.hookspath" {
				return "", fmt.Errorf("%s requires the configured Git hooks workflow", q.Action)
			}
			if q.Action == "commit" && key == "commit.gpgsign" || q.Action == "tag_create" && key == "tag.gpgsign" {
				if value, err := run("config", "--bool", "--get", key); err != nil || value != "false" {
					return "", fmt.Errorf("operation requires the configured Git signing workflow")
				}
			}
			// Git attributes choose filter names. Disable every configured
			// program, keeping required filters required (they must fail).
			if strings.HasPrefix(key, "filter.") && (strings.HasSuffix(key, ".clean") || strings.HasSuffix(key, ".smudge") || strings.HasSuffix(key, ".process")) {
				if strings.ContainsAny(key, "=\n\r") {
					return "", fmt.Errorf("unsafe Git filter name")
				}
				options = append(options, "-c", key+"=")
			}
			if key == "core.worktree" {
				return "", fmt.Errorf("refusing a redirected Git worktree")
			}
		}
	}
	options = append(options, "-c", "core.hooksPath="+os.DevNull)
	if transfer {
		branch := "refs/heads/" + q.Branch
		switch q.Action {
		case "clone":
			args := []string{"clone", "--no-local", "--template="}
			if q.Branch != "" {
				args = append(args, "--branch", q.Branch)
			}
			return run(append(args, "--", q.URL, ".")...)
		case "push":
			return run("push", "--no-follow-tags", "--", q.URL, branch+":"+branch)
		default:
			return run("fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--", q.URL, branch+":refs/remotes/origin/"+q.Branch)
		}
	}
	switch q.Action {
	case "init":
		return run("init", "--template=", "--initial-branch="+q.Branch, ".")
	case "tag_create":
		if _, err := run("tag", "--", q.Revision, "HEAD"); err != nil {
			return "", err
		}
		return q.Revision, nil
	case "branches":
		return run("for-each-ref", "--format=%(refname:strip=2)", "refs/heads/")
	case "refs":
		return run("for-each-ref", "--format=%(objectname) %(refname)", "refs/heads/", "refs/tags/", "refs/remotes/")
	case "tags":
		return run("for-each-ref", "--format=%(refname:strip=2)", "refs/tags/")
	case "show":
		return run("show", "--no-show-signature", "--no-ext-diff", "--no-textconv", "--no-notes", "--name-status", "--no-renames", "--format=medium", q.Revision+"^{commit}", "--")
	case "status":
		return run("status", "--porcelain=v1", "--branch", "--untracked-files=all", "--ignore-submodules=all", "--", ".")
	case "diff":
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--no-renames", "--relative"}
		if q.Staged {
			args = append(args, "--cached")
		}
		return run(append(append(args, "--"), q.Paths...)...)
	case "branch_create":
		if _, err := run("branch", "--no-track", "--", q.Branch, "HEAD"); err != nil {
			return "", err
		}
		return q.Branch, nil
	case "pull", "merge":
		out, err := run("status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=all")
		if err != nil {
			return "", err
		}
		if out != "" {
			return "", fmt.Errorf("fast-forward requires a clean checkout")
		}
		if _, err := run("merge", "--ff-only", "--no-overwrite-ignore", "--no-stat", "--no-edit", "--", q.Revision); err != nil {
			return "", err
		}
		return run("rev-parse", "HEAD")
	case "switch":
		out, err := run("status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=all")
		if err != nil {
			return "", err
		}
		if out != "" {
			return "", fmt.Errorf("switch requires a clean checkout")
		}
		if _, err := run("switch", "--no-guess", "--no-overwrite-ignore", "--", q.Branch); err != nil {
			return "", err
		}
		return q.Branch, nil
	case "add":
		attrs, err := run(append([]string{"check-attr", "-z", "filter", "--"}, q.Paths...)...)
		if err != nil {
			return "", err
		}
		fields := strings.Split(attrs, "\x00")
		if len(fields) != 3*len(q.Paths)+1 {
			return "", fmt.Errorf("cannot verify file filters")
		}
		for i := range q.Paths {
			value := fields[i*3+2]
			if value != "unspecified" && value != "unset" {
				return "", fmt.Errorf("file requires a Git filter: %q", q.Paths[i])
			}
		}
		if _, err := run(append([]string{"add", "--"}, q.Paths...)...); err != nil {
			return "", err
		}
	case "unstage":
		if _, err := run(append([]string{"reset", "--quiet", "--"}, q.Paths...)...); err != nil {
			return "", err
		}
	case "commit":
		if _, err := run("commit", "--quiet", "--no-gpg-sign", "--no-status", "-m", q.Message); err != nil {
			return "", err
		}
		return run("rev-parse", "HEAD")
	default:
		return "", fmt.Errorf("unknown Git action %q", q.Action)
	}
	return toolJSON(q.Paths)
}
