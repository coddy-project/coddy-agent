// Package mcp implements an MCP (Model Context Protocol) client.
// It connects to MCP servers over stdio, streamable HTTP, or legacy SSE
// transports and exposes their tools and resources.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// ToolInfo describes a tool provided by an MCP server.
type ToolInfo struct {
	Name        string
	Description string
	InputSchema interface{}
}

// ToolImage is the decoded data of an image block an MCP tool returned.
// Index is the block's place among the image blocks of the result, from 1,
// which every note about the block uses too. MIMEType is the type the server
// declared; the agent tells the picture by its content, as read tells a file
// (internal/tools/fs PrepareImageForModel), so a picture labelled wrong is
// not lost here.
type ToolImage struct {
	Index    int
	MIMEType string
	Data     []byte
}

// ToolFile is binary content an MCP tool returned that no model is shown as
// a picture: an audio block, or an embedded resource of another type. Kind
// is "audio" or "resource" and Index the block's place among the blocks of
// its kind, from 1; a resource also carries its URI and the base name of it.
type ToolFile struct {
	Kind     string
	Index    int
	Name     string
	URI      string
	MIMEType string
	Data     []byte
}

// ToolResult is a successful tools/call result. Text holds the text blocks,
// the text of embedded resources under a line naming them and every resource
// link, in their order, with a note in place of every block left out; the
// pictures (image blocks and embedded resources of an image type) and the
// files come apart. StructuredContent is the result's structuredContent
// verbatim, empty only when absent - the field a caller
// that wants the call's value rather than its text, a nested eval, reads.
type ToolResult struct {
	Text              string
	Images            []ToolImage
	Files             []ToolFile
	StructuredContent json.RawMessage
	Links             []ResourceLink
}

// maxToolImages and maxToolImagesBytes are the most pictures, and the most
// bytes of them, one model request carries (internal/agent toolImagesMaxCount
// and toolImagesMaxBytes): a call that returned more could never show the
// model all of them, so the rest are named instead of decoded. The bytes
// bound the files of a call too, and maxToolFiles their number.
const (
	maxToolImages      = 20
	maxToolImagesBytes = 20 << 20
	maxToolFiles       = 20
)

// transportMaxMessage bounds one JSON-RPC message on the wire, on every
// transport: a line of stdio output, one event of an event stream, one
// streamable HTTP response body. A kept result marshals to ~27 MiB (20 MiB
// of pictures once base64 encoded), but the wire may legitimately carry
// blocks that overshoot the decode budget - a 15 MiB picture beside a
// 15 MiB audio is ~40 MiB - so the bound sits well above that, refusing
// only what no call could still decode.
const transportMaxMessage = 64 << 20

// evalMaxToolResultBytes bounds the raw tools/call result a nested eval
// accepts (Client.CallEvalToolResult): evals take the text and the
// structuredContent, never the pictures, so the wire payload is capped
// far under transportMaxMessage and an oversize result is refused before
// it is decoded.
const evalMaxToolResultBytes = 4 << 20

// transport delivers JSON-RPC messages to and from an MCP server. Send ships
// one client->server message; Messages streams server->client messages.
type transport interface {
	Send(ctx context.Context, data []byte) error
	Messages() <-chan []byte
	Close() error
}

// stopper is a transport whose Close starts a shutdown that ends later: a
// stdio server is given time to exit on its own before its process group is
// terminated, a streamable HTTP session is ended with a DELETE. Stopped is
// closed once that is over.
type stopper interface {
	Stopped() <-chan struct{}
}

// loser is a transport that can tell the connection is gone for good while
// its message stream stays open: a streamable HTTP server that no longer
// knows the session. Lost is closed then.
type loser interface {
	Lost() <-chan struct{}
}

// rpcResult carries one JSON-RPC outcome to a pending call.
type rpcResult struct {
	result json.RawMessage
	err    error
}

