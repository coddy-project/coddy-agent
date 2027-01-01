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
	toolcanvas "github.com/EvilFreelancer/coddy-agent/internal/tools/canvas"
)

// Only an approved desktop call may attach a frame to the outer result.
// I/O can run concurrently. Hook decisions share mutable agent state.
type evalDispatch struct {
	agent            *Agent
	env              *tools.Env
	mode             string
	offered          map[string]bool
	resources        map[string]bool
	mcpClients       func() []*mcp.Client
	detached         bool
	changed          bool
	desktopRemaining int
	attachLastFrame  func() error
	turn             sync.RWMutex
	mu               sync.Mutex
	cancel           context.CancelFunc
}

func (a *Agent) evalRunner(mode string, env *tools.Env) func(context.Context, string, int) (string, error) {
	return a.evalRunnerWithDesktop(mode, env, 0)
}

func (a *Agent) desktopLimit(tc llm.ToolCall) int {
	if tc.Name != tools.ToolRunEvals || !a.hasDesktopTool() {
		return 0
	}
	if a.cfg == nil || !a.cfg.ComputerUse.Scripts.AllowScripts {
		return 0
	}
	var args struct {
		Background  bool `json:"background"`
		ComputerUse bool `json:"computer_use"`
		MaxActions  *int `json:"max_actions"`
	}
	if json.Unmarshal([]byte(tc.InputJSON), &args) != nil || args.Background || !args.ComputerUse {
		return 0
	}
	if args.MaxActions == nil {
		return a.cfg.ComputerUse.Scripts.DefaultActions
	}
	if *args.MaxActions < 1 || *args.MaxActions > a.cfg.ComputerUse.Scripts.MaxActions {
		return 0
	}
	return *args.MaxActions
}

func (a *Agent) desktopEvalUnavailable(mode string, tc llm.ToolCall) bool {
	if a.desktopLimit(tc) == 0 {
		return false
	}
	if a.subagent != nil {
		return true
	}
	return !slices.ContainsFunc(a.currentToolDefinitions(mode), func(def llm.ToolDefinition) bool {
		return def.Name == tools.ToolComputerUse
	})
}

// A namesake extension must not inherit the built-in's approval or image sink.
func (a *Agent) hasDesktopTool() bool {
	t, ok := a.registry.Get(tools.ToolComputerUse)
	return tools.ComputerUseBuilt && ok && t.Source == ""
}

func (a *Agent) newEvalDispatch(mode string, env *tools.Env) *evalDispatch {
	d := &evalDispatch{
		agent: a, mode: mode, env: env, mcpClients: a.state.GetMCPClients,
		offered: make(map[string]bool), resources: make(map[string]bool),
	}
	for _, def := range a.availableToolDefinitions(mode) {
		if def.Name != tools.ToolRunEvals && def.Name != toolcanvas.ToolEdit {
			d.offered[def.Name] = true
		}
	}
	for _, name := range a.evalResourceNames(mode) {
		d.resources[name] = true
	}
	return d
}

func (a *Agent) evalRunnerWithDesktop(mode string, env *tools.Env, limit int) func(context.Context, string, int) (string, error) {
	return func(ctx context.Context, code string, timeout int) (string, error) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		d := a.newEvalDispatch(mode, env)
		d.cancel, d.desktopRemaining = cancel, limit
		if limit > 0 {
			if !d.offered[tools.ToolComputerUse] || a.subagent != nil {
				return "", errors.New("computer_use is unavailable this turn")
			}
			leased, release, err := tools.AcquireDesktop(ctx)
			if err != nil {
				return "", err
			}
			defer release()
			ctx = leased
		}
		result, err := evalscript.RunWithLimits(ctx, code, d.call, evalscript.Limits{Timeout: time.Duration(timeout) * time.Second, ComputerUse: limit > 0})
		if err == nil && d.attachLastFrame != nil {
			err = d.attachLastFrame()
		}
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
	desktop := name == tools.ToolComputerUse && a.hasDesktopTool()
	if desktop {
		if d.agent.cfg == nil || !d.agent.cfg.ComputerUse.Scripts.AllowScripts {
			return nil, errors.New("desktop scripting is disabled by computer_use.scripts.allow_scripts")
		}
		if d.desktopRemaining <= 0 || a.subagent != nil {
			return nil, fmt.Errorf("desktop action unavailable: set computer_use:true and check max_actions (default %d, maximum %d)", a.cfg.ComputerUse.Scripts.DefaultActions, a.cfg.ComputerUse.Scripts.MaxActions)
		}
		d.desktopRemaining--
		// A caught failure must not let a script continue typing or clicking
		// after focus loss, a denied action or operator intervention.
		defer func() {
			if outcome != ToolOutcomeOK {
				d.desktopRemaining = 0
				d.attachLastFrame = nil
			}
		}()
	}
	if req.WithLinks && (client == nil || req.Resource) {
		return nil, errors.New("callWithLinks requires an MCP tool")
	}
	pre, _ := a.runPreToolUseHooks(ctx, &tc, d.mode)
	if pre.blocked {
		return nil, fmt.Errorf("%s blocked by hook: %s", name, pre.reason)
	}
	if tc.InputJSON != string(args) {
		if desktop && !sameToolArgs(tc.InputJSON, string(args)) {
			return nil, errors.New("hook changed the approved desktop action")
		}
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
	// The outer permission covers only the declared desktop budget. A hook's
	// explicit ask still requires the operator to call the tool directly.
	if decision.required && (decision.forced || (!desktop && env.PermissionMode != config.PermModeBypass)) {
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
			for _, client := range d.mcpClients() {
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

// Both sinks share one slot. A failed script commits neither kind of frame.
func (d *evalDispatch) deferFrame(attach func(string, string, []byte) error) func(string, string, []byte) error {
	if attach == nil {
		return nil
	}
	return func(name, mime string, data []byte) error {
		d.attachLastFrame = func() error { return attach(name, mime, data) }
		return nil
	}
}

func (d *evalDispatch) invoke(ctx context.Context, tc llm.ToolCall, tool string, env *tools.Env) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	env.ToolCallID = tc.ID
	env.RunEvals = nil
	env.PrepareBackgroundEval = nil
	if d.detached && tool == "run_command" {
		// A nested command must not detach or be adopted on timeout.
		env.Background = nil
	}
	if tool == tools.ToolComputerUse && d.agent.hasDesktopTool() {
		env.AttachImage = d.deferFrame(env.AttachImage)
		env.AttachTransientImage = d.deferFrame(env.AttachTransientImage)
	} else {
		env.AttachImage = nil
		env.AttachTransientImage = nil
		env.DesktopContext = nil
		env.ImageRefusal = nil
	}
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
