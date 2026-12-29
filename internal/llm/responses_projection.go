package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-go/responses"
	"github.com/tidwall/gjson"
)

// ResponsesProjection is in-memory evidence of one adapter's projected main
// request. It does not expose the wire items, credentials or runtime values.
type ResponsesProjection struct {
	data     *responsesProjectionData
	accepted bool
}

type responsesProjectionData struct {
	route, baseScope, scope string
	checkpoints             []string // options, then one cumulative digest per input item
	runtime                 *responsesRuntimePolicy
	optionsTokens           int
	inputTokens             int
	stableEstimate          bool
}

type responsesRuntimePolicy struct{ instructions, authority string }

func (p ResponsesProjection) Valid() bool   { return p.data != nil }
func (p ResponsesProjection) Runtime() bool { return p.Valid() && p.data.runtime != nil }

// CanReuse reports whether a completed main response accepted this projection.
func (p ResponsesProjection) CanReuse() bool { return p.accepted }

// StableEstimate is true only for preflight over a fixed route and credential.
func (p ResponsesProjection) StableEstimate() bool { return p.Valid() && p.data.stableEstimate }

// EstimatedTokens estimates the complete projected input, not provider usage.
func (p ResponsesProjection) EstimatedTokens() int {
	if !p.Valid() {
		return 0
	}
	return p.data.inputTokens + p.data.optionsTokens
}

// EstimatedInputTokens estimates conversation items, excluding standing
// instructions and request options (including tool schemas).
func (p ResponsesProjection) EstimatedInputTokens() int {
	if !p.Valid() {
		return 0
	}
	return p.data.inputTokens
}

type responsesProjectionKey struct{}
type responsesInputLimitKey struct{}
type responsesAuxiliaryKey struct{}
type responsesProjectionEstimateKey struct{}

type responsesProjectionEstimate struct{ tentativeScope bool }

// WithResponsesProjection observes each main attempt after projection and
// authentication, just before it is handed to the HTTP client. An observed
// attempt can fail; use the proof on Response for the accepted attempt.
func WithResponsesProjection(ctx context.Context, observe func(ResponsesProjection)) context.Context {
	return context.WithValue(ctx, responsesProjectionKey{}, observe)
}

// ErrResponsesInputThreshold pauses a main request before dispatch so the
// caller can fold its context using the authenticated projection.
var ErrResponsesInputThreshold = errors.New("projected Responses input reached the automatic compaction threshold")

func WithResponsesInputThreshold(ctx context.Context, tokens int) context.Context {
	return context.WithValue(ctx, responsesInputLimitKey{}, tokens)
}

// ResponsesAuxiliaryKind selects which previously sent input must be repeated.
type ResponsesAuxiliaryKind uint8

const (
	ResponsesAuxiliaryFold ResponsesAuxiliaryKind = iota + 1
	ResponsesAuxiliarySuggestion
)

// ErrResponsesAuxiliaryIncompatible means the auxiliary call cannot use the main prefix.
var ErrResponsesAuxiliaryIncompatible = errors.New("responses auxiliary input is not compatible with the main request")

// An already dispatched auxiliary call must not fall through to another route.
var errResponsesAuxiliaryTransformed = fmt.Errorf("provider transformed auxiliary input: %w", ErrResponsesAuxiliaryIncompatible)

// IsResponsesAuxiliaryPreflightError distinguishes a local rejection from
// a provider that transformed the input after dispatch.
func IsResponsesAuxiliaryPreflightError(err error) bool {
	return errors.Is(err, ErrResponsesAuxiliaryIncompatible) && !errors.Is(err, errResponsesAuxiliaryTransformed)
}

type responsesAuxiliaryRequest struct {
	proof      ResponsesProjection
	kind       ResponsesAuxiliaryKind
	inputLimit int
	valid      func() bool
}

// WithResponsesAuxiliary requires validation at the actual Responses adapter.
// The messages must be canonical history with one final ephemeral instruction.
// Callers must also ensure the provider supports append-only Responses.
func WithResponsesAuxiliary(ctx context.Context, proof ResponsesProjection, kind ResponsesAuxiliaryKind) context.Context {
	ctx = withoutModelRequestDispatch(ctx)
	ctx = context.WithValue(ctx, codexDiagnosticKey{}, (*CodexCacheCall)(nil))
	return context.WithValue(ctx, responsesAuxiliaryKey{}, &responsesAuxiliaryRequest{proof: proof, kind: kind})
}

// WithResponsesAuxiliaryInputLimit caps the projected auxiliary input before
// dispatch, including the final instruction. Apply it after WithResponsesAuxiliary.
func WithResponsesAuxiliaryInputLimit(ctx context.Context, limit int) context.Context {
	if request := responsesAuxiliaryFrom(ctx); request != nil {
		bounded := *request
		bounded.inputLimit = limit
		return context.WithValue(ctx, responsesAuxiliaryKey{}, &bounded)
	}
	return ctx
}

