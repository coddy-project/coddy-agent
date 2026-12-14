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
	"sync"
	"time"

	"github.com/openai/openai-go/option"
	"github.com/tidwall/gjson"
)

const (
	codexDiagnosticMaxBytes    = 8 << 20
	codexDiagnosticMaxItems    = 8192
	codexDiagnosticMaxSessions = 32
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
	leadingInstructions                codexDigest
	dynamicInstructions                bool
}

type codexWireBaseline struct {
	shape  *codexWireShape
	scope  codexDigest
	callID uint64
	sentAt time.Time
	kind   RequestTurnKind
}

var codexBaselines = requestBaselines[codexWireBaseline]{limit: codexDiagnosticMaxSessions}

var codexDiagnosticScopeKey = sync.OnceValue(func() codexDigest {
	var key codexDigest
	rand.Read(key[:])
	return key
})

// CodexCacheDiagnostics observes one sequential main loop. Only the leased
// main turn can compare to its predecessor and publish a snapshot for the next.
type CodexCacheDiagnostics struct {
	log       *slog.Logger
	kind      RequestTurnKind
	previous  baselineResult[codexWireBaseline]
	preceding baselineResult[codexWireBaseline]
	latest    baselineResult[codexWireBaseline]
	lease     *baselineSlot[codexWireBaseline]
	started   bool
}

func NewCodexCacheDiagnostics(ctx context.Context, log *slog.Logger) *CodexCacheDiagnostics {
	if os.Getenv("CODDY_CODEX_CACHE_DIAGNOSTICS") != "1" || log == nil || !log.Enabled(ctx, slog.LevelDebug) {
		return nil
	}
	return &CodexCacheDiagnostics{log: log}
}

// BeginCodexCacheTurn is called for an eligible main loop. A managed prompt
// retains its kind and observer across runs that answer queued steer messages.
func BeginCodexCacheTurn(ctx context.Context, log *slog.Logger, sessionInstance uint64, kind RequestTurnKind) *CodexCacheDiagnostics {
	if turn := requestTurnFrom(ctx); turn != nil {
		kind = turn.kind
		if d, ok := turn.observer.(*CodexCacheDiagnostics); ok {
			return d
		}
	}
	d := NewCodexCacheDiagnostics(ctx, log)
	if kind == RequestTurnAuxiliary {
		return d
	}
	if d == nil {
		codexBaselines.discard(sessionInstance)
		return nil
	}
	d.kind = kind
	d.lease, d.preceding = codexBaselines.begin(sessionInstance)
	if turn := requestTurnFrom(ctx); turn != nil {
		turn.observer = d
	}
	return d
}

// InvalidateCodexCacheBaseline is used when another process rewrites or
// extends the live session's history. Its previous send is not known here.
func InvalidateCodexCacheBaseline(sessionInstance uint64) {
	codexBaselines.invalidate(sessionInstance, "external_history_change")
}

func (d *CodexCacheDiagnostics) EndTurn(cancelled, failed bool) {
	if d == nil || d.lease == nil {
		return
	}
	if d.latest.snapshot.shape == nil && cancelled {
		d.latest.reason = "turn_cancelled"
	} else if d.latest.snapshot.shape == nil && d.latest.reason == "" {
		d.latest.reason = "no_observed_call"
		if failed {
			d.latest.reason = "turn_failed"
		}
	}
	codexBaselines.finish(d.lease, d.latest)
	d.lease = nil
	d.latest = baselineResult[codexWireBaseline]{}
	d.preceding = baselineResult[codexWireBaseline]{}
	d.previous = baselineResult[codexWireBaseline]{}
}

// BreakSequence drops snapshots when the main loop leaves a route or sends a
// request that cannot be observed. It does not admit a second cross-turn edge.
func (d *CodexCacheDiagnostics) BreakSequence(reason string) {
	if d == nil {
		return
	}
	result := baselineResult[codexWireBaseline]{reason: reason}
	d.previous, d.latest = result, result
	if !d.started && d.lease != nil {
		d.preceding = result
	}
}

