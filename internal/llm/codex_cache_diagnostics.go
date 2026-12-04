package llm

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/openai/openai-go/option"
	"github.com/tidwall/gjson"
)

const (
	codexDiagnosticMaxBytes = 8 << 20
	codexDiagnosticMaxItems = 8192
)

type codexDiagnosticKey struct{}
type codexDigest = [sha256.Size]byte

type codexWireItem struct {
	hash codexDigest
	kind string // constant from codexItemKind, never a request string
}

type codexWireShape struct {
	items                              []codexWireItem
	instructions, tools, options, keys codexDigest
}

type codexWireBaseline struct {
	shape  *codexWireShape
	scope  codexDigest
	callID uint64
}

// CodexCacheDiagnostics holds a single baseline for the sequential sends of
// one main turn loop. Do not share it between turns, routes or goroutines.
type CodexCacheDiagnostics struct {
	log      *slog.Logger
	scopeKey codexDigest
	previous codexWireBaseline
}

func NewCodexCacheDiagnostics(ctx context.Context, log *slog.Logger) *CodexCacheDiagnostics {
	if os.Getenv("CODDY_CODEX_CACHE_DIAGNOSTICS") != "1" || log == nil || !log.Enabled(ctx, slog.LevelDebug) {
		return nil
	}
	d := &CodexCacheDiagnostics{log: log}
	rand.Read(d.scopeKey[:])
	return d
}

func (d *CodexCacheDiagnostics) Reset() {
	if d != nil {
		d.previous = codexWireBaseline{}
	}
}

type CodexCacheCall struct {
	turn        *CodexCacheDiagnostics
	callID      uint64
	step, route int
	compare     bool
	sends       int
	first       codexWireBaseline
}

// Begin associates the SDK send with the main-loop call, not the turn context
// used for auxiliary requests. A recovery gets its own observation but cannot
// compare or seed a baseline. step and route are local zero-based counters.
func (d *CodexCacheDiagnostics) Begin(ctx context.Context, callID uint64, step, route int, normalStep bool) (context.Context, *CodexCacheCall) {
	if d == nil || !d.log.Enabled(ctx, slog.LevelDebug) {
		d.Reset()
		return ctx, nil
	}
	if !normalStep {
		d.Reset()
	}
	c := &CodexCacheCall{turn: d, callID: callID, step: step, route: route, compare: normalStep}
	return context.WithValue(ctx, codexDiagnosticKey{}, c), c
}

// Finish retains only the hash snapshot of a successful, single-send step.
// A retry can reach a different cache state even if the request was identical.
func (c *CodexCacheCall) Finish(success bool) {
	if c == nil {
		return
	}
	c.turn.Reset()
	if success && c.compare && c.sends == 1 && c.first.shape != nil {
		c.turn.previous = c.first
	}
	c.first = codexWireBaseline{}
}

func (c *CodexCacheCall) middleware(source codexDigest, stableLogin bool) option.Middleware {
	return func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		attempt := c.sends
		c.sends++
		ctx := req.Context()
		if !c.turn.log.Enabled(ctx, slog.LevelDebug) {
			return next(req)
		}
		shape, status := codexShape(req)
		var scope codexDigest
		if shape != nil && attempt == 0 && c.compare {
			scope = c.turn.wireScope(req, source, stableLogin)
		}
		res, err := next(req)
		// net/http sets Request.Response on every followed hop, even if the
		// chain returned to the original URL. On failure it may return no
		// request at all; do not infer direct delivery from missing evidence.
		switch {
		case res != nil && res.Request != nil && res.Request.Response != nil:
			shape, status = nil, "redirected"
		case err != nil || res == nil || res.Request == nil || res.StatusCode >= 300 && res.StatusCode < 400:
			shape, status = nil, "route_unconfirmed"
		}
		if shape == nil {
			c.turn.Reset()
		}
		c.observe(ctx, attempt, shape, status, scope)
		return res, err
	}
}

// Inspect only the scope fields on the finalized SDK request. For a stable
// binding, wireSessionID already covers the bearer subject, workspace and
// login source, and rotating the bearer alone is harmless. Otherwise compare
// only with the exact bearer (the unscoped wire ID alone is instance-stable).
func (d *CodexCacheDiagnostics) wireScope(req *http.Request, source codexDigest, stableLogin bool) codexDigest {
	h := hmac.New(sha256.New, d.scopeKey[:])
	_, _ = h.Write(source[:])
	hashCodexField(h, req.URL.String())
	hashCodexField(h, req.Host)
	hashCodexField(h, req.Header.Get("session_id"))
	hashCodexField(h, req.Header.Get("chatgpt-account-id"))
	if !stableLogin {
		hashCodexField(h, req.Header.Get("Authorization"))
	}
	var digest codexDigest
	h.Sum(digest[:0])
	return digest
}

