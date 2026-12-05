package llm

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"
)

// acpExtGrace is how long a prompt that ended waits for the extension
// requests the agent sent right before its answer: an agent reports its last
// state (a todo list) and answers the prompt without waiting for the reply.
const acpExtGrace = 2 * time.Second

// ACPClientExtension answers what an agent asks of the client beyond the
// core protocol (session/update, session/request_permission): the methods of
// one vendor. A process carries the extensions its row lists in
// providers[].acp.extensions and no other; a method none of them handles is
// refused as method-not-found, as in a process with no extension at all.
type ACPClientExtension interface {
	// Handles reports whether the extension answers method.
	Handles(method string) bool
	// Extensions whose methods can wait on a person can also implement
	// Interactive(method string) bool to pause the prompt silence timer.
	// Handle answers one request of method for the prompt host describes.
	// The requests of one prompt arrive one at a time, in the order the
	// agent sent them, and ctx ends with the prompt. A nil host means no
	// prompt runs for the request: the extension answers that nobody can be
	// asked, without waiting.
	Handle(ctx context.Context, method string, params json.RawMessage, host *ACPExtHost) (any, error)
}

// ACPExtHost is the Coddy side of the prompt an extension request belongs
// to: the session's conversation, and its stream.
type ACPExtHost struct {
	// SessionID is the ACP session the prompt runs on.
	SessionID string
	// Conv is the conversation of the call, never nil; its callbacks may be.
	Conv *Conversation
	// Emit shows a row or an image in the prompt's stream, in order with what
	// the agent itself reports. Nothing is shown once the prompt ended.
	Emit func(StreamChunk)
}

var (
	acpExtMu        sync.RWMutex
	acpExtFactories = map[string]func() ACPClientExtension{}
)

// RegisterACPClientExtension makes an extension available under the name a
// row lists in providers[].acp.extensions. A package that implements one
// registers it once, before any agent starts; a process instantiates only
// the names its row asks for.
func RegisterACPClientExtension(name string, factory func() ACPClientExtension) {
	name = acpExtensionName(name)
	if name == "" || factory == nil {
		return
	}
	acpExtMu.Lock()
	acpExtFactories[name] = factory
	acpExtMu.Unlock()
}

