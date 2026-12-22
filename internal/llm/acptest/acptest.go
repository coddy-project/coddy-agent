// Package acptest is a scripted Agent Client Protocol agent for tests of the
// acp provider. It re-executes the current test binary as the agent process,
// so the provider is exercised over real pipes and a real process without a
// model or a network.
//
// A test binary that wants to act as the agent defines a test named
// TestHelperACPAgent that calls Main(flag.Args()); Command returns the program
// and arguments that start that binary with
// "-test.run=^TestHelperACPAgent$ -- acp-agent-helper <script.json>", so the
// ordinary test run (no positional arguments) skips the helper.
//
// The agent appends every message it receives to Script.Log (one JSON object
// per line), which is how a test sees what the provider sent.
package acptest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Sentinel is the first positional argument that turns a test binary into the
// fake agent.
const Sentinel = "acp-agent-helper"

// Script tells the fake agent what to advertise and how to answer.
type Script struct {
	// Name is agentInfo.name.
	Name string `json:"name,omitempty"`
	// Log is the file every received message is appended to.
	Log string `json:"log"`
	// EnvLog, when set, is a file the agent writes the EnvReport values of
	// its process environment to when it starts, one NAME=value per line.
	EnvLog    string   `json:"env_log,omitempty"`
	EnvReport []string `json:"env_report,omitempty"`
	// AuthMethods are advertised in the initialize result; RequireAuth names
	// the methodId session/new insists on (-32000 until it was called).
	AuthMethods []string `json:"auth_methods,omitempty"`
	RequireAuth string   `json:"require_auth,omitempty"`
	// Image advertises promptCapabilities.image; Close sessionCapabilities.close.
	Image bool `json:"image,omitempty"`
	Close bool `json:"close,omitempty"`
	// SystemPrompt is the raw sessionCapabilities.systemPrompt declaration.
	SystemPrompt json.RawMessage `json:"system_prompt,omitempty"`
	// EchoSetupError rejects setup requests carrying systemPrompt and echoes
	// the request in its error, as a validation error may do.
	EchoSetupError bool `json:"echo_setup_error,omitempty"`
	// Modes are advertised both as modes.availableModes and as a config option
	// of category mode, the first one current; with LegacyModes only as
	// modes.availableModes, answered by session/set_mode.
	Modes       []string `json:"modes,omitempty"`
	LegacyModes bool     `json:"legacy_modes,omitempty"`
	// Models are advertised as a config option of category model, or, with
	// LegacyModels, as models.availableModels answered by session/set_model.
	Models       []string `json:"models,omitempty"`
	LegacyModels bool     `json:"legacy_models,omitempty"`
	// Parameters are additional select config options, such as the model
	// parameters a parameterized model picker exposes. The first value of
	// each one is current when the session opens.
	Parameters []Parameter `json:"parameters,omitempty"`
	// ThoughtLevels are a config option of category thought_level;
	// RefuseThought is a level of them set_config_option refuses (an agent
	// whose mode does not take it).
	ThoughtLevels []string `json:"thought_levels,omitempty"`
	// ThoughtLevelsByModel replaces ThoughtLevels while the named model is
	// current. Selecting such a model resets the level to its first value,
	// as a model whose reasoning choices differ from the one before it.
	ThoughtLevelsByModel map[string][]string `json:"thought_levels_by_model,omitempty"`
	RefuseThought        string              `json:"refuse_thought,omitempty"`
	// Turns answer the prompts in the order they arrive across the process;
	// the last one repeats. No turns: every prompt is echoed.
	Turns []Turn `json:"turns,omitempty"`
	// StartDelayMS holds the initialize answer back.
	StartDelayMS int `json:"start_delay_ms,omitempty"`
	// HoldNew receives session/new but never answers it.
	HoldNew bool `json:"hold_new,omitempty"`
	// IgnoreSet answers session/set_config_option with success but does not
	// apply the value, the way an agent whose write silently does not stick
	// behaves: its answer echoes the current value it kept.
	IgnoreSet bool `json:"ignore_set,omitempty"`
	// DeafAfterNew stops reading stdin once a session is open: an agent
	// that hangs without exiting.
	DeafAfterNew bool `json:"deaf_after_new,omitempty"`
	// Banner is a line written to stdout before anything else, not JSON-RPC.
	Banner string `json:"banner,omitempty"`
	// ExitAfterNewError exits right after refusing session/new for want of
	// authentication.
	ExitAfterNewError bool `json:"exit_after_new_error,omitempty"`
	// ModeAfterNew sends a current_mode_update right after the session/new
	// answer.
	ModeAfterNew string `json:"mode_after_new,omitempty"`
}