// WithResponsesAuxiliaryValidity rechecks local policy just before dispatch,
// after the adapter has resolved credentials and prepared the wire projection.
func WithResponsesAuxiliaryValidity(ctx context.Context, valid func() bool) context.Context {
	if request := responsesAuxiliaryFrom(ctx); request != nil {
		checked := *request
		checked.valid = valid
		return context.WithValue(ctx, responsesAuxiliaryKey{}, &checked)
	}
	return ctx
}

func responsesAuxiliaryFrom(ctx context.Context) *responsesAuxiliaryRequest {
	req, _ := ctx.Value(responsesAuxiliaryKey{}).(*responsesAuxiliaryRequest)
	return req
}

func (o responsesWireOptions) withProjection(ctx context.Context, route string) responsesWireOptions {
	o.route = route
	o.project = o.losslessReplay && !o.dynamicInstructions && o.scope != ""
	if estimate, ok := ctx.Value(responsesProjectionEstimateKey{}).(responsesProjectionEstimate); ok {
		o.tentativeScope = estimate.tentativeScope
	} else {
		o.auxiliary = responsesAuxiliaryFrom(ctx)
	}
	return o
}

func (a *responsesAuxiliaryRequest) matchesRoute(route string) bool {
	return a.proof.Valid() && a.proof.accepted && a.proof.data.route == route
}

func (a *responsesAuxiliaryRequest) accepts(opts responsesWireOptions, scope string, checkpoints []string, terminalReplayPrefix string) bool {
	if !a.matchesRoute(opts.route) || !opts.project || a.proof.data.baseScope != opts.scope || a.proof.data.scope != scope || len(checkpoints) == 0 {
		return false
	}
	main := a.proof.data.checkpoints
	n := len(checkpoints)
	switch a.kind {
	case ResponsesAuxiliaryFold:
		return n <= len(main) && checkpoints[n-1] == main[n-1]
	case ResponsesAuxiliarySuggestion:
		if n < len(main) || checkpoints[len(main)-1] != main[len(main)-1] {
			return false
		}
		// Extra items must come from the final assistant row's scoped replay.
		// Its earlier runtime item, if any, can end the main checkpoint.
		return n == len(main) || terminalReplayPrefix == main[len(main)-1]
	default:
		return false
	}
}

func (a *responsesAuxiliaryRequest) input(messages []Message) ([]Message, Message, bool) {
	if !a.proof.Valid() || len(messages) == 0 {
		return nil, Message{}, false
	}
	history, instruction := messages[:len(messages)-1], messages[len(messages)-1]
	if instruction.Role != RoleUser || !instruction.Ephemeral || instruction.Runtime != nil || len(instruction.ImageParts) != 0 || strings.TrimSpace(instruction.Content) == "" {
		return nil, Message{}, false
	}
	for _, m := range history {
		if m.Ephemeral || m.Runtime != nil {
			return nil, Message{}, false
		}
	}
	return history, instruction, true
}

func (r responsesReplayRequest) beforeDispatch(ctx context.Context) error {
	if r.auxiliaryErr != nil {
		return r.auxiliaryErr
	}
	if a := responsesAuxiliaryFrom(ctx); a != nil && a.valid != nil && !a.valid() {
		return ErrResponsesAuxiliaryIncompatible
	}
	if r.projection.Valid() {
		if observe, _ := ctx.Value(responsesProjectionKey{}).(func(ResponsesProjection)); observe != nil {
			observe(r.projection)
		}
		if limit, _ := ctx.Value(responsesInputLimitKey{}).(int); limit > 0 && r.projection.EstimatedTokens() >= limit {
			return ErrResponsesInputThreshold
		}
	}
	return nil
}

// EstimateAppendOnlyResponsesProjection estimates without authentication,
// hooks or dispatch. A credential-based route can reuse the last scope as a
// prediction, or estimate without trusting saved opaque history. The result
// exposes the estimates but is not accepted as proof for an auxiliary call.
func EstimateAppendOnlyResponsesProjection(ctx context.Context, provider Provider, messages []Message, tools []ToolDefinition, last ResponsesProjection) ResponsesProjection {
	return estimateAppendOnlyResponses(ctx, provider, messages, tools, last)
}