type CodexCacheCall struct {
	turn        *CodexCacheDiagnostics
	callID      uint64
	step, route int
	compare     bool
	sends       int
	first       codexWireBaseline
	firstStatus string
	baseline    baselineResult[codexWireBaseline]
	comparison  string
}

// Begin associates the SDK send with the main-loop call, not the turn context
// used for auxiliary requests. A recovery gets its own observation but cannot
// compare or seed a baseline. step and route are local zero-based counters.
func (d *CodexCacheDiagnostics) Begin(ctx context.Context, callID uint64, step, route int, normalStep bool) (context.Context, *CodexCacheCall) {
	if d == nil || !d.log.Enabled(ctx, slog.LevelDebug) {
		d.BreakSequence("diagnostics_disabled")
		return ctx, nil
	}
	c := &CodexCacheCall{turn: d, callID: callID, step: step, route: route, compare: normalStep, baseline: d.previous, comparison: "step"}
	if !d.started {
		d.started = true
		if d.lease != nil || d.preceding.reason != "" {
			c.baseline, c.comparison = d.preceding, "turn"
			d.preceding = baselineResult[codexWireBaseline]{}
		}
	}
	return context.WithValue(ctx, codexDiagnosticKey{}, c), c
}

// Finish retains only the hash snapshot of a successful, single-send step.
// A retry can reach a different cache state even if the request was identical.
func (c *CodexCacheCall) Finish(success bool) {
	if c == nil {
		return
	}
	var result baselineResult[codexWireBaseline]
	switch {
	case !c.compare:
		result.reason = "recovery"
	case c.sends == 0:
		result.reason = "no_observed_send"
	case c.sends > 1:
		result.reason = "retried_send"
	case c.firstStatus != "ok":
		result.reason = c.firstStatus
	case !success:
		result.reason = "call_failed"
	default:
		result.snapshot = c.first
	}
	c.turn.previous = result
	if c.turn.lease != nil && (result.snapshot.shape != nil || c.turn.latest.snapshot.shape == nil) {
		c.turn.latest = result
	}
	c.first = codexWireBaseline{}
	c.baseline = baselineResult[codexWireBaseline]{}
}

func (c *CodexCacheCall) middleware(source codexDigest, stableLogin bool, dynamic ...bool) option.Middleware {
	return func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		attempt := c.sends
		c.sends++
		ctx := req.Context()
		if !c.turn.log.Enabled(ctx, slog.LevelDebug) {
			if attempt == 0 {
				c.firstStatus = "diagnostics_disabled"
			}
			return next(req)
		}
		shape, status := codexShape(req)
		if shape != nil && len(dynamic) != 0 {
			shape.dynamicInstructions = dynamic[0]
		}
		var scope codexDigest
		if c.compare || c.turn.latest.snapshot.shape != nil {
			scope = codexWireScope(req, source, stableLogin)
		}
		sentAt := time.Now()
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
		if prev := c.turn.latest.snapshot; prev.shape != nil {
			switch {
			case status == "redirected" || status == "route_unconfirmed":
				c.turn.latest = baselineResult[codexWireBaseline]{reason: status}
			case prev.scope != scope:
				c.turn.latest = baselineResult[codexWireBaseline]{reason: "scope_changed"}
			}
		}
		c.observe(ctx, attempt, codexWireBaseline{shape: shape, scope: scope, callID: c.callID, sentAt: sentAt, kind: c.turn.kind}, status)
		return res, err
	}
}

func logCodexInputTransformations(ctx context.Context, raw string) {
	call, _ := ctx.Value(codexDiagnosticKey{}).(*CodexCacheCall)
	if call == nil || !call.turn.log.Enabled(ctx, slog.LevelDebug) || len(raw) > codexDiagnosticMaxBytes {
		return
	}
	items := gjson.Get(raw, "input_transformations")
	if !items.IsArray() {
		return
	}
	var total, reasoningMismatch int
	items.ForEach(func(_, item gjson.Result) bool {
		total++
		if item.Get("type").Str == "reasoning" && item.Get("action").Str == "removed" && item.Get("reason").Str == "prefix_mismatch" {
			reasoningMismatch++
		}
		return true
	})
	call.turn.log.DebugContext(ctx, "codex cache input transformations", "call_id", call.callID,
		"transformations", total, "reasoning_prefix_mismatch_removed", reasoningMismatch)
}