func acpExtensionName(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// acpExtensionNames is the acp.extensions list of a row as the process is
// keyed and started by it: trimmed, lower case, each name once. Nothing else
// of the row (its command, its auth_method) loads an extension.
func acpExtensionNames(extensions []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range extensions {
		name := acpExtensionName(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// loadACPExtensions builds the extensions of a process. A name nothing
// registered is reported in the log and skipped: the agent still answers
// through the core protocol, and the methods of that name are refused.
func loadACPExtensions(names []string, log *slog.Logger) []ACPClientExtension {
	if len(names) == 0 {
		return nil
	}
	acpExtMu.RLock()
	defer acpExtMu.RUnlock()
	out := make([]ACPClientExtension, 0, len(names))
	for _, name := range names {
		factory := acpExtFactories[name]
		if factory == nil {
			log.Warn("unknown acp extension; its methods are refused", "extension", name)
			continue
		}
		out = append(out, factory())
	}
	return out
}

// extensionFor returns the extension of the process that answers method.
func (p *acpProcess) extensionFor(method string) ACPClientExtension {
	for _, ext := range p.extensions {
		if ext.Handles(method) {
			return ext
		}
	}
	return nil
}

// acpExtCall is an extension request as the router bound it to a prompt.
type acpExtCall struct {
	ext    ACPClientExtension
	method string
	params json.RawMessage
	// reply takes the answer (buffered, written once).
	reply chan acpExtReply
}

type acpExtReply struct {
	result any
	err    error
}

// refuse answers a request no prompt will answer, in its extension's words.
func (c *acpExtCall) refuse() {
	result, err := c.ext.Handle(context.Background(), c.method, c.params, nil)
	c.reply <- acpExtReply{result: result, err: err}
}

// routeExtension binds a request to a prompt before the SDK dispatches it.
func (p *acpProcess) routeExtension(ext ACPClientExtension, method string, params json.RawMessage) *acpExtCall {
	var meta struct {
		SessionID  string `json:"sessionId"`
		ToolCallID string `json:"toolCallId"`
	}
	if len(params) != 0 && json.Unmarshal(params, &meta) != nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if sink := p.extSinkLocked(meta.SessionID, meta.ToolCallID); sink != nil {
		call := &acpExtCall{ext: ext, method: method, params: params, reply: make(chan acpExtReply, 1)}
		sink.push(acpEvent{ext: call})
		return call
	}
	return nil
}

// extSinkLocked picks the prompt an extension request belongs to. A vendor's
// request may name no session: it then belongs to the prompt whose agent
// announced the tool call it names, else to the only prompt running. With
// neither, nobody can tell whose it is, and it is refused.
func (p *acpProcess) extSinkLocked(sessionID, toolCallID string) *acpSink {
	if sessionID != "" {
		return p.sinks[sessionID]
	}
	if toolCallID != "" {
		var owner *acpSink
		for _, sink := range p.sinks {
			if sink.sawTool(toolCallID) {
				if owner != nil {
					return nil
				}
				owner = sink
			}
		}
		if owner != nil {
			return owner
		}
	}
	if len(p.sinks) == 1 {
		for _, sink := range p.sinks {
			return sink
		}
	}
	return nil
}

// handleExtension answers an extension request for the SDK: with what the
// prompt it was bound to answered, or with the extension's refusal when no
// prompt took it.
func (p *acpProcess) handleExtension(ctx context.Context, call *acpExtCall) (any, *acpsdk.RequestError) {
	select {
	case reply := <-call.reply:
		return acpExtensionResponse(reply)
	case <-ctx.Done():
	case <-p.done:
	}
	result, err := call.ext.Handle(ctx, call.method, call.params, nil)
	return acpExtensionResponse(acpExtReply{result: result, err: err})
}

func acpExtensionResponse(reply acpExtReply) (any, *acpsdk.RequestError) {
	if reply.err != nil {
		return nil, acpsdk.NewInternalError(map[string]any{"error": reply.err.Error()})
	}
	return reply.result, nil
}

// acpExtCalls answers the extension requests of one prompt on a goroutine of
// its own, so the stream keeps flowing while a person decides, and one at a
// time, so what the agent reports in order (its todo list) is applied in
// that order.
type acpExtCalls struct {
	ctx  context.Context
	host *ACPExtHost

	mu          sync.Mutex
	queue       []*acpExtCall
	running     bool
	interactive bool
	cancel      context.CancelFunc
	closed      bool
	// settled is signalled when a request is answered.
	settled chan struct{}
}

func newACPExtCalls(ctx context.Context, host *ACPExtHost) *acpExtCalls {
	return &acpExtCalls{ctx: ctx, host: host, settled: make(chan struct{}, 1)}
}

// waitingOnPerson reports whether the active request can be waiting on a person.
func (a *acpExtCalls) waitingOnPerson() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.interactive
}

func (a *acpExtCalls) handle(call *acpExtCall) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		call.refuse()
		return
	}
	a.queue = append(a.queue, call)
	start := !a.running
	a.running = true
	a.mu.Unlock()
	if start {
		go a.run()
	}
}

func (a *acpExtCalls) run() {
	for {
		a.mu.Lock()
		if len(a.queue) == 0 {
			a.running = false
			a.mu.Unlock()
			a.signal()
			return
		}
		call := a.queue[0]
		a.queue = a.queue[1:]
		if ext, ok := call.ext.(interface{ Interactive(string) bool }); ok {
			a.interactive = ext.Interactive(call.method)
		}
		ctx, cancel := context.WithCancel(a.ctx)
		a.cancel = cancel
		a.mu.Unlock()
		result, err := call.ext.Handle(ctx, call.method, call.params, a.host)
		cancel()
		a.mu.Lock()
		a.interactive = false
		a.cancel = nil
		a.mu.Unlock()
		call.reply <- acpExtReply{result: result, err: err}
		a.signal()
	}
}

func (a *acpExtCalls) signal() {
	select {
	case a.settled <- struct{}{}:
	default:
	}
}

// cancelAll ends the request being answered, refuses the ones queued behind
// it and any later one: the prompt is over.
func (a *acpExtCalls) cancelAll() {
	a.mu.Lock()
	a.closed = true
	queued := a.queue
	a.queue = nil
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, call := range queued {
		call.refuse()
	}
}

// finish lets the requests of a prompt that ended run out, for at most
// grace, and cancels what is left: a person's answer nobody waits for.
func (a *acpExtCalls) finish(grace time.Duration) {
	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	for {
		a.mu.Lock()
		running := a.running
		a.mu.Unlock()
		if !running {
			break
		}
		select {
		case <-a.settled:
		case <-deadline.C:
			a.cancelAll()
			return
		}
	}
	a.cancelAll()
}