// conn is one live connection to an MCP server: the transport, the calls in
// flight and the tool list the server gave at the handshake. A Client is a
// handle on a conn; the Pool hands several handles out on one conn.
type conn struct {
	name string
	tr   transport
	log  *slog.Logger

	nextID  atomic.Int64
	pending map[interface{}]chan rpcResult
	mu      sync.Mutex

	tools     []ToolInfo
	schemas   map[string]*toolSchema
	protocol  string
	noTools   bool
	resources bool

	// done is closed by close. gone is closed by close as well, and when the
	// transport's stream ends on its own: the server exited or dropped the
	// connection, and nothing sent over it will be answered any more.
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
	gone      chan struct{}
	goneOnce  sync.Once
}

// Client is a handle on a connection to one MCP server. A client Connect (or
// NewStdioClient, NewHTTPClient, NewSSEClient) returns owns its connection:
// Close ends it. A client a Pool hands out is a lease on a connection other
// sessions may hold as well: Close gives the lease back, and the pool ends the
// connection once nothing holds it and the pool does not keep it. Either way a
// closed client refuses further calls.
type Client struct {
	name string
	conn *conn
	// release gives a pool lease back; nil for a client that owns its
	// connection.
	release func()
	closed  atomic.Bool

	// declared is the fingerprint of the declaration the client was started
	// from (TrustGate.Connect, Pool.Acquire), empty for one neither started.
	// A reconcile compares it to the declaration on disk, so a configured
	// server whose command was edited is started again.
	declared string
	// poolKey is the PoolKey a lease was taken under, empty for a client
	// that owns its connection.
	poolKey string
}

// newConn wraps a started transport, performs the MCP handshake, and caches
// the server's tool list. The transport is closed on handshake failure.
func newConn(ctx context.Context, name string, tr transport, log *slog.Logger) (*conn, error) {
	c := &conn{
		name:    name,
		tr:      tr,
		log:     log,
		pending: make(map[interface{}]chan rpcResult),
		done:    make(chan struct{}),
		gone:    make(chan struct{}),
	}

	go c.readLoop()

	if err := c.initialize(ctx); err != nil {
		c.closeAndWait()
		return nil, fmt.Errorf("mcp %s: initialize: %w", name, err)
	}

	if err := c.listTools(ctx); err != nil {
		c.closeAndWait()
		return nil, fmt.Errorf("mcp %s: list tools: %w", name, err)
	}

	return c, nil
}

// closeAndWait ends a connection whose handshake failed and returns once the
// server behind it is gone, so a failed start leaves no process behind for
// the caller's next try to run beside.
func (c *conn) closeAndWait() {
	_ = c.close()
	<-c.stopped()
}

// newClientWithTransport connects over a started transport and returns a
// client that owns the connection.
func newClientWithTransport(ctx context.Context, name string, tr transport, log *slog.Logger) (*Client, error) {
	c, err := newConn(ctx, name, tr, log)
	if err != nil {
		return nil, err
	}
	return &Client{name: name, conn: c}, nil
}

// NewStdioClient starts an MCP server subprocess and connects to it.
func NewStdioClient(ctx context.Context, name, command string, args []string, env []string, log *slog.Logger) (*Client, error) {
	if log == nil {
		log = slog.Default()
	}
	for legacy := false; ; legacy = true {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tr, err := newStdioTransport(ctx, name, command, args, env, log)
		if err != nil {
			return nil, err
		}
		tr.skipDiscovery = legacy
		client, err := newClientWithTransport(ctx, name, tr, log)
		// A legacy process may exit on a first message other than initialize.
		// newConn has reaped it. Never retry a list or tool invocation here.
		if legacy || !errors.Is(err, errProbeClosed) {
			return client, err
		}
	}
}

// NewStaticClient returns a Client carrying only a name and a fixed tool
// list, without a connection. Used by tests and stubs; CallTool fails.
func NewStaticClient(name string, tools []ToolInfo) *Client {
	return &Client{
		name: name,
		conn: &conn{
			name:    name,
			tools:   tools,
			log:     slog.Default(),
			pending: make(map[interface{}]chan rpcResult),
			done:    make(chan struct{}),
			gone:    make(chan struct{}),
		},
	}
}

// Tools returns the tools exposed by this MCP server.
func (c *Client) Tools() []ToolInfo {
	return c.conn.tools
}

// Name returns the server name.
func (c *Client) Name() string {
	return c.name
}

