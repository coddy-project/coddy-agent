package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/evalscript"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

// Nested calls share the turn's policy, not its transcript row, attachments
// or permission-resume state. Only the I/O runs concurrently: hook decisions
// (including a stop for the whole turn) share mutable agent state.
type evalDispatch struct {
	agent     *Agent
	env       *tools.Env
	mode      string
	offered   map[string]bool
	resources map[string]bool
	changed   bool
	turn      sync.RWMutex
	mu        sync.Mutex
	cancel    context.CancelFunc
}

func (a *Agent) evalRunner(mode string, env *tools.Env) func(context.Context, string, int) (string, error) {
	return func(ctx context.Context, code string, timeout int) (string, error) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		d := evalDispatch{agent: a, mode: mode, env: env, cancel: cancel, offered: make(map[string]bool)}
		for _, def := range a.availableToolDefinitions(mode) {
			if def.Name != tools.ToolRunEvals {
				d.offered[def.Name] = true
			}
		}
		d.resources = make(map[string]bool)
		for _, name := range a.evalResourceNames(mode) {
			d.resources[name] = true
		}
		result, err := evalscript.RunWithLimits(ctx, code, d.call, evalscript.Limits{Timeout: time.Duration(timeout) * time.Second})
		return string(result), err
	}
}

// Resource operations use the same policy names as MCP tools, but are
// never advertised to the model as callable tools or sent via tools/call.
func (a *Agent) evalResourceNames(mode string) []string {
	if !a.modeAllowsMCP(mode) {
		return nil
	}
	allowed := a.state.GetMCPToolFilter()
	clients := a.state.GetMCPClients()
	var names []string
	for _, client := range clients {
		if strings.Contains(client.Name(), "__") {
			continue
		}
		for _, method := range []string{mcp.ResourceList, mcp.ResourceRead} {
			name := client.Name() + "__" + method
			// Do not let a grant for a literal tool authorize a resource RPC.
			if allowed(client.Name(), method) && a.subagentAllows(name) && client.HasResourceMethod(method) {
				names = append(names, name)
			}
		}
	}
	// alpha_ + resources/read and alpha + _resources/read have the same
	// policy name. A grant for the latter must not authorize the former.
	return slices.DeleteFunc(names, func(name string) bool {
		server, tool, _ := strings.Cut(name, "__")
		if !strings.HasPrefix(tool, "_") {
			return false
		}
		for _, c := range clients {
			if c.Name() == server && slices.ContainsFunc(c.Tools(), func(t mcp.ToolInfo) bool { return t.Name == tool }) {
				return true
			}
		}
		return false
	})
}