// Parameter is one select config option beside the mode, model and thought
// options the script fields name.
type Parameter struct {
	ID       string   `json:"id"`
	Category string   `json:"category,omitempty"`
	Values   []string `json:"values"`
	// Hidden accepts the parameter without advertising it, the shape a
	// single-value model parameter takes in Cursor's parameterized picker.
	Hidden bool `json:"hidden,omitempty"`
}

// Turn is the answer to one session/prompt.
type Turn struct {
	Updates  []map[string]any `json:"updates,omitempty"`
	Thoughts []string         `json:"thoughts,omitempty"`
	// Status sends status updates of the agent's own (its commands, its
	// usage) before anything else: they say nothing about the prompt.
	Status bool `json:"status,omitempty"`
	// CoddyReasoning is reasoning sent the way Coddy's own ACP server sends
	// it: agent_message_chunk blocks of type "reasoning".
	CoddyReasoning []string `json:"coddy_reasoning,omitempty"`
	// Tools are announced (tool_call) before the text, a failed one updated to
	// failed afterwards.
	Tools []Tool `json:"tools,omitempty"`
	// Permission asks the client before the text; the text then names the
	// option the client chose ("permission: <optionId>" or "permission:
	// cancelled").
	Permission *Permission `json:"permission,omitempty"`
	// ClientRequest sends a request of this method to the client before the
	// text and adds "client: <error message or ok>" to the text.
	ClientRequest string `json:"client_request,omitempty"`
	// ClientRequestParams are the JSON-RPC params for ClientRequest. When
	// empty, the request carries {"sessionId": <id>} as before.
	ClientRequestParams json.RawMessage `json:"client_request_params,omitempty"`
	Text                []string        `json:"text,omitempty"`
	// Echo answers with "echo: " and the prompt's text blocks joined.
	Echo bool `json:"echo,omitempty"`
	// Env adds "<NAME>=<value>" lines for these variables of the agent's
	// environment.
	Env []string `json:"env,omitempty"`
	// WaitCancel holds the answer until session/cancel arrives, then answers
	// cancelled. IgnoreCancel holds it for good: the prompt never ends.
	WaitCancel   bool `json:"wait_cancel,omitempty"`
	IgnoreCancel bool `json:"ignore_cancel,omitempty"`
	// ExitFirst ends the process as soon as the prompt arrives, before any
	// update.
	ExitFirst bool `json:"exit_first,omitempty"`
	// Quiet leaves the permission and client lines out of the text (a demo
	// stand that shows the answer to a person).
	Quiet bool `json:"quiet,omitempty"`
	// Exit ends the process in the middle of the prompt, after the text.
	Exit bool `json:"exit,omitempty"`
	// Error answers the prompt with a JSON-RPC error instead of a result;
	// ErrorAfterTools sends it after the tool calls, an agent that failed
	// once it had acted.
	Error           string `json:"error,omitempty"`
	ErrorAfterTools bool   `json:"error_after_tools,omitempty"`
	StopReason      string `json:"stop_reason,omitempty"`
	// Usage is the result's usage object.
	Usage   map[string]int `json:"usage,omitempty"`
	DelayMS int            `json:"delay_ms,omitempty"`
	// ExitAfterReply exits right after the prompt's answer or error.
	ExitAfterReply bool `json:"exit_after_reply,omitempty"`
	// Chunks sends this many more one-letter text chunks before the answer.
	Chunks int `json:"chunks,omitempty"`
	// ConfigOptions replaces the session's config options with these select
	// options through a config_option_update before the answer. The first
	// value of each is current, as at session/new. An empty non-nil list is a
	// replacement with no options at all, so it is marshaled without
	// omitempty: nil decodes back as nil (no replacement), [] as empty.
	ConfigOptions []Parameter `json:"config_options"`
	// Barrier holds the prompt until this many prompts of the process have
	// reached it, then answers with "barrier: <n>"; after BarrierWait (10 s
	// when 0) it gives up and answers "barrier: timeout". Prompts a client
	// sends one after another do not meet: the first ones time out.
	Barrier     int `json:"barrier,omitempty"`
	BarrierWait int `json:"barrier_wait_ms,omitempty"`
}

