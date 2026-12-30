//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

const cursorCommandTimeout = 20 * time.Second
const cursorOutputLimit = 1 << 20

var cursorANSI = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
var cursorModelID = regexp.MustCompile(`^[[:alnum:]_][[:alnum:]_./:-]*(?:\[[[:alnum:]_.=, /:-]+\])?$`)
var cursorModelMarker = regexp.MustCompile(` \((?:current|default)(?:, (?:current|default))?\)$`)
var cursorURL = regexp.MustCompile(`https://[^\s]+`)

// Cursor owns all credential storage. Coddy invokes fixed subcommands on the
// default agent or a command from a saved Cursor row, never one posted by HTTP.
func cursorCommand(ctx context.Context, p config.ProviderConfig, args ...string) (*exec.Cmd, error) {
	if err := providerconsent.Check(providerconsent.Recipient{Kind: providerconsent.CursorCLI}); err != nil {
		return nil, err
	}
	acp := config.CursorACPConfig(p.ACP)
	command := strings.TrimSpace(acp.Command)
	if strings.HasPrefix(command, "~/") || strings.HasPrefix(command, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			command = home + command[1:]
		}
	}
	cmd := exec.CommandContext(ctx, command, args...)
	if command == "agent" && errors.Is(cmd.Err, exec.ErrNotFound) {
		cmd = exec.CommandContext(ctx, "cursor-agent", args...)
	}
	if cmd.Err != nil {
		return nil, errors.New("install Cursor Agent on the server: Cursor CLI executable not found")
	}
	mode, proxy, err := config.ParseProxySetting(p.Proxy)
	if err != nil {
		return nil, errors.New("invalid Cursor proxy setting")
	}
	// The installed CLI's HTTPS transport accepts HTTP(S) CONNECT proxies.
	if proxy != nil && proxy.Scheme != "http" && proxy.Scheme != "https" {
		return nil, errors.New("use an HTTP or HTTPS proxy URL for Cursor CLI")
	}
	env := make([]string, 0, len(os.Environ())+len(acp.Env)+10)
	add := func(key, value string) { env = append(env, key+"="+value) }
	keep := func(key string) bool {
		key = strings.ToUpper(key)
		if strings.HasSuffix(key, "_CURSOR_ADMIN_API_KEY") {
			return false
		}
		switch key {
		case "NO_OPEN_BROWSER", "FORCE_COLOR", "NO_COLOR":
			return false
		}
		if mode != config.ProxyModeInherit {
			key = strings.TrimPrefix(key, "GLOBAL_AGENT_")
			switch key {
			case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "ENVIRONMENT_VARIABLE_NAMESPACE":
				return false
			}
		}
		return true
	}
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if keep(key) {
			env = append(env, item)
		}
	}
	for key, value := range acp.Env {
		if keep(key) {
			add(key, value)
		}
	}
	if proxy != nil {
		for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "GLOBAL_AGENT_HTTPS_PROXY", "GLOBAL_AGENT_HTTP_PROXY"} {
			add(key, proxy.String())
		}
		for _, key := range []string{"NO_PROXY", "no_proxy", "GLOBAL_AGENT_NO_PROXY"} {
			add(key, "localhost,127.0.0.1,::1")
		}
	}
	add("NO_OPEN_BROWSER", "1")
	add("NO_COLOR", "1")
	cmd.Env = env
	cmd.WaitDelay = time.Second
	platform.AdaptCommand(cmd)
	platform.DetachProcessGroup(cmd)
	cmd.Cancel = func() error { return platform.TerminateProcessGroup(cmd, 250*time.Millisecond) }
	return cmd, nil
}

type cursorOutput struct {
	buf    bytes.Buffer
	size   int
	onLine func(string)
}

func (o *cursorOutput) Write(p []byte) (int, error) {
	if o.size+len(p) > cursorOutputLimit {
		return 0, errors.New("output from Cursor CLI exceeded limit")
	}
	o.size += len(p)
	n, err := o.buf.Write(p)
	if o.onLine != nil {
		for {
			i := bytes.IndexAny(o.buf.Bytes(), "\r\n")
			if i < 0 {
				break
			}
			line := o.buf.Next(i + 1)
			o.onLine(strings.TrimSpace(cursorANSI.ReplaceAllString(string(line), "")))
		}
	}
	return n, err
}

func runCursorCommand(ctx context.Context, p config.ProviderConfig, output *cursorOutput, args ...string) error {
	cmd, err := cursorCommand(ctx, p, args...)
	if err != nil {
		return err
	}
	if output != nil {
		cmd.Stdout = output
		if output.onLine != nil {
			cmd.Stderr = output
		}
	} else {
		cmd.Stdout = io.Discard
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("command %s failed; check the server's Cursor CLI installation and proxy", args[0])
	}
	if output != nil && output.onLine != nil && output.buf.Len() > 0 {
		output.onLine(strings.TrimSpace(cursorANSI.ReplaceAllString(output.buf.String(), "")))
	}
	return nil
}

func cursorAccount(ctx context.Context, p config.ProviderConfig) (bool, string, error) {
	out := &cursorOutput{}
	if err := runCursorCommand(ctx, p, out, "status", "--format", "json"); err != nil {
		return false, "", err
	}
	var status struct {
		Authenticated *bool `json:"isAuthenticated"`
		UserInfo      struct {
			Email string `json:"email"`
		} `json:"userInfo"`
	}
	if json.Unmarshal(out.buf.Bytes(), &status) != nil || status.Authenticated == nil {
		return false, "", errors.New("unrecognized status format from Cursor CLI")
	}
	if !*status.Authenticated {
		return false, "", nil
	}
	return true, strings.TrimSpace(status.UserInfo.Email), nil
}

func cursorVerificationURL(line string) string {
	for _, candidate := range cursorURL.FindAllString(line, -1) {
		u, err := url.Parse(candidate)
		if err != nil || u.User != nil || u.Fragment != "" || u.Path != "/loginDeepControl" {
			continue
		}
		if u.Host != "cursor.com" && u.Host != "www.cursor.com" {
			continue
		}
		if u.Query().Get("challenge") != "" && u.Query().Get("uuid") != "" {
			return candidate
		}
	}
	return ""
}

func listCursorModels(ctx context.Context, p config.ProviderConfig) ([]llm.ModelEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, cursorCommandTimeout)
	defer cancel()
	out := &cursorOutput{}
	if err := runCursorCommand(ctx, p, out, "models"); err != nil {
		return nil, err
	}
	return parseCursorModels(out.buf.String())
}

// The CLI currently prints human-readable IDs and names. Preserve any
// parameterized IDs as given, but do not infer options from the help example.
func parseCursorModels(output string) ([]llm.ModelEntry, error) {
	result := []llm.ModelEntry{}
	seen := map[string]bool{}
	started := false
	for _, line := range strings.Split(cursorANSI.ReplaceAllString(output, ""), "\n") {
		line = strings.TrimSpace(line)
		if !started {
			switch line {
			case "No models available for this account.":
				return result, nil
			case "Available models", "Available models:":
				started = true
			}
			continue
		}
		if strings.HasPrefix(line, "Tip:") || line == "" && len(result) > 0 {
			break
		}
		if line == "" {
			continue
		}
		id, name, _ := strings.Cut(cursorModelMarker.ReplaceAllString(line, ""), " - ")
		if !cursorModelID.MatchString(id) {
			return nil, errors.New("unrecognized model list format from Cursor CLI")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, llm.ModelEntry{ID: id, Name: name})
	}
	if len(result) == 0 {
		return nil, errors.New("unrecognized model list format from Cursor CLI")
	}
	return result, nil
}