// Declared returns the fingerprint of the configured declaration the client
// was started from, or "" for one no trust gate started.
func (c *Client) Declared() string {
	return c.declared
}

// PoolKey returns the PoolKey a pool lease was taken under - what the server
// resolves to and, for one tied to a workspace, the workspace - or "" for a
// client that owns its connection.
func (c *Client) PoolKey() string {
	return c.poolKey
}

// Alive reports whether calls through the client can still reach the
// server: false once the client was closed, or the connection ended - the
// server exited or dropped it. A client without a connection
// (NewStaticClient) is alive until closed.
func (c *Client) Alive() bool {
	if c.closed.Load() {
		return false
	}
	select {
	case <-c.conn.gone:
		return false
	default:
		return true
	}
}

// CallTool invokes a tool on the MCP server and returns the result.
func (c *Client) CallTool(ctx context.Context, toolName, argsJSON string) (string, error) {
	result, err := c.CallToolResult(ctx, toolName, argsJSON)
	return result.Text, err
}

// CallToolResult invokes a tool and returns its text and image blocks.
func (c *Client) CallToolResult(ctx context.Context, toolName, argsJSON string) (ToolResult, error) {
	if c.closed.Load() {
		return ToolResult{}, fmt.Errorf("mcp %s: client closed", c.name)
	}
	return c.conn.callTool(ctx, toolName, argsJSON)
}

// CallEvalToolResult is CallToolResult for a nested eval: it refuses a
// tools/call result whose wire payload is over evalMaxToolResultBytes
// before decoding it, where CallToolResult takes whatever the transport
// bound let through (a picture-heavy call runs to ~27 MiB).
func (c *Client) CallEvalToolResult(ctx context.Context, toolName, argsJSON string) (ToolResult, error) {
	if c.closed.Load() {
		return ToolResult{}, fmt.Errorf("mcp %s: client closed", c.name)
	}
	result, err := c.conn.callToolRaw(ctx, toolName, argsJSON)
	if err != nil {
		return ToolResult{}, err
	}
	if len(result) > evalMaxToolResultBytes {
		return ToolResult{}, fmt.Errorf("mcp %s: tool %s: a %d-byte result is over the %d MiB eval limit",
			c.name, toolName, len(result), evalMaxToolResultBytes>>20)
	}
	return c.conn.decodeResult(toolName, result)
}

// Close lets the server go: a client that owns its connection ends it, a
// pool lease is given back. Closing twice is a no-op.
func (c *Client) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	if c.release != nil {
		c.release()
		return nil
	}
	return c.conn.close()
}

// ---- internal ----

// callTool invokes a tool over the connection and returns what its result
// carries: text, pictures, embedded resources, resource links and audio.
func (c *conn) callTool(ctx context.Context, toolName, argsJSON string) (ToolResult, error) {
	result, err := c.callToolRaw(ctx, toolName, argsJSON)
	if err != nil {
		return ToolResult{}, err
	}
	return c.decodeResult(toolName, result)
}

// callToolRaw invokes a tool and answers with its raw result; the arguments
// go to the server as the JSON the model wrote, checked rather than decoded
// into an arbitrary value.
func (c *conn) callToolRaw(ctx context.Context, toolName, argsJSON string) (json.RawMessage, error) {
	args := json.RawMessage(`{}`)
	if argsJSON != "" {
		if !json.Valid([]byte(argsJSON)) {
			return nil, fmt.Errorf("mcp callTool parse args: invalid JSON")
		}
		args = json.RawMessage(argsJSON)
	}
	return c.call(ctx, "tools/call", map[string]interface{}{
		"name":      toolName,
		"arguments": args,
	})
}

func (c *conn) decodeResult(name string, raw json.RawMessage) (ToolResult, error) {
	out, err := decodeToolResult(raw)
	if err != nil {
		return ToolResult{}, err
	}
	if schema := c.schemas[name]; schema != nil && schema.output != nil {
		if err := schema.validateOutput(out.StructuredContent); err != nil {
			return ToolResult{}, fmt.Errorf("mcp %s: %s: structuredContent does not match outputSchema", c.name, name)
		}
	}
	return out, nil
}