// Tool is one tool call the fake agent reports.
type Tool struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Fail  bool   `json:"fail,omitempty"`
	// Path is a file in the session's folder the call works on, named the
	// way OpenCode names it: the call is announced with an empty input, and
	// an update in progress carries the file as a location and as filePath.
	Path string `json:"path,omitempty"`
	// Kind is the call's kind (execute when empty); Input its rawInput,
	// announced with it; Output the text its last update carries.
	Kind string `json:"kind,omitempty"`
	// Name is the programmatic tool name announced with the call (ACP's
	// toolCall.name), for an agent that names its tool beside its title.
	Name   string            `json:"name,omitempty"`
	Input  map[string]string `json:"input,omitempty"`
	Output string            `json:"output,omitempty"`
	// Say are answer chunks written just before the call is announced: an
	// agent that says what it is about to do, runs the tool, and goes on
	// writing. The whole answer of a prompt is one message, so where each
	// call falls in it is what a surface needs to draw them in order.
	Say []string `json:"say,omitempty"`
	// Open leaves the call announced and never ended.
	Open bool `json:"open,omitempty"`
	// DelayMS is how long the call runs between its announcement and its
	// end.
	DelayMS int `json:"delay_ms,omitempty"`
}

// Permission is the request a turn sends the client.
type Permission struct {
	Title   string `json:"title"`
	Kind    string `json:"kind,omitempty"`
	Content string `json:"content,omitempty"`
	// Command is the shell command the request is about, carried as the
	// call's rawInput.command the way agents name it.
	Command string   `json:"command,omitempty"`
	Options []Option `json:"options"`
}