// Inspect only the scope fields on the finalized SDK request. For a stable
// binding, wireSessionID already covers the bearer subject, workspace and
// login source, and rotating the bearer alone is harmless. Otherwise compare
// only with the exact bearer (the unscoped wire ID alone is instance-stable).
func codexWireScope(req *http.Request, source codexDigest, stableLogin bool) codexDigest {
	key := codexDiagnosticScopeKey()
	h := hmac.New(sha256.New, key[:])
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

func (c *CodexCacheCall) observe(ctx context.Context, attempt int, current codexWireBaseline, status string) {
	phase := "step"
	if !c.compare {
		phase = "recovery"
	}
	attrs := []any{"call_id", c.callID, "step", c.step, "route", c.route, "phase", phase, "send", attempt, "status", status}
	shape := current.shape
	if shape != nil {
		attrs = append(attrs, "input_items", len(shape.items))
	}
	attrs = codexReplayAttemptFrom(ctx).wireAttrs(attrs, shape)
	if attempt == 0 {
		c.firstStatus = status
	}
	attrs = append(attrs, "comparison_scope", c.comparison)
	if c.comparison == "turn" {
		attrs = append(attrs, "turn_kind", current.kind)
	}
	attrs = c.compareBaseline(attrs, attempt, current, status)
	c.turn.log.DebugContext(ctx, "codex cache wire", attrs...)
}

func (c *CodexCacheCall) compareBaseline(attrs []any, attempt int, current codexWireBaseline, status string) []any {
	switch {
	case attempt != 0:
		return append(attrs, "baseline_reason", "retry_send")
	case !c.compare:
		return append(attrs, "baseline_reason", "recovery")
	case current.shape == nil:
		return append(attrs, "baseline_reason", status)
	}
	c.first = current
	prev := c.baseline.snapshot
	if prev.shape == nil {
		reason := c.baseline.reason
		if reason == "" {
			reason = "no_retained_baseline"
		}
		return append(attrs, "baseline_reason", reason)
	}
	if prev.scope != current.scope {
		return append(attrs, "baseline_reason", "scope_changed")
	}
	attrs = append(attrs, "previous_call_id", prev.callID, "elapsed_ms", current.sentAt.Sub(prev.sentAt).Milliseconds())
	if c.comparison == "turn" {
		attrs = append(attrs, "previous_turn_kind", prev.kind)
	}
	return append(attrs, current.shape.diff(prev.shape)...)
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
				wire := codexWireItem{sha256.Sum256([]byte(item.Raw)), codexItemKind(item)}
				if len(shape.items) == 0 && wire.kind == "message" {
					switch item.Get("role").Str {
					case "developer", "system":
						shape.leadingInstructions = wire.hash
					}
				}
				shape.items = append(shape.items, wire)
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
	instructionsChanged := prev.instructions != s.instructions
	dynamic := s.dynamicInstructions && prev.dynamicInstructions
	return []any{
		"previous_items", len(prev.items), "common_items", common, "first_diff", first,
		"previous_type", before, "current_type", after, "input_change", change,
		"instructions_changed", instructionsChanged, "dynamic_instructions_changed", dynamic && instructionsChanged,
		"instruction_routing_changed", s.dynamicInstructions != prev.dynamicInstructions,
		"stable_prefix_changed", common < len(prev.items) || prev.options != s.options || prev.tools != s.tools || (!dynamic && instructionsChanged) || s.dynamicInstructions != prev.dynamicInstructions,
		"tools_changed", prev.tools != s.tools,
		"leading_instructions_changed", prev.leadingInstructions != s.leadingInstructions,
		"options_changed", prev.options != s.options, "field_layout_changed", prev.keys != s.keys,
	}
}