// decodeToolResult flattens a raw tools/call result: text, pictures,
// embedded resources, resource links and audio.
func decodeToolResult(result json.RawMessage) (ToolResult, error) {
	// Parse MCP tool result.
	var resp struct {
		ResultType json.RawMessage `json:"resultType"`
		Content    []struct {
			Type        string          `json:"type"`
			Text        string          `json:"text"`
			Data        json.RawMessage `json:"data"`
			MIMEType    json.RawMessage `json:"mimeType"`
			Resource    json.RawMessage `json:"resource"`
			URI         json.RawMessage `json:"uri"`
			Name        json.RawMessage `json:"name"`
			Title       json.RawMessage `json:"title"`
			Description json.RawMessage `json:"description"`
			Size        json.RawMessage `json:"size"`
		} `json:"content"`
		IsError           bool            `json:"isError"`
		StructuredContent json.RawMessage `json:"structuredContent"`
	}
	if bytes.Equal(bytes.TrimSpace(result), []byte("null")) {
		return ToolResult{}, errors.New("mcp: null tool result")
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return ToolResult{}, fmt.Errorf("mcp: invalid tool result: %w", err)
	}
	if err := checkResultType(resp.ResultType); err != nil {
		return ToolResult{}, err
	}

	var parts []string
	out := ToolResult{StructuredContent: resp.StructuredContent}
	binary, images, audios, resources := 0, 0, 0, 0
	// decode reads the base64 of a block within what one call keeps, or says
	// why it does not.
	decode := func(raw json.RawMessage) ([]byte, string) {
		var encoded string
		if json.Unmarshal(raw, &encoded) != nil {
			return nil, "the data is not base64"
		}
		// Decoding is bounded before it starts: the base64 of the data is a
		// third larger than the data, whatever lines wrap it.
		if base64.StdEncoding.DecodedLen(len(encoded)) > maxToolImagesBytes-binary {
			return nil, fmt.Sprintf("the call's images and files exceed %d MiB", maxToolImagesBytes>>20)
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(data) == 0 {
			return nil, "the data is not base64"
		}
		binary += len(data)
		return data, ""
	}
	// An error keeps no picture and no file, so neither is decoded.
	picture := func(raw json.RawMessage, mimeType string) {
		if resp.IsError {
			return
		}
		images++
		if len(out.Images) >= maxToolImages {
			parts = append(parts, fmt.Sprintf("[MCP image %d omitted: the call returned more than %d images]", images, maxToolImages))
			return
		}
		data, why := decode(raw)
		if why != "" {
			parts = append(parts, fmt.Sprintf("[MCP image %d omitted: %s]", images, why))
			return
		}
		out.Images = append(out.Images, ToolImage{Index: images, MIMEType: mimeType, Data: data})
	}
	file := func(f ToolFile, raw json.RawMessage) {
		if resp.IsError {
			return
		}
		if len(out.Files) >= maxToolFiles {
			parts = append(parts, fmt.Sprintf("[MCP %s %d omitted: the call returned more than %d files]", f.Kind, f.Index, maxToolFiles))
			return
		}
		data, why := decode(raw)
		if why != "" {
			parts = append(parts, fmt.Sprintf("[MCP %s %d omitted: %s]", f.Kind, f.Index, why))
			return
		}
		f.Data = data
		out.Files = append(out.Files, f)
	}
	for _, block := range resp.Content {
		switch block.Type {
		case "text":
			parts = append(parts, block.Text)
		case "image":
			picture(block.Data, jsonString(block.MIMEType))
		case "audio":
			audios++
			file(ToolFile{Kind: "audio", Index: audios, MIMEType: jsonString(block.MIMEType)}, block.Data)
		case "resource":
			resources++
			var res struct {
				URI      json.RawMessage `json:"uri"`
				MIMEType json.RawMessage `json:"mimeType"`
				Text     *string         `json:"text"`
				Blob     json.RawMessage `json:"blob"`
			}
			_ = json.Unmarshal(block.Resource, &res)
			uri, mimeType := jsonString(res.URI), jsonString(res.MIMEType)
			// A server may send both fields, the one it does not use as null
			// or empty: the data of a resource wins over an empty text.
			hasBlob := len(res.Blob) > 0 && string(res.Blob) != "null"
			switch {
			case res.Text != nil && (*res.Text != "" || !hasBlob):
				parts = append(parts, resourceHeader(resources, uri, mimeType)+"\n"+*res.Text)
			case !hasBlob:
				parts = append(parts, fmt.Sprintf("[MCP resource %d omitted: it carries neither text nor data]", resources))
			case strings.HasPrefix(mimeType, "image/"):
				picture(res.Blob, mimeType)
			default:
				file(ToolFile{Kind: "resource", Index: resources, Name: uriBaseName(uri), URI: uri, MIMEType: mimeType}, res.Blob)
			}
		case "resource_link":
			uri, name := jsonString(block.URI), jsonString(block.Name)
			if uri != "" {
				out.Links = append(out.Links, ResourceLink{URI: uri, Name: name})
			}
			parts = append(parts, resourceLink(uri, jsonString(block.Title), name,
				jsonString(block.Description), jsonString(block.MIMEType), block.Size))
		}
	}
	out.Text = strings.Join(parts, "\n")

	if resp.IsError {
		return ToolResult{}, fmt.Errorf("mcp tool error: %s", out.Text)
	}
	return out, nil
}

// jsonString is the string raw holds, or "" for anything else.
func jsonString(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// resourceHeader is the line an embedded text resource is put under.
func resourceHeader(index int, uri, mimeType string) string {
	line := fmt.Sprintf("[MCP resource %d", index)
	if uri != "" {
		line += ": " + uri
	}
	if mimeType != "" {
		line += " (" + mimeType + ")"
	}
	return line + "]"
}

// resourceLink is the text a resource link reaches the model as: its
// address, its title or name, its type and size when the server gave them,
// and its description on the next line.
func resourceLink(uri, title, name, description, mimeType string, size json.RawMessage) string {
	line := "[MCP resource link: " + uri
	if title == "" {
		title = name
	}
	if title != "" {
		line += " - " + title
	}
	var facts []string
	if mimeType != "" {
		facts = append(facts, mimeType)
	}
	var n json.Number
	if json.Unmarshal(size, &n) == nil && n != "" {
		facts = append(facts, n.String()+" bytes")
	}
	if len(facts) > 0 {
		line += " (" + strings.Join(facts, ", ") + ")"
	}
	line += "]"
	if strings.TrimSpace(description) != "" {
		line += "\n" + description
	}
	return line
}

// uriBaseName is the last element of the path of uri, "" when it has none.
func uriBaseName(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	name := path.Base(u.Path)
	if name == "." || name == "/" {
		return ""
	}
	return name
}

// close ends the connection (and, for stdio, the server's process group) and
// fails the calls still waiting for an answer. Only the first call does
// anything: the pool and a lease can end one connection at the same moment.
func (c *conn) close() error {
	c.closeOnce.Do(func() {
		close(c.done)
		c.failPending(fmt.Errorf("mcp %s: %w", c.name, errConnClosed))
		if c.tr != nil {
			c.closeErr = c.tr.Close()
		}
	})
	return c.closeErr
}

// markGone records that nothing sent over the connection is answered any more.
func (c *conn) markGone() {
	c.goneOnce.Do(func() { close(c.gone) })
}

// stopped is closed once the server behind the connection no longer runs: at
// once for a remote connection, once its process group is gone for stdio.
func (c *conn) stopped() <-chan struct{} {
	if s, ok := c.tr.(stopper); ok {
		return s.Stopped()
	}
	done := make(chan struct{})
	close(done)
	return done
}

func (c *conn) call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	c.mu.Lock()
	// A connection that ended answers nothing: fail at once rather than
	// sending into it and waiting for the caller's context.
	select {
	case <-c.gone:
		c.mu.Unlock()
		return nil, fmt.Errorf("mcp %s: %w", c.name, errConnClosed)
	default:
	}

	id := c.nextID.Add(1)
	ch := make(chan rpcResult, 1)
	c.pending[float64(id)] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, float64(id))
		c.mu.Unlock()
	}()

	msg := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if c.protocol == perRequestVersion {
		if params == nil {
			params = make(map[string]any)
		}
		params["_meta"] = requestMeta()
	}
	if params != nil {
		msg["params"] = params
	}

	if err := c.send(ctx, msg); err != nil {
		return nil, err
	}

	select {
	case res := <-ch:
		return res.result, res.err
	case <-c.gone:
		// The connection went while the call waited; an answer that made it
		// in first still wins.
		select {
		case res := <-ch:
			return res.result, res.err
		default:
			return nil, fmt.Errorf("mcp %s: %w", c.name, errConnClosed)
		}
	case <-ctx.Done():
		c.cancelStdio(id, method)
		return nil, ctx.Err()
	}
}