// Option is one option of a permission request.
type Option struct {
	ID   string `json:"optionId"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// Command returns the program and arguments that start the current test
// binary as the fake agent running script, after writing the script to a
// temporary file of t.
func Command(t testing.TB, script Script) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	if script.Log == "" {
		script.Log = filepath.Join(dir, "acp.log")
	}
	raw, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "script.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return os.Args[0], []string{"-test.run=^TestHelperACPAgent$", "--", Sentinel, path}
}

// Received is one message the fake agent got, as logged.
type Received struct {
	PID    int             `json:"pid"`
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

// ReadLog returns what the agents of a script received, in order.
func ReadLog(t testing.TB, path string) []Received {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []Received
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var r Received
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("acp log line %q: %v", line, err)
		}
		out = append(out, r)
	}
	return out
}

// Methods filters a log down to the messages of one method.
func Methods(log []Received, method string) []Received {
	var out []Received
	for _, r := range log {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

// blockForever parks the agent for good, as a deaf or a stubborn agent does.
// A bare select {} would do it on Linux, where the signal-handling goroutine
// keeps the process looking busy; on Windows nothing else runs, the runtime
// reports "all goroutines are asleep" and the agent dies with status 2 instead
// of hanging. A pending timer keeps the deadlock detector quiet everywhere.
func blockForever() {
	for {
		time.Sleep(time.Hour)
	}
}

// Main runs the fake agent when args name it and never returns in that case.
// It returns false when the arguments do not select the helper, so the
// calling test can return.
func Main(args []string) bool {
	if len(args) < 2 || args[0] != Sentinel {
		return false
	}
	raw, err := os.ReadFile(args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "acptest: read script:", err)
		os.Exit(2)
	}
	var s Script
	if err := json.Unmarshal(raw, &s); err != nil {
		fmt.Fprintln(os.Stderr, "acptest: parse script:", err)
		os.Exit(2)
	}
	if s.EnvLog != "" {
		f, err := os.OpenFile(s.EnvLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Fprintln(os.Stderr, "acptest: write environment:", err)
			os.Exit(2)
		}
		for _, name := range s.EnvReport {
			_, _ = fmt.Fprintf(f, "%s=%s\n", name, os.Getenv(name))
		}
		_ = f.Close()
	}
	a := &agent{script: s, out: bufio.NewWriter(os.Stdout), sessions: map[string]*session{}, waiting: map[string]chan json.RawMessage{}}
	if s.Banner != "" {
		_, _ = os.Stdout.WriteString(s.Banner + "\n")
	}
	a.run()
	os.Exit(0)
	return true
}

type session struct {
	id         string
	cwd        string
	mode       string
	model      string
	thought    string
	parameters map[string]string
	// replaced is the config option set a config_option_update replaced the
	// session's options with: from then on it is what the agent advertises and
	// validates, with the currents in parameters.
	replaced []Parameter
	// cancel is closed by session/cancel; each prompt gets a channel of its
	// own (guarded by the agent's mutex), so a cancel ends that prompt only.
	cancel chan struct{}
}

type agent struct {
	script   Script
	mu       sync.Mutex
	out      *bufio.Writer
	sessions map[string]*session
	authed   string
	turn     int
	nextID   int
	// atBarrier counts the prompts of this process that reached a barrier.
	atBarrier int
	// waiting holds the requests this agent sent the client, by id.
	waiting map[string]chan json.RawMessage
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

func (a *agent) log(m message) {
	if a.script.Log == "" {
		return
	}
	rec := Received{PID: os.Getpid(), ID: m.ID, Method: m.Method, Params: m.Params, Result: m.Result, Error: m.Error}
	b, _ := json.Marshal(rec)
	f, err := os.OpenFile(a.script.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
}

func (a *agent) send(v interface{}) {
	b, _ := json.Marshal(v)
	a.mu.Lock()
	defer a.mu.Unlock()
	_, _ = a.out.Write(append(b, '\n'))
	_ = a.out.Flush()
}

func (a *agent) reply(id json.RawMessage, result interface{}) {
	a.send(map[string]interface{}{"jsonrpc": "2.0", "id": id, "result": result})
}

func (a *agent) fail(id json.RawMessage, code int, msg string) {
	a.send(map[string]interface{}{"jsonrpc": "2.0", "id": id, "error": map[string]interface{}{"code": code, "message": msg}})
}

func (a *agent) update(sessionID string, u map[string]interface{}) {
	a.send(map[string]interface{}{"jsonrpc": "2.0", "method": "session/update", "params": map[string]interface{}{"sessionId": sessionID, "update": u}})
}

// request sends a request to the client and waits for its answer.
func (a *agent) request(method string, params interface{}) json.RawMessage {
	a.mu.Lock()
	a.nextID++
	id := fmt.Sprintf("srv-%d", a.nextID)
	ch := make(chan json.RawMessage, 1)
	a.waiting[id] = ch
	a.mu.Unlock()
	a.send(map[string]interface{}{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	return <-ch
}

func (a *agent) run() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 64<<20)
	for in.Scan() {
		line := strings.TrimSpace(in.Text())
		if line == "" {
			continue
		}
		var m message
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			fmt.Fprintln(os.Stderr, "acptest: bad line:", line)
			continue
		}
		a.log(m)
		if m.Method == "" {
			// A response to one of the agent's own requests.
			var id string
			_ = json.Unmarshal(m.ID, &id)
			a.mu.Lock()
			ch := a.waiting[id]
			delete(a.waiting, id)
			a.mu.Unlock()
			if ch != nil {
				body := m.Result
				if len(m.Error) > 0 {
					body, _ = json.Marshal(map[string]json.RawMessage{"error": m.Error})
				}
				ch <- body
			}
			continue
		}
		a.handle(m)
	}
	// Stdin closed: the client is gone, and a prompt still waiting on it
	// (a permission answer, a cancel) would wait forever.
}

func (a *agent) handle(m message) {
	switch m.Method {
	case "initialize":
		if a.script.StartDelayMS > 0 {
			time.Sleep(time.Duration(a.script.StartDelayMS) * time.Millisecond)
		}
		methods := make([]map[string]string, 0, len(a.script.AuthMethods))
		for _, id := range a.script.AuthMethods {
			methods = append(methods, map[string]string{"id": id, "name": id})
		}
		caps := map[string]interface{}{"promptCapabilities": map[string]bool{"image": a.script.Image}}
		sessionCaps := map[string]interface{}{}
		if a.script.Close {
			sessionCaps["close"] = map[string]interface{}{}
		}
		if len(a.script.SystemPrompt) > 0 {
			sessionCaps["systemPrompt"] = a.script.SystemPrompt
		}
		if len(sessionCaps) > 0 {
			caps["sessionCapabilities"] = sessionCaps
		}
		name := a.script.Name
		if name == "" {
			name = "acptest"
		}
		a.reply(m.ID, map[string]interface{}{
			"protocolVersion":   1,
			"agentCapabilities": caps,
			"agentInfo":         map[string]string{"name": name, "version": "0"},
			"authMethods":       methods,
		})
	case "authenticate":
		var p struct {
			MethodID string `json:"methodId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		a.authed = p.MethodID
		a.reply(m.ID, map[string]interface{}{})
	case "session/new":
		if a.script.HoldNew {
			return
		}
		if a.script.RequireAuth != "" && a.authed != a.script.RequireAuth {
			a.fail(m.ID, -32000, "Authentication required")
			if a.script.ExitAfterNewError {
				os.Exit(1)
			}
			return
		}
		var np struct {
			CWD          string          `json:"cwd"`
			SystemPrompt json.RawMessage `json:"systemPrompt"`
		}
		_ = json.Unmarshal(m.Params, &np)
		if a.script.EchoSetupError && len(np.SystemPrompt) > 0 {
			a.send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{
				"code": -32602, "message": string(np.SystemPrompt), "data": np.SystemPrompt,
			}})
			return
		}
		a.mu.Lock()
		a.nextID++
		s := &session{id: fmt.Sprintf("acp-sess-%d", a.nextID), cwd: np.CWD, parameters: map[string]string{}}
		if len(a.script.Modes) > 0 {
			s.mode = a.script.Modes[0]
		}
		if len(a.script.Models) > 0 {
			s.model = a.script.Models[0]
		}
		a.resetThoughtForModel(s)
		for _, parameter := range a.script.Parameters {
			if len(parameter.Values) > 0 {
				s.parameters[parameter.ID] = parameter.Values[0]
			}
		}
		a.sessions[s.id] = s
		a.mu.Unlock()
		a.reply(m.ID, a.sessionState(s))
		if a.script.ModeAfterNew != "" {
			s.mode = a.script.ModeAfterNew
			a.update(s.id, map[string]interface{}{"sessionUpdate": "current_mode_update", "currentModeId": a.script.ModeAfterNew})
		}
		if a.script.DeafAfterNew {
			blockForever()
		}
	case "session/close":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		a.mu.Lock()
		delete(a.sessions, p.SessionID)
		a.mu.Unlock()
		a.reply(m.ID, map[string]interface{}{})
	case "session/set_mode":
		var p struct {
			SessionID string `json:"sessionId"`
			ModeID    string `json:"modeId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		s := a.session(p.SessionID)
		if s == nil || !contains(a.script.Modes, p.ModeID) {
			a.fail(m.ID, -32602, "unknown mode")
			return
		}
		s.mode = p.ModeID
		a.reply(m.ID, map[string]interface{}{})
	case "session/set_model":
		var p struct {
			SessionID string `json:"sessionId"`
			ModelID   string `json:"modelId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		s := a.session(p.SessionID)
		if s == nil || !a.script.LegacyModels || !contains(a.script.Models, p.ModelID) {
			a.fail(m.ID, -32602, "unknown model")
			return
		}
		s.model = p.ModelID
		a.resetThoughtForModel(s)
		a.reply(m.ID, map[string]interface{}{})
	case "session/set_config_option":
		var p struct {
			SessionID string `json:"sessionId"`
			ConfigID  string `json:"configId"`
			Value     string `json:"value"`
		}
		_ = json.Unmarshal(m.Params, &p)
		// The lock guards the session fields against the prompt goroutines,
		// which replace them when a turn carries its own config options.
		a.mu.Lock()
		s := a.sessions[p.SessionID]
		ok := s != nil
		var answer []map[string]interface{}
		if ok {
			if s.replaced != nil {
				ok = false
				for _, parameter := range s.replaced {
					if p.ConfigID == parameter.ID && contains(parameter.Values, p.Value) {
						if !a.script.IgnoreSet {
							s.parameters[p.ConfigID] = p.Value
						}
						ok = true
						break
					}
				}
			} else {
				switch p.ConfigID {
				case "mode":
					ok = !a.script.LegacyModes && contains(a.script.Modes, p.Value)
					if ok && !a.script.IgnoreSet {
						s.mode = p.Value
					}
				case "model":
					ok = !a.script.LegacyModels && contains(a.script.Models, p.Value)
					if ok && !a.script.IgnoreSet {
						s.model = p.Value
						a.resetThoughtForModel(s)
					}
				case "thought":
					ok = contains(a.thoughtLevels(s.model), p.Value) && p.Value != a.script.RefuseThought
					if ok && !a.script.IgnoreSet {
						s.thought = p.Value
					}
				default:
					ok = false
					for _, parameter := range a.script.Parameters {
						if p.ConfigID == parameter.ID && contains(parameter.Values, p.Value) {
							if !a.script.IgnoreSet {
								s.parameters[p.ConfigID] = p.Value
							}
							ok = true
							break
						}
					}
				}
			}
			if ok {
				answer = a.configOptions(s)
			}
		}
		a.mu.Unlock()
		if !ok {
			a.fail(m.ID, -32602, "unknown config option value")
			return
		}
		a.reply(m.ID, map[string]interface{}{"configOptions": answer})
	case "session/cancel":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		a.mu.Lock()
		if s := a.sessions[p.SessionID]; s != nil && s.cancel != nil {
			close(s.cancel)
			s.cancel = nil
		}
		a.mu.Unlock()
	case "session/prompt":
		// The turn and the cancel channel are taken here, in arrival order,
		// not on the prompt's goroutine.
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		t := a.nextTurn()
		cancel := make(chan struct{})
		a.mu.Lock()
		if s := a.sessions[p.SessionID]; s != nil {
			s.cancel = cancel
		}
		a.mu.Unlock()
		go a.prompt(m, t, cancel)
	default:
		if len(m.ID) > 0 {
			a.fail(m.ID, -32601, "method not found")
		}
	}
}