func (d *evalDispatch) call(ctx context.Context, req evalscript.Request) (json.RawMessage, error) {
	name, args := req.Name, req.Args
	// Keep stateful tools exclusive for the entire check-and-execute sequence.
	// In particular a workspace switch must not race a path or grant check.
	if evalParallelIO(name) {
		d.turn.RLock()
		defer d.turn.RUnlock()
	} else {
		d.turn.Lock()
		defer d.turn.Unlock()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.agent
	tc := llm.ToolCall{ID: "eval_" + session.NewSessionID(), Name: name, InputJSON: string(args)}
	outcome := ToolOutcomeRefused
	var duration time.Duration
	defer func() {
		a.observeToolCall(name, outcome, duration)
		if a.hookStopReason != "" {
			d.cancel()
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.hookStopReason != "" {
		return nil, errors.New(a.hookStopReason)
	}
	if !strings.HasPrefix(strings.TrimSpace(tc.InputJSON), "{") {
		return nil, fmt.Errorf("%s: arguments must be an object", name)
	}
	if !a.subagentAllows(name) {
		return nil, fmt.Errorf(session.ToolResultSubagentToolFormat, name)
	}
	if reason, denied := a.toolCallRefused(d.mode, name); denied {
		return nil, errors.New(reason)
	}
	if d.changed {
		return nil, errors.New("workspace or configuration changed; start a new script with the updated tools")
	}
	client, tool, err := d.resolve(req)
	if err != nil {
		return nil, err
	}
	if err := d.checkTurn(tc); err != nil {
		return nil, err
	}
	if req.WithLinks && (client == nil || req.Resource) {
		return nil, errors.New("callWithLinks requires an MCP tool")
	}
	pre, _ := a.runPreToolUseHooks(ctx, &tc, d.mode)
	if pre.blocked {
		return nil, fmt.Errorf("%s blocked by hook: %s", name, pre.reason)
	}
	if tc.InputJSON != string(args) {
		if err := d.checkTurn(tc); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	env := *d.env
	env.PermissionMode = effectivePermMode(a.state, a.cfg)
	if err := a.checkReadOnlyHTTP(d.mode, tc, &env); err != nil {
		return nil, err
	}
	decision := a.toolPermission(ctx, tc, &env, d.mode, pre, false)
	if decision.blocked != "" {
		return nil, fmt.Errorf("%s blocked by hook: %s", name, decision.blocked)
	}
	if decision.required && (decision.forced || env.PermissionMode != config.PermModeBypass) {
		return nil, fmt.Errorf("%s requires approval; call it directly", name)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	external, _ := a.runToolExecuteHooks(ctx, tc, d.mode)
	if external.Stop {
		a.hookStopReason = stopReasonOr(external.StopReason)
		return nil, errors.New(a.hookStopReason)
	}
	if external.Blocked() {
		return nil, fmt.Errorf("%s blocked by hook: %s", name, external.Reason)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.publishExtensionEvent("tool.started", d.event(tc, "in_progress"))
	var text string
	var links []mcp.ResourceLink
	if external.Handled {
		text = external.ToolResult
		if external.ToolError != "" {
			err = errors.New(external.ToolError)
		}
	} else {
		started := time.Now()
		d.mu.Unlock()
		if client != nil {
			text, links, err = d.invokeMCP(ctx, tc, client, tool, req.Resource)
		} else {
			text, err = d.invoke(ctx, tc, tool, &env)
		}
		d.mu.Lock()
		duration = time.Since(started)
	}
	status := "completed"
	outcome = ToolOutcomeOK
	if err != nil {
		status = "failed"
		outcome = ToolOutcomeError
	}
	// Hook annotations target the model, not the script. Only the outer
	// call has a model-facing observation. Still process stop decisions.
	a.runPostToolUseHooks(ctx, tc, text, err, duration, d.mode)
	a.publishExtensionEvent("tool.finished", d.event(tc, status))
	if err != nil {
		return nil, err
	}
	var value any = text
	if client != nil && json.Valid([]byte(text)) {
		if !req.WithLinks {
			return json.RawMessage(text), nil
		}
		value = json.RawMessage(text)
	}
	if req.WithLinks {
		if links == nil {
			links = []mcp.ResourceLink{}
		}
		value = map[string]any{"value": value, "links": links}
	}
	return json.Marshal(value)
}

func (d *evalDispatch) event(tc llm.ToolCall, status string) map[string]any {
	return map[string]any{"session_id": d.env.SessionID, "call_id": tc.ID, "parent_call_id": d.env.ToolCallID, "name": tc.Name, "status": status}
}

func (d *evalDispatch) checkTurn(tc llm.ToolCall) error {
	if st := sessionStatePtr(d.agent.state); st != nil {
		if r := st.GetTurnRestriction(); r != nil {
			return checkRestrictedCall(r, tc, d.env.CWD, st.GetAdditionalDirectories(), d.agent.cfg)
		}
	}
	return nil
}

// This controls concurrency only. New session tools run exclusively by default.
func evalParallelIO(name string) bool {
	switch name {
	case "read", "glob", "grep", "print_tree", "webfetch", "websearch", "http_request", "run_command", "ssh_run_command":
		return true
	}
	return isMCPToolName(name)
}

// A server may expose additional unlisted RPC methods. Resolve only the
// advertised pair, checking the live MCP switches again before dispatch.
func (d *evalDispatch) resolve(req evalscript.Request) (*mcp.Client, string, error) {
	a := d.agent
	name := req.Name
	if (req.Resource && d.resources[name]) || (!req.Resource && d.offered[name]) {
		sep := strings.Index(name, "__")
		if req.Resource {
			// Resource methods never contain the separator, but the server
			// name may end in an underscore.
			sep = strings.LastIndex(name, "__")
		}
		if sep < 0 {
			if _, ok := a.registry.Get(name); ok {
				return nil, name, nil
			}
		} else if server, tool := name[:sep], name[sep+2:]; a.modeAllowsMCP(d.mode) && a.state.GetMCPToolFilter()(server, tool) {
			for _, client := range a.state.GetMCPClients() {
				if client.Name() != server {
					continue
				}
				if req.Resource {
					if client.HasResourceMethod(tool) {
						return client, tool, nil
					}
					continue
				}
				for _, info := range client.Tools() {
					if info.Name == tool {
						return client, tool, nil
					}
				}
			}
		}
	}
	return nil, "", fmt.Errorf("%q is unavailable in run_evals_tool", name)
}

func (d *evalDispatch) invokeMCP(ctx context.Context, tc llm.ToolCall, client *mcp.Client, tool string, resource bool) (string, []mcp.ResourceLink, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if !d.agent.state.GetMCPToolFilter()(client.Name(), tool) {
		return "", nil, fmt.Errorf("%s is disabled", tc.Name)
	}
	if resource {
		text, err := client.EvalResource(ctx, tool, tc.InputJSON)
		return text, nil, err
	}
	result, err := client.CallEvalToolResult(ctx, tool, tc.InputJSON)
	if err != nil {
		return "", nil, err
	}
	if len(result.StructuredContent) > 0 {
		return string(result.StructuredContent), result.Links, nil
	}
	if result.Text == "" && (len(result.Images) > 0 || len(result.Files) > 0) {
		return "", nil, errors.New("binary result: call the tool directly")
	}
	return result.Text, result.Links, nil
}

func (d *evalDispatch) invoke(ctx context.Context, tc llm.ToolCall, tool string, env *tools.Env) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	env.ToolCallID = tc.ID
	env.RunEvals = nil
	env.AttachImage = nil
	env.ImageRefusal = nil
	env.AttachResultDisplay = nil
	env.RecordFileObservation = nil
	env.EvalScript = true
	a := d.agent
	if filesystemWriteTool(tool) {
		env.RecordFileMutation = a.recordFileMutation
	}
	if tool == "question" {
		a.runQuestionHooks(ctx, d.mode, tc)
		a.publishExtensionEvent("question.asked", d.event(tc, "in_progress"))
		answered := waitingFor(&pendingQuestions)
		defer answered()
	}
	env.WorkspaceChanged, env.ConfigReloaded, env.ContextCompacted = false, false, false
	text, err := a.registry.Execute(ctx, tool, tc.InputJSON, env)
	if tool == "question" {
		a.publishExtensionEvent("question.answered", map[string]any{"session_id": env.SessionID, "call_id": tc.ID, "answered": err == nil})
	}
	if env.WorkspaceChanged || env.ConfigReloaded {
		d.changed = true
		d.env.CWD = env.CWD
		d.env.WorkspaceChanged = d.env.WorkspaceChanged || env.WorkspaceChanged
		d.env.ConfigReloaded = d.env.ConfigReloaded || env.ConfigReloaded
	}
	if env.ContextCompacted {
		d.env.ContextCompacted = true
	}
	return text, err
}