func (c *CodexCacheCall) observe(ctx context.Context, attempt int, shape *codexWireShape, status string, scope codexDigest) {
	phase := "step"
	if !c.compare {
		phase = "recovery"
	}
	attrs := []any{"call_id", c.callID, "step", c.step, "route", c.route, "phase", phase, "send", attempt, "status", status}
	if shape != nil {
		attrs = append(attrs, "input_items", len(shape.items))
		if attempt == 0 && c.compare {
			if scope != c.turn.previous.scope {
				c.turn.Reset()
			}
			c.first = codexWireBaseline{shape: shape, scope: scope, callID: c.callID}
			if prev := c.turn.previous; prev.shape != nil {
				attrs = append(attrs, "previous_call_id", prev.callID)
				attrs = append(attrs, shape.diff(prev.shape)...)
			}
		}
	}
	c.turn.log.DebugContext(ctx, "codex cache wire", attrs...)
}

// The pinned SDK uses a bytes.Buffer after WithJSONSet and exposes an
// independent GetBody reader. Never consume, replace or rewind req.Body.
func codexShape(req *http.Request) (*codexWireShape, string) {
	if req.GetBody == nil || req.ContentLength <= 0 {
		return nil, "no_body_copy"
	}
	if req.ContentLength > codexDiagnosticMaxBytes {
		return nil, "body_limit"
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil, "unreadable"
	}
	// Allocate the known body size once. The builder gives the parser a
	// string without copying the complete SDK payload a second time.
	var body strings.Builder
	body.Grow(int(req.ContentLength))
	n, err := io.CopyN(&body, reader, req.ContentLength)
	var extra [1]byte
	var extraBytes int
	if err == nil {
		extraBytes, err = io.ReadFull(reader, extra[:])
	}
	closeErr := reader.Close()
	if err != nil && err != io.EOF || closeErr != nil {
		return nil, "unreadable"
	}
	if n+int64(extraBytes) > codexDiagnosticMaxBytes {
		return nil, "body_limit"
	}
	if n != req.ContentLength || extraBytes != 0 {
		return nil, "body_length_mismatch"
	}
	src := body.String()
	if !gjson.Valid(src) {
		return nil, "invalid_shape"
	}
	root := gjson.Parse(src)
	if !root.IsObject() {
		return nil, "invalid_shape"
	}
	shape := &codexWireShape{}
	options, keys := sha256.New(), sha256.New()
	status, hasInput := "ok", false
	var hasInstructions, hasTools bool
	root.ForEach(func(key, value gjson.Result) bool {
		// Frame the raw JSON key/value bytes so field order and spelling are
		// compared, including fields the observer doesn't know about yet.
		hashCodexField(keys, key.Raw)
		switch key.Str {
		case "input":
			if hasInput || !value.IsArray() {
				status = "invalid_shape"
				return false
			}
			hasInput = true
			value.ForEach(func(_, item gjson.Result) bool {
				if len(shape.items) == codexDiagnosticMaxItems {
					status = "item_limit"
					return false
				}
				shape.items = append(shape.items, codexWireItem{sha256.Sum256([]byte(item.Raw)), codexItemKind(item)})
				return true
			})
		case "instructions":
			if hasInstructions {
				status = "invalid_shape"
				return false
			}
			hasInstructions = true
			shape.instructions = sha256.Sum256([]byte(value.Raw))
		case "tools":
			if hasTools {
				status = "invalid_shape"
				return false
			}
			hasTools = true
			shape.tools = sha256.Sum256([]byte(value.Raw))
		default:
			hashCodexField(options, key.Raw)
			hashCodexField(options, value.Raw)
		}
		return status == "ok"
	})
	if status != "ok" {
		return nil, status
	}
	if !hasInput {
		return nil, "invalid_shape"
	}
	options.Sum(shape.options[:0])
	keys.Sum(shape.keys[:0])
	return shape, status
}

func hashCodexField(h hash.Hash, raw string) {
	var frame [24]byte
	_, _ = h.Write(append(strconv.AppendInt(frame[:0], int64(len(raw)), 10), ':'))
	_, _ = io.WriteString(h, raw)
}

func codexItemKind(item gjson.Result) string {
	kind := item.Get("type")
	if !kind.Exists() && item.Get("content").IsArray() {
		// The SDK omits type on its input-message parameter.
		switch item.Get("role").Str {
		case "user", "system", "developer", "assistant":
			return "message"
		}
	}
	switch kind.Str {
	case "message":
		return "message"
	case "function_call":
		return "function_call"
	case "function_call_output":
		return "function_call_output"
	case "reasoning":
		return "reasoning"
	default:
		return "other"
	}
}

func (s *codexWireShape) diff(prev *codexWireShape) []any {
	common := 0
	for common < min(len(s.items), len(prev.items)) && s.items[common].hash == prev.items[common].hash {
		common++
	}
	first, before, after, change := -1, "none", "none", "same"
	if common < len(prev.items) {
		first, before, change = common, prev.items[common].kind, "truncated"
	}
	if common < len(s.items) {
		first, after, change = common, s.items[common].kind, "extended"
		if before != "none" {
			change = "rewritten"
		}
	}
	return []any{
		"previous_items", len(prev.items), "common_items", common, "first_diff", first,
		"previous_type", before, "current_type", after, "input_change", change,
		"instructions_changed", prev.instructions != s.instructions, "tools_changed", prev.tools != s.tools,
		"options_changed", prev.options != s.options, "field_layout_changed", prev.keys != s.keys,
	}
}