func (c *conn) notify(ctx context.Context, method string, params interface{}) error {
	msg := map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return c.send(ctx, msg)
}

func (c *conn) send(ctx context.Context, v map[string]any) error {
	if c.tr == nil {
		return fmt.Errorf("mcp %s: no transport (static client)", c.name)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if tr, ok := c.tr.(*streamableHTTPTransport); ok && c.protocol == perRequestVersion {
		method, _ := v["method"].(string)
		params, _ := v["params"].(map[string]any)
		headers, err := c.requestHeaders(method, params)
		if err != nil {
			return err
		}
		return tr.send(ctx, data, headers)
	}
	if tr, ok := c.tr.(*stdioTransport); ok && v["method"] != "initialize" {
		if id, request := v["id"].(int64); request {
			return tr.send(ctx, data, id)
		}
	}
	return c.tr.Send(ctx, data)
}

func (c *conn) readLoop() {
	msgs := c.messagesOrNil()
	if msgs == nil {
		return
	}
	var lost <-chan struct{}
	if l, ok := c.tr.(loser); ok {
		lost = l.Lost()
	}
	for {
		select {
		case data, ok := <-msgs:
			if !ok {
				// Transport died: fail every waiter instead of letting calls
				// hang until their ctx expires. A transport that knows why
				// its stream ended (Err) names the cause.
				err := transportErr(c.tr)
				if err == nil {
					err = fmt.Errorf("mcp %s: %w", c.name, errConnClosed)
				} else {
					err = fmt.Errorf("mcp %s: %w", c.name, err)
				}
				c.failPending(err)
				return
			}
			c.dispatch(data)
		case <-lost:
			c.failPending(fmt.Errorf("mcp %s: the server no longer knows this session", c.name))
			return
		case <-c.done:
			return
		}
	}
}

// failPending resolves every in-flight call with err.
func (c *conn) failPending(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, ch := range c.pending {
		select {
		case ch <- rpcResult{err: err}:
		default:
		}
		delete(c.pending, id)
	}
	// Wake callers only after their channels carry the transport error.
	// Otherwise call can observe gone first and lose the specific cause.
	c.markGone()
}

// transportErr reports the fatal error a transport ended its message
// stream on, when it keeps one (a stdio output line or an event stream
// over transportMaxMessage, a stream that broke); nil when the stream just
// ended with the server.
func transportErr(tr transport) error {
	if t, ok := tr.(interface{ Err() error }); ok {
		return t.Err()
	}
	return nil
}

func (c *conn) messagesOrNil() <-chan []byte {
	if c.tr == nil {
		return nil
	}
	return c.tr.Messages()
}

// dispatch routes one server->client JSON-RPC message to its pending call.
func (c *conn) dispatch(data []byte) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		if c.log != nil {
			c.log.Warn("mcp invalid json", "server", c.name)
		}
		return
	}

	// It's a response if it has an id and result/error.
	idRaw, hasID := raw["id"]
	_, hasResult := raw["result"]
	_, hasError := raw["error"]

	if !hasID || (!hasResult && !hasError) {
		// Ignore notifications from MCP servers for now.
		return
	}

	// Calls go out with numeric ids and wait under them as float64; an id
	// of any other kind answers nothing of ours.
	var id float64
	if err := json.Unmarshal(idRaw, &id); err != nil {
		return
	}

	c.mu.Lock()
	ch, ok := c.pending[id]
	c.mu.Unlock()

	if !ok {
		return
	}

	if hasResult {
		answer(ch, rpcResult{result: raw["result"]})
		return
	}
	// Propagate the JSON-RPC error object so callers see real failures
	// (unknown tool, invalid params) instead of a silent empty success.
	var rpcErr rpcError
	_ = json.Unmarshal(raw["error"], &rpcErr)
	answer(ch, rpcResult{err: fmt.Errorf("mcp %s: %w", c.name, &rpcErr)})
}