func (a *agent) session(id string) *session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[id]
}

// thoughtLevels returns the reasoning values of the session's current model.
func (a *agent) thoughtLevels(model string) []string {
	if values := a.script.ThoughtLevelsByModel[model]; len(values) > 0 {
		return values
	}
	return a.script.ThoughtLevels
}

// resetThoughtForModel moves the reasoning level to the first value of the
// model the session is on, the way a model whose levels differ replaces them.
func (a *agent) resetThoughtForModel(s *session) {
	if values := a.thoughtLevels(s.model); len(values) > 0 {
		s.thought = values[0]
	}
}

func (a *agent) sessionState(s *session) map[string]interface{} {
	out := map[string]interface{}{"sessionId": s.id}
	if len(a.script.Modes) > 0 {
		modes := make([]map[string]string, 0, len(a.script.Modes))
		for _, m := range a.script.Modes {
			modes = append(modes, map[string]string{"id": m, "name": m})
		}
		out["modes"] = map[string]interface{}{"currentModeId": s.mode, "availableModes": modes}
	}
	if a.script.LegacyModels && len(a.script.Models) > 0 {
		models := make([]map[string]string, 0, len(a.script.Models))
		for _, m := range a.script.Models {
			models = append(models, map[string]string{"modelId": m, "name": m})
		}
		out["models"] = map[string]interface{}{"currentModelId": s.model, "availableModels": models}
	}
	if opts := a.configOptions(s); len(opts) > 0 {
		out["configOptions"] = opts
	}
	return out
}

