package llm

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acpcursor"
)

// cursorProvider uses the ACP provider's session and transport implementation.
type cursorProvider struct{ *acpProvider }

func normalizeCursorACPInput(in ProviderInput) ProviderInput {
	if in.Type == config.CursorProviderType {
		in.cursorDefaultCommand = config.CursorACPCommandDefaulted(in.ACP)
		in.ACP = config.CursorACPConfig(in.ACP)
	}
	return in
}

func newCursorProvider(in ProviderInput) *cursorProvider {
	in = normalizeCursorACPInput(in)
	return &cursorProvider{newACPProvider(in)}
}

// cursorRequestGrace is how long a prompt that ended waits for the Cursor
// requests the agent sent right before its answer: an agent reports its last
// state (a todo list) and answers the prompt without waiting for the reply.
const cursorRequestGrace = 2 * time.Second

// cursorRequest is a Cursor request as the router bound it to a prompt.
type cursorRequest struct {
	method string
	params json.RawMessage
	// reply takes the answer (buffered, written once).
	reply chan any
}

func (c *cursorRequest) refuse() {
	c.reply <- (*acpcursor.Handler)(nil).Handle(context.Background(), c.method, c.params)
}

// routeCursorRequest binds a request to a prompt before the SDK dispatches it.
func (p *acpProcess) routeCursorRequest(method string, params json.RawMessage) *cursorRequest {
	var meta struct {
		SessionID  string `json:"sessionId"`
		ToolCallID string `json:"toolCallId"`
	}
	if len(params) != 0 && json.Unmarshal(params, &meta) != nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if sink := p.cursorSinkLocked(meta.SessionID, meta.ToolCallID); sink != nil {
		call := &cursorRequest{method: method, params: params, reply: make(chan any, 1)}
		sink.push(acpEvent{cursor: call})
		return call
	}
	return nil
}

// cursorSinkLocked picks the prompt a Cursor request belongs to. A Cursor
// request may name no session: it then belongs to the prompt whose agent
// announced the tool call it names, else to the only prompt running. With
// neither, nobody can tell whose it is, and it is refused.
func (p *acpProcess) cursorSinkLocked(sessionID, toolCallID string) *acpSink {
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

// awaitCursorReply answers a Cursor request for the SDK: with what the
// prompt returned, or without session callbacks if the connection ends.
func (p *acpProcess) awaitCursorReply(ctx context.Context, call *cursorRequest) any {
	select {
	case reply := <-call.reply:
		return reply
	case <-ctx.Done():
	case <-p.done:
	}
	return (*acpcursor.Handler)(nil).Handle(ctx, call.method, call.params)
}

// cursorRequests answers the Cursor requests of one prompt on a goroutine of
// its own, so the stream keeps flowing while a person decides, and one at a
// time, so what the agent reports in order (its todo list) is applied in
// that order.
type cursorRequests struct {
	ctx     context.Context
	handler *acpcursor.Handler

	mu          sync.Mutex
	queue       []*cursorRequest
	running     bool
	interactive bool
	cancel      context.CancelFunc
	closed      bool
	// settled is signalled when a request is answered.
	settled chan struct{}
}

func newCursorRequests(ctx context.Context, handler *acpcursor.Handler) *cursorRequests {
	return &cursorRequests{ctx: ctx, handler: handler, settled: make(chan struct{}, 1)}
}

// waitingOnPerson reports whether the active request can be waiting on a person.
func (a *cursorRequests) waitingOnPerson() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.interactive
}

func (a *cursorRequests) handle(call *cursorRequest) {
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

func (a *cursorRequests) run() {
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
		a.interactive = acpcursor.Interactive(call.method)
		ctx, cancel := context.WithCancel(a.ctx)
		a.cancel = cancel
		a.mu.Unlock()
		result := a.handler.Handle(ctx, call.method, call.params)
		cancel()
		a.mu.Lock()
		a.interactive = false
		a.cancel = nil
		a.mu.Unlock()
		call.reply <- result
		a.signal()
	}
}

func (a *cursorRequests) signal() {
	select {
	case a.settled <- struct{}{}:
	default:
	}
}

// cancelAll ends the request being answered, refuses the ones queued behind
// it and any later one: the prompt is over.
func (a *cursorRequests) cancelAll() {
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
func (a *cursorRequests) finish(grace time.Duration) {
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