// answer hands a call its result without blocking the read loop: the call
// takes one answer, and a second one for the same id (a server that answered
// twice, or the error a response stream that ended adds after the response,
// remote.go) finds the place taken and is dropped, as it is when the call
// gave up meanwhile.
func answer(ch chan rpcResult, res rpcResult) {
	select {
	case ch <- res:
	default:
	}
}

// ---- stdio transport ----

// stdioExitGrace is how long a closed stdio server is given to exit on its
// own once its stdin is closed - the shutdown MCP asks a client to start with -
// before its process group is terminated, and stdioTermGrace how long the
// group then gets between SIGTERM and SIGKILL.
const (
	stdioExitGrace = 2 * time.Second
	stdioTermGrace = 3 * time.Second
)

// stdioTransport speaks newline-delimited JSON-RPC with a subprocess.
type stdioTransport struct {
	skipDiscovery bool
	name          string
	log           *slog.Logger
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	// writeSlot keeps one message whole on stdin while sessions sharing the
	// server send side by side (os.File serializes writes as well; the
	// transport does not lean on that): it is held for as long as one Write
	// runs. Close does not take it: closing the pipe is what wakes a write
	// stuck on a server that stopped reading.
	writeSlot chan struct{}
	msgs      chan []byte
	done      chan struct{}
	// exited is closed once the server process has been waited for, stopped
	// once Close has finished with its process group.
	exited    chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once
	// exitGrace and termGrace are stdioExitGrace and stdioTermGrace for this
	// server; a test shortens them.
	exitGrace time.Duration
	termGrace time.Duration
	// closeJob ends the Windows job object the server runs in, and with it
	// whatever of its tree is left (platform.KillTreeOnClose); a no-op
	// elsewhere.
	closeJob func()
	// readErr is the fatal error the read loop ended on - a line over
	// transportMaxMessage, a read failure - recorded before msgs closes so
	// the calls it was answering report the cause. A stream ended by Close
	// leaves it nil.
	readErr error
}