func estimateAppendOnlyResponses(ctx context.Context, provider Provider, messages []Message, tools []ToolDefinition, last ResponsesProjection) ResponsesProjection {
	switch p := provider.(type) {
	case *labelledProvider:
		return estimateAppendOnlyResponses(ctx, p.inner, messages, tools, last)
	case *blockingProvider:
		return estimateAppendOnlyResponses(ctx, p.inner, messages, tools, last)
	case *resilientProvider:
		return estimateAppendOnlyResponses(ctx, p.inner, messages, tools, last)
	case *fallbackChain:
		var estimate ResponsesProjection
		if last.Valid() {
			for _, candidate := range p.candidates {
				if matchesResponsesProjectionRoute(candidate.Provider, last) {
					estimate = estimateAppendOnlyResponses(ctx, candidate.Provider, messages, tools, last)
					break
				}
			}
		}
		// In the absence of a preceding projection, predict the primary.
		if !estimate.Valid() {
			estimate = estimateAppendOnlyResponses(ctx, p.candidates[0].Provider, messages, tools, last)
		}
		if estimate.Valid() {
			estimate.data.stableEstimate = false
		}
		return estimate
	}
	if !SupportsAppendOnlyResponses(provider) {
		return ResponsesProjection{}
	}
	scope := responsesScope("coddy/unauthenticated-responses-estimate/v1")
	tentative := true
	if matchesResponsesProjectionRoute(provider, last) {
		scope = last.data.baseScope
		tentative = false
	}
	switch p := provider.(type) {
	case *apiResponsesProvider:
		tentative = false
	case *opencodeResponsesProvider:
		if t := p.credentials; t != nil && (t.apiKey != "" || t.authPath == "") {
			// These credentials are immutable; the actual transport uses them
			// directly instead of resolving or refreshing a saved login.
			scope = responsesScope(p.scopeBase, t.apiKey, "")
			tentative = false
		}
	}
	ctx = context.WithValue(ctx, responsesProjectionEstimateKey{}, responsesProjectionEstimate{tentative})
	var req responsesReplayRequest
	switch p := provider.(type) {
	case *apiResponsesProvider:
		_, req = p.request(ctx, messages, tools)
	case *codexProvider:
		_, req = p.buildRequest(ctx, messages, tools, scope)
	case *opencodeResponsesProvider:
		_, req = p.buildRequest(ctx, messages, tools, scope)
	}
	if req.projection.Valid() {
		switch p := provider.(type) {
		case *apiResponsesProvider:
			req.projection.data.stableEstimate = true
		case *opencodeResponsesProvider:
			req.projection.data.stableEstimate = p.credentials != nil && (p.credentials.apiKey != "" || p.credentials.authPath == "")
		}
	}
	return req.projection
}

func responsesProjectionRoute(provider Provider) string {
	switch p := provider.(type) {
	case *apiResponsesProvider:
		return responsesScope("openai/projection", p.scope)
	case *codexProvider:
		instance := ""
		if !p.hasSessionScope {
			instance = p.sessionID
		}
		path, fallback := "", ""
		if p.auth != nil {
			path, fallback = p.auth.path, p.auth.fallbackPath
		}
		return responsesScope("codex/projection", p.baseURL, p.model, fmt.Sprintf("%x", p.sessionScope), instance, path, fallback)
	case *opencodeResponsesProvider:
		key := ""
		if p.credentials != nil {
			key = p.credentials.apiKey
		}
		return responsesScope("opencode/projection", p.scopeBase, key)
	default:
		return ""
	}
}

func matchesResponsesProjectionRoute(provider Provider, proof ResponsesProjection) bool {
	if !proof.Valid() || !proof.accepted || !SupportsAppendOnlyResponses(provider) {
		return false
	}
	switch p := provider.(type) {
	case *labelledProvider:
		return matchesResponsesProjectionRoute(p.inner, proof)
	case *blockingProvider:
		return matchesResponsesProjectionRoute(p.inner, proof)
	case *resilientProvider:
		return matchesResponsesProjectionRoute(p.inner, proof)
	case *fallbackChain:
		for _, c := range p.candidates {
			if matchesResponsesProjectionRoute(c.Provider, proof) {
				return true
			}
		}
		return false
	default:
		return proof.data.route == responsesProjectionRoute(provider)
	}
}

func estimateResponsesText(s string) int {
	var ascii, other int
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			ascii++
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		other++
		i += size
	}
	return (ascii+2)/3 + other
}

func estimateResponsesParams(params responses.ResponseNewParams) int {
	wire, err := json.Marshal(params)
	if err != nil {
		return 0
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(wire, &fields) != nil {
		return 0
	}
	var tokens int
	for name, raw := range fields {
		tokens += estimateResponsesText(name)
		if name == "instructions" {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				tokens += estimateResponsesText(text)
				continue
			}
		}
		tokens += estimateResponsesText(string(raw))
	}
	return tokens
}

func estimateResponsesItem(wire []byte) (tokens, opaqueTokens int) {
	item := gjson.ParseBytes(wire)
	const framing = 4
	text := func(field string) int { return estimateResponsesText(item.Get(field).String()) }
	switch item.Get("type").String() {
	case "function_call":
		return framing + text("name") + text("arguments"), 0
	case "function_call_output":
		return framing + text("output"), 0
	case "reasoning":
		n := framing
		item.Get("summary").ForEach(func(_, part gjson.Result) bool {
			n += estimateResponsesText(part.Get("text").String())
			return true
		})
		if opaque := item.Get("encrypted_content"); opaque.Exists() && len(opaque.Raw) > 2 {
			// The carrier is not text passed to the tokenizer. Budget some
			// unknown reasoning input without scaling as base64 prose.
			opaqueTokens = 16 + min(2048, len(opaque.Raw)/32)
		}
		return n + opaqueTokens, opaqueTokens
	default:
		n := framing
		item.Get("content").ForEach(func(_, part gjson.Result) bool {
			if part.Get("type").String() == "input_image" {
				// Approximate one auto-detail picture, not its encoded bytes.
				n += 1024
			} else {
				n += estimateResponsesText(part.Get("text").String()) + estimateResponsesText(part.Get("refusal").String())
			}
			return true
		})
		return n, 0
	}
}