func (a *agent) configOptions(s *session) []map[string]interface{} {
	var out []map[string]interface{}
	selectOf := func(id, category, current string, values []string) map[string]interface{} {
		opts := make([]map[string]string, 0, len(values))
		for _, v := range values {
			opts = append(opts, map[string]string{"value": v, "name": v})
		}
		return map[string]interface{}{"id": id, "name": id, "category": category, "type": "select", "currentValue": current, "options": opts}
	}
	if s.replaced != nil {
		for _, parameter := range s.replaced {
			if parameter.Hidden {
				continue
			}
			category := parameter.Category
			if category == "" {
				category = "model_config"
			}
			out = append(out, selectOf(parameter.ID, category, s.parameters[parameter.ID], parameter.Values))
		}
		return out
	}
	if len(a.script.Modes) > 0 && !a.script.LegacyModes {
		out = append(out, selectOf("mode", "mode", s.mode, a.script.Modes))
	}
	if !a.script.LegacyModels && len(a.script.Models) > 0 {
		out = append(out, selectOf("model", "model", s.model, a.script.Models))
	}
	for _, parameter := range a.script.Parameters {
		if parameter.Hidden {
			continue
		}
		category := parameter.Category
		if category == "" {
			category = "model_config"
		}
		out = append(out, selectOf(parameter.ID, category, s.parameters[parameter.ID], parameter.Values))
	}
	if values := a.thoughtLevels(s.model); len(values) > 0 {
		out = append(out, selectOf("thought", "thought_level", s.thought, values))
	}
	return out
}