// newStdioTransport starts the subprocess on a transport-owned lifetime: the
// connect ctx only bounds the handshake (in conn.call), never the process.
// Tying the process to the caller's ctx would kill it as soon as the
// session-creating HTTP request finishes, breaking every later turn.
//
// The server runs in a process group of its own. A package runner (npx, uvx)
// starts the actual server as a child of its own, and Close has to stop that
// child as well, not only the process Coddy started.
func newStdioTransport(_ context.Context, name, command string, args []string, env []string, log *slog.Logger) (*stdioTransport, error) {
	cmd := exec.Command(command, args...)
	cmd.Env = append(os.Environ(), env...)
	platform.DetachProcessGroup(cmd)
	platform.AdaptCommand(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp %s: stdin pipe: %w", name, err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp %s: stdout pipe: %w", name, err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("mcp %s: start: %w", name, err)
	}
	closeJob, err := platform.KillTreeOnClose(cmd)
	if err != nil {
		log.Debug("mcp server runs without a kill-on-close job", "server", name, "error", err)
	}

	t := &stdioTransport{
		name:      name,
		log:       log,
		cmd:       cmd,
		stdin:     stdin,
		msgs:      make(chan []byte, 16),
		done:      make(chan struct{}),
		writeSlot: make(chan struct{}, 1),
		exited:    make(chan struct{}),
		stopped:   make(chan struct{}),
		exitGrace: stdioExitGrace,
		termGrace: stdioTermGrace,
		closeJob:  closeJob,
	}
	go func() {
		// Reap the subprocess once its stdout closes so it never lingers as
		// a zombie (probes and session teardown both end up here). msgs
		// closes first: a server wedged mid-write must not keep the calls
		// it was answering waiting on the reap.
		defer func() {
			_ = cmd.Wait()
			close(t.exited)
		}()
		defer close(t.msgs)
		// One line is one JSON-RPC message, bounded by transportMaxMessage:
		// a result bigger than the pictures a call can carry (and the eval
		// bound) is refused here rather than read without end.
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), transportMaxMessage)
		for scanner.Scan() {
			// The scanner hands its buffer out: every message takes a copy.
			line := append([]byte(nil), scanner.Bytes()...)
			select {
			case t.msgs <- line:
			case <-t.done:
				return
			}
		}
		if err := scanner.Err(); err != nil {
			if errors.Is(err, bufio.ErrTooLong) {
				err = fmt.Errorf("a line of the server output is longer than %d MiB", transportMaxMessage>>20)
			}
			log.Error("mcp read error", "server", name, "error", err)
			select {
			case <-t.done:
			default:
				t.readErr = err
			}
		}
	}()
	return t, nil
}