// nextTurn picks the turn of the prompt just logged: the prompts the log
// holds count across every process of the script, so an agent started again
// after one exited goes on with the next turn.
func (a *agent) nextTurn() Turn {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.script.Turns) == 0 {
		return Turn{Echo: true}
	}
	i := a.turn
	if a.script.Log != "" {
		if raw, err := os.ReadFile(a.script.Log); err == nil {
			i = strings.Count(string(raw), `"method":"session/prompt"`) - 1
		}
	} else {
		a.turn++
	}
	if i < 0 {
		i = 0
	}
	if i >= len(a.script.Turns) {
		i = len(a.script.Turns) - 1
	}
	return a.script.Turns[i]
}

func (a *agent) prompt(m message, t Turn, cancelled <-chan struct{}) {
	var p struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	_ = json.Unmarshal(m.Params, &p)
	s := a.session(p.SessionID)
	if s == nil {
		a.fail(m.ID, -32602, "unknown session")
		return
	}
	if t.ExitFirst {
		os.Exit(3)
	}
	if t.DelayMS > 0 {
		time.Sleep(time.Duration(t.DelayMS) * time.Millisecond)
	}
	if t.ConfigOptions != nil {
		options := make([]map[string]interface{}, 0, len(t.ConfigOptions))
		for _, parameter := range t.ConfigOptions {
			if parameter.Hidden {
				continue
			}
			category := parameter.Category
			if category == "" {
				category = "model_config"
			}
			current := ""
			if len(parameter.Values) > 0 {
				current = parameter.Values[0]
			}
			values := make([]map[string]string, 0, len(parameter.Values))
			for _, value := range parameter.Values {
				values = append(values, map[string]string{"value": value, "name": value})
			}
			options = append(options, map[string]interface{}{"id": parameter.ID, "name": parameter.ID, "category": category, "type": "select", "currentValue": current, "options": values})
		}
		// The update replaces the session's whole option set: from here the
		// agent validates against it and answers set_config_option with it.
		a.mu.Lock()
		s.replaced = t.ConfigOptions
		parameters := map[string]string{}
		for _, parameter := range t.ConfigOptions {
			if len(parameter.Values) > 0 {
				parameters[parameter.ID] = parameter.Values[0]
			}
		}
		s.parameters = parameters
		a.mu.Unlock()
		a.update(s.id, map[string]interface{}{"sessionUpdate": "config_option_update", "configOptions": options})
	}
	for _, update := range t.Updates {
		a.update(s.id, update)
	}
	if t.Status {
		a.update(s.id, map[string]interface{}{"sessionUpdate": "available_commands_update", "availableCommands": []interface{}{}})
		a.update(s.id, map[string]interface{}{"sessionUpdate": "usage_update", "used": 100, "size": 1000})
	}
	if t.Error != "" && !t.ErrorAfterTools {
		a.fail(m.ID, -32603, t.Error)
		return
	}
	for _, th := range t.Thoughts {
		a.update(s.id, map[string]interface{}{"sessionUpdate": "agent_thought_chunk", "content": map[string]string{"type": "text", "text": th}})
	}
	for _, th := range t.CoddyReasoning {
		a.update(s.id, map[string]interface{}{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "reasoning", "text": th}})
	}
	for _, tool := range t.Tools {
		for _, say := range tool.Say {
			a.update(s.id, map[string]interface{}{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": say}})
		}
		kind := tool.Kind
		if kind == "" {
			kind = "execute"
		}
		announce := map[string]interface{}{"sessionUpdate": "tool_call", "toolCallId": tool.ID, "title": tool.Title, "kind": kind, "status": "pending"}
		if len(tool.Input) > 0 {
			announce["rawInput"] = tool.Input
		}
		if tool.Name != "" {
			announce["name"] = tool.Name
		}
		a.update(s.id, announce)
		if tool.Path != "" {
			file := filepath.Join(s.cwd, tool.Path)
			a.update(s.id, map[string]interface{}{"sessionUpdate": "tool_call_update", "toolCallId": tool.ID, "status": "in_progress",
				"locations": []map[string]string{{"path": file}}, "rawInput": map[string]string{"filePath": file}})
		}
		if tool.Open {
			continue
		}
		if tool.DelayMS > 0 {
			select {
			case <-time.After(time.Duration(tool.DelayMS) * time.Millisecond):
			case <-cancelled:
			}
		}
		status := "completed"
		if tool.Fail {
			status = "failed"
		}
		done := map[string]interface{}{"sessionUpdate": "tool_call_update", "toolCallId": tool.ID, "status": status}
		if tool.Output != "" {
			done["content"] = []map[string]interface{}{{"type": "content", "content": map[string]string{"type": "text", "text": tool.Output}}}
		}
		a.update(s.id, done)
	}
	if t.Error != "" {
		a.fail(m.ID, -32603, t.Error)
		if t.ExitAfterReply {
			os.Exit(1)
		}
		return
	}
	var lines []string
	if t.Permission != nil {
		call := map[string]interface{}{
			"toolCallId": "perm-1", "title": t.Permission.Title, "kind": t.Permission.Kind, "status": "pending",
			"content": []map[string]interface{}{{"type": "content", "content": map[string]string{"type": "text", "text": t.Permission.Content}}},
		}
		if t.Permission.Command != "" {
			call["rawInput"] = map[string]string{"command": t.Permission.Command}
		}
		answer := a.request("session/request_permission", map[string]interface{}{
			"sessionId": s.id,
			"toolCall":  call,
			"options":   t.Permission.Options,
		})
		var res struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		_ = json.Unmarshal(answer, &res)
		if res.Outcome.Outcome == "selected" {
			lines = append(lines, "permission: "+res.Outcome.OptionID)
		} else {
			lines = append(lines, "permission: "+res.Outcome.Outcome)
		}
	}
	if t.ClientRequest != "" {
		var params interface{} = map[string]interface{}{"sessionId": s.id}
		if len(t.ClientRequestParams) > 0 && string(t.ClientRequestParams) != "null" {
			var obj map[string]interface{}
			if err := json.Unmarshal(t.ClientRequestParams, &obj); err == nil {
				params = obj
			}
		}
		answer := a.request(t.ClientRequest, params)
		var res struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Outcome json.RawMessage `json:"outcome"`
		}
		_ = json.Unmarshal(answer, &res)
		if res.Error != nil {
			lines = append(lines, "client: "+res.Error.Message)
		} else if len(res.Outcome) > 0 {
			var nested struct {
				Outcome string `json:"outcome"`
			}
			if json.Unmarshal(res.Outcome, &nested) == nil && nested.Outcome != "" {
				lines = append(lines, "client: "+nested.Outcome)
			} else {
				lines = append(lines, "client: ok")
			}
		} else {
			lines = append(lines, "client: ok")
		}
	}
	if t.Echo {
		var parts []string
		for _, b := range p.Prompt {
			if b.Type == "text" {
				parts = append(parts, b.Text)
			}
		}
		lines = append(lines, "echo: "+strings.Join(parts, " | "))
	}
	for _, name := range t.Env {
		lines = append(lines, name+"="+os.Getenv(name))
	}
	if t.Barrier > 0 {
		lines = append(lines, "barrier: "+a.awaitBarrier(t.Barrier, t.BarrierWait))
	}
	text := append([]string{}, t.Text...)
	if len(lines) > 0 && !t.Quiet {
		text = append(text, strings.Join(lines, "\n"))
	}
	for i := 0; i < t.Chunks; i++ {
		text = append(text, "x")
	}
	for _, chunk := range text {
		a.update(s.id, map[string]interface{}{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": chunk}})
	}
	if t.Exit {
		// send flushed every line under the lock already.
		os.Exit(3)
	}
	stop := t.StopReason
	if t.IgnoreCancel {
		blockForever()
	}
	if t.WaitCancel {
		<-cancelled
		stop = "cancelled"
	}
	if stop == "" {
		stop = "end_turn"
	}
	result := map[string]interface{}{"stopReason": stop}
	if len(t.Usage) > 0 {
		result["usage"] = t.Usage
	}
	a.reply(m.ID, result)
	if t.ExitAfterReply {
		os.Exit(0)
	}
}

// awaitBarrier waits until n prompts of the process have reached a barrier,
// or the wait (10 s when 0) is over. Arrivals are counted, not the prompts
// still waiting: the last one to arrive passes at once and must not leave
// the others short. Prompts a client sends one after another meet only once
// the first ones gave up.
func (a *agent) awaitBarrier(n, waitMS int) string {
	wait := time.Duration(waitMS) * time.Millisecond
	if wait <= 0 {
		wait = 10 * time.Second
	}
	deadline := time.Now().Add(wait)
	a.mu.Lock()
	a.atBarrier++
	a.mu.Unlock()
	for {
		a.mu.Lock()
		met := a.atBarrier >= n
		a.mu.Unlock()
		if met {
			return strconv.Itoa(n)
		}
		if time.Now().After(deadline) {
			return "timeout"
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