// Send writes one JSON-RPC message as a line, with at most one Write in
// flight so messages never interleave on the pipe. A caller still waiting
// for the writer slot leaves when its ctx ends, and the caller whose Write
// is in flight leaves the same way: that Write, which a ctx cannot
// interrupt, finishes in the background and frees the slot when it returns.
// A server that stopped reading holds the slot for every caller until the
// Write completes or Close closes the pipe, which is what wakes it.
func (t *stdioTransport) Send(ctx context.Context, data []byte) error {
	return t.send(ctx, data, 0)
}

func (t *stdioTransport) send(ctx context.Context, data []byte, cancelID int64) error {
	select {
	case t.writeSlot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	// The slot may be won by a caller whose ctx already ended (a select
	// takes a ready arm at random): hand it back instead of dispatching a
	// write nobody waits for.
	if err := ctx.Err(); err != nil {
		<-t.writeSlot
		return err
	}
	res := make(chan error)
	go func() {
		defer func() { <-t.writeSlot }()
		_, err := t.stdin.Write(append(data, '\n'))
		// An unbuffered handoff gives exactly one side responsibility for
		// cancellation. If the caller left during Write, follow a successful
		// request with its notice before handing the pipe to the next caller.
		select {
		case res <- err:
		case <-ctx.Done():
			if err == nil && cancelID != 0 {
				_, err = fmt.Fprintf(t.stdin, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%d}}`+"\n", cancelID)
				if err != nil && t.log != nil {
					t.log.Debug("mcp cancellation failed", "server", t.name, "error", err)
				}
			}
		}
	}()
	select {
	case err := <-res:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *stdioTransport) Messages() <-chan []byte { return t.msgs }

// Err reports the error the read loop ended on - a line over
// transportMaxMessage, a read failure - or nil when the stream ended with
// the server, Close included.
func (t *stdioTransport) Err() error { return t.readErr }

// Close closes the server's stdin and returns; the rest of the shutdown
// (stop) runs in the background, and Stopped says when it is over.
func (t *stdioTransport) Close() error {
	t.closeOnce.Do(func() {
		close(t.done)
		if t.stdin != nil {
			_ = t.stdin.Close()
		}
		go t.stop()
	})
	return nil
}

// Stopped is closed once the server and its process group are gone.
func (t *stdioTransport) Stopped() <-chan struct{} { return t.stopped }

// stop ends the server the way MCP asks a client to: with stdin closed the
// server gets stdioExitGrace to exit on its own, then its process group is
// terminated. The group is terminated whether the server exited by then or
// not, since what it started - the node a package runner spawned - can
// outlive it.
func (t *stdioTransport) stop() {
	defer close(t.stopped)
	select {
	case <-t.exited:
	case <-time.After(t.exitGrace):
	}
	if err := platform.TerminateProcessGroup(t.cmd, t.termGrace); err != nil {
		t.log.Warn("mcp server process group did not stop", "server", t.name, "error", err)
	}
	t.closeJob()
	select {
	case <-t.exited:
	case <-time.After(t.termGrace):
	}
}

// ToLLMToolDefinition converts an MCP ToolInfo to an LLM tool definition.
func (t ToolInfo) ToLLMToolDefinition(serverName string) llm.ToolDefinition {
	name := serverName + "__" + t.Name
	return llm.ToolDefinition{
		Name:        name,
		Description: fmt.Sprintf("[%s] %s", serverName, t.Description),
		InputSchema: t.InputSchema,
	}
}
