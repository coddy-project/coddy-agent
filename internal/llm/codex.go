package llm

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"
)

// reasoningPartSeparator is what has to be appended before a new summary part so
// the parts read as the separate blocks they are. Nothing before the first part,
// and never more than the one blank line a part boundary is worth.
func reasoningPartSeparator(reasoning string) string {
	switch {
	case reasoning == "", strings.HasSuffix(reasoning, "\n\n"):
		return ""
	case strings.HasSuffix(reasoning, "\n"):
		return "\n"
	default:
		return "\n\n"
	}
}

// codexProvider implements Provider using the OpenAI Responses API served by the
// Codex backend (backend-api/codex) with ChatGPT (OAuth) credentials read from
// ~/.codex/auth.json. Credentials are resolved (and refreshed) per request.
type codexProvider struct {
	auth            *codexAuthSource
	baseURL         string
	httpClient      *http.Client
	model           string
	reasoningEffort string
	capabilities    responsesCapabilities
	serviceTier     *string
	sessionID       string
	sessionScope    [32]byte
	hasSessionScope bool
}

func newCodexProvider(model, authPath string, cliLogin bool, baseURL string, httpClient *http.Client, _ int, reasoningEffort string) *codexProvider {
	base := strings.TrimSpace(baseURL)
	if base == "" {
		base = codexBaseURL()
	}
	return &codexProvider{
		auth:            newManagedCodexAuthSource(authPath, cliLogin, httpClient),
		baseURL:         base,
		httpClient:      httpClient,
		model:           model,
		reasoningEffort: reasoningEffort,
		sessionID:       newCodexSessionID(),
	}
}

// scopeSession is set at construction for requests that continue a conversation.
func (p *codexProvider) scopeSession(conversationID, profile, proxy string) {
	if conversationID == "" {
		return
	}
	p.hasSessionScope = true
	route, ok := codexSessionProxy(p.baseURL, proxy)
	// If the route cannot be resolved, keep identities local to this instance.
	instance := ""
	if !ok {
		instance = p.sessionID
	}
	p.sessionScope = sha256.Sum256(fmt.Appendf(nil, "coddy/codex/session-id/v1 %q %q %q %q %q",
		conversationID, profile, strings.TrimSuffix(p.baseURL, "/"), route, instance))
}

// Snapshot the effective proxy using the same lookup as the transport. This
// only resolves routing; it does not change where requests are sent.
func codexSessionProxy(baseURL, setting string) (string, bool) {
	mode, proxy, err := config.ParseProxySetting(setting)
	if err != nil {
		return "", false
	}
	if mode == config.ProxyModeInherit {
		base, err := url.Parse(baseURL)
		if err != nil {
			return "", false
		}
		if base.Path != "" && !strings.HasSuffix(base.Path, "/") {
			base.Path += "/" // Match the SDK's WithBaseURL before resolving the request path.
		}
		target, err := base.Parse("responses")
		if err != nil {
			return "", false
		}
		proxy, err = EnvironmentProxyFor(target)
		if err != nil {
			return "", false
		}
	}
	if proxy == nil {
		return "", true
	}
	return proxy.String(), true
}

// wireSessionID also reports whether the ID binds the resolved login without
// depending on the exact bearer. The diagnostic uses the same decision.
func (p *codexProvider) wireSessionID(cred codexCredential) (string, bool) {
	if !p.hasSessionScope {
		return p.sessionID, false
	}
	// Only use claims from the bearer actually sent. A stored ID token may
	// be stale after refresh; it cannot establish the current bearer's user.
	sub, user := codexUsageJWTIdentity(cred.AccessToken)
	account := strings.TrimSpace(cred.AccountID)
	bearerAccount := codexAccountIDFromJWT(cred.AccessToken)
	binding := fmt.Appendf(nil, "%x %q %q %q %q", p.sessionScope, filepath.Clean(cred.authPath), account, sub, user)
	if account == "" || bearerAccount != account || (strings.TrimSpace(sub) == "" && strings.TrimSpace(user) == "") {
		// The stored workspace can lag behind a refreshed bearer. Without a
		// matching workspace and a known user, bind only to this instance and bearer.
		mac := hmac.New(sha256.New, []byte(p.sessionID))
		_, _ = mac.Write(binding)
		_, _ = mac.Write([]byte(cred.AccessToken))
		return formatCodexUUID([16]byte(mac.Sum(nil))), false
	}
	digest := sha256.Sum256(binding)
	return formatCodexUUID([16]byte(digest[:16])), true
}

// apiClient builds an OpenAI client authenticated with a fresh Codex
// credential and the headers the Codex backend expects.
func (p *codexProvider) apiClient(ctx context.Context) (openai.Client, string, error) {
	cred, err := p.auth.Credential(withoutModelRequestDispatch(ctx))
	if err != nil {
		return openai.Client{}, "", err
	}
	wireID, stableLogin := p.wireSessionID(cred)
	// wireID binds the subject, workspace and login source. With ambiguous
	// claims (or no session scope), also bind the current bearer.
	credential := ""
	if !stableLogin {
		credential = cred.AccessToken
	}
	scope := responsesScope("codex", p.baseURL, p.model, wireID, credential)
	// The OpenAI SDK defaults to two HTTP retries; Coddy owns retry pacing
	// through resilientProvider, so disable hidden retries here as well.
	opts := []option.RequestOption{
		option.WithMaxRetries(0),
		option.WithBaseURL(p.baseURL),
		option.WithAPIKey(cred.AccessToken),
		// The SDK asks for application/json. Asking for the event stream the
		// backend sends, as the Codex CLI does, is what tells the stall guard
		// the body is one: the answer names no Content-Type (isEventStream).
		option.WithHeader("Accept", "text/event-stream"),
		option.WithHeader("OpenAI-Beta", "responses=experimental"),
		option.WithHeader("originator", "codex_cli_rs"),
		option.WithHeader("session_id", wireID),
	}
	if p.capabilities.losslessReplay {
		opts = append(opts, option.WithHeaderDel("OpenAI-Organization"), option.WithHeaderDel("OpenAI-Project"))
	}
	if strings.TrimSpace(cred.AccountID) != "" {
		opts = append(opts, option.WithHeader("chatgpt-account-id", cred.AccountID))
	}
	if p.httpClient == nil {
		return openai.Client{}, "", errors.New("codex: missing provider HTTP client")
	}
	hc := responsesGuardRedirect(p.httpClient, p.capabilities.losslessReplay || p.capabilities.dynamicInstructions)
	opts = append(opts, option.WithHTTPClient(hc))
	if call, _ := ctx.Value(codexDiagnosticKey{}).(*CodexCacheCall); call != nil {
		source := sha256.Sum256([]byte(filepath.Clean(cred.authPath)))
		opts = append(opts, option.WithMiddleware(call.middleware(source, stableLogin, p.capabilities.dynamicInstructions)))
	}
	return openai.NewClient(opts...), scope, nil
}

// codexEventDecoder is the ssestream.Decoder the Codex stream is read
// through. The openai-go decoder dispatches an event at every blank line,
// whatever came before it, so the ": keep-alive" comment the backend sends
// while the model is silent arrived as an event with no data, whose decode
// failed as "unexpected end of JSON input": an event cut inside its JSON to
// streamDecodeTruncation, which ended the turn. This one frames through the
// lenient scanner of the OpenAI-compatible path and hands on only the frames
// that carry data; decoding the event, the in-band "error" member and the
// [DONE] marker stay with the SDK's stream.
type codexEventDecoder struct {
	body io.ReadCloser
	scn  *sseScanner
	evt  ssestream.Event
}

// newCodexEventDecoder mirrors ssestream.NewDecoder: no response, or one
// without a body, is a nil Decoder, which the SDK's stream never reads or
// closes.
func newCodexEventDecoder(res *http.Response) ssestream.Decoder {
	if res == nil || res.Body == nil {
		return nil
	}
	return &codexEventDecoder{body: res.Body, scn: newSSEScanner(res.Body)}
}

func (d *codexEventDecoder) Next() bool {
	for d.scn.Next() {
		f := d.scn.Frame()
		if len(bytes.TrimSpace(f.data)) == 0 {
			// Nothing to decode: an event name alone, data lines with
			// nothing in them, or only the non-standard "error:" field,
			// which the SDK decoder does not read either.
			continue
		}
		d.evt = ssestream.Event{Type: f.event, Data: f.data}
		return true
	}
	return false
}

func (d *codexEventDecoder) Event() ssestream.Event { return d.evt }

func (d *codexEventDecoder) Close() error { return d.body.Close() }

func (d *codexEventDecoder) Err() error { return d.scn.Err() }

func (p *codexProvider) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	// The Codex backend only serves streaming responses; accumulate the stream.
	// Without a callback no chunk reaches the caller, so a stream that fails
	// midway stays as safe to retry as one that never started.
	return p.Stream(ctx, messages, tools, nil)
}

func (p *codexProvider) Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (*Response, error) {
	if a := responsesAuxiliaryFrom(ctx); a != nil && !matchesResponsesProjectionRoute(p, a.proof) {
		return nil, ErrResponsesAuxiliaryIncompatible
	}
	client, scope, err := p.apiClient(ctx)
	if err != nil {
		return nil, err
	}
	call, _ := ctx.Value(codexDiagnosticKey{}).(*CodexCacheCall)
	ctx, diagnostic := call.withReplayAttempt(ctx)
	params, replay := p.buildRequest(ctx, messages, tools, scope)
	if err := replay.beforeDispatch(ctx); err != nil {
		call.logReplayPreparation(ctx, diagnostic, err)
		return nil, err
	}
	if replay.opaqueInput {
		ctx = context.WithValue(ctx, responsesOpaqueRequest{}, true)
	}
	if call != nil {
		replay.terminal = func(raw string) { logCodexInputTransformations(ctx, raw) }
	}
	var sendsBefore int
	if diagnostic != nil {
		sendsBefore = call.sends
		if replay.enabled {
			replay.captureOmitted = func(reason string) { call.logReplayCaptureOmission(ctx, reason) }
		}
	}
	// The request is the one ResponseService.NewStreaming sends; only the
	// frames are read by codexEventDecoder instead of the SDK decoder.
	var raw *http.Response
	reqErr := client.Post(withSDKPreparation(ctx), "responses", params, &raw, option.WithJSONSet("stream", true))
	if diagnostic != nil && call.sends == sendsBefore {
		call.logReplayPreparation(ctx, diagnostic, reqErr)
	}
	stream := ssestream.NewStream[responses.ResponseStreamEventUnion](newCodexEventDecoder(raw), reqErr)
	defer func() { _ = stream.Close() }()

	response, streamErr := consumeResponsesStream(ctx, stream, onChunk, "codex", func(items []json.RawMessage) string {
		return p.encodeReasoningItems(items, scope)
	}, replay)
	if replay.opaqueInput || p.capabilities.losslessReplay || p.capabilities.dynamicInstructions {
		streamErr = redactResponsesError(streamErr)
	}
	return response, withToolSchemaRequest(streamErr, params, false)
}

// codexReasoningCarrier travels in Message.ReasoningSignature: the reasoning
// items exactly as the backend produced them, tagged with the model that made
// them so another model never receives someone else's encrypted content.
type codexReasoningCarrier struct {
	Codex bool              `json:"codex"`
	Model string            `json:"model"`
	Scope string            `json:"scope,omitempty"`
	Items []json.RawMessage `json:"items"`
}

// encodeReasoningItems packs this turn's reasoning items for storage on the
// assistant message. Returns "" when the turn produced none.
func (p *codexProvider) encodeReasoningItems(items []json.RawMessage, scope string) string {
	if len(items) == 0 {
		return ""
	}
	raw, err := json.Marshal(codexReasoningCarrier{Codex: true, Model: p.model, Scope: scope, Items: items})
	if err != nil {
		return ""
	}
	return string(raw)
}

// decodeReasoningItems unpacks reasoning items stored on an assistant message.
// Signatures from other providers, or from another model, yield nothing.
func (p *codexProvider) decodeReasoningItems(signature, scope string) []json.RawMessage {
	items, _ := p.decodeReasoningCarrier(signature, scope)
	return items
}

func (p *codexProvider) decodeReasoningCarrier(signature, scope string) ([]json.RawMessage, replayRejection) {
	if strings.TrimSpace(signature) == "" {
		return nil, ""
	}
	var carrier codexReasoningCarrier
	if err := json.Unmarshal([]byte(signature), &carrier); err != nil || !carrier.Codex {
		return nil, replayLegacyInvalid
	}
	if carrier.Model != p.model {
		return nil, replayLegacyModel
	}
	if scope == "" || carrier.Scope != scope {
		return nil, replayLegacyScope
	}
	if len(carrier.Items) == 0 {
		return carrier.Items, replayLegacyInvalid
	}
	return carrier.Items, ""
}

// codexReasoningEffort maps legacy values to the spelling the backend
// accepts. Native effort names pass through unchanged.
func codexReasoningEffort(level string) string {
	// "off" turns thinking off; the backend's lowest tier is the closest it has.
	if l := strings.ToLower(strings.TrimSpace(level)); l == "minimal" || l == reasoningOff {
		return "none"
	}
	if level == config.ReasoningPersistent {
		return "disabled"
	}
	return level
}

// codexRequestError enriches an OpenAI SDK transport error with the Codex
// error body. The SDK builds its message from the "error" field only, while the
// Codex backend answers with {"detail": ...}, so an unmodified error reads as a
// bare "400 Bad Request" with no explanation.
func codexRequestError(err error) error {
	var apiErr *openai.Error
	if !errors.As(err, &apiErr) || apiErr.Response == nil || apiErr.Response.Body == nil {
		return err
	}
	raw, readErr := io.ReadAll(io.LimitReader(apiErr.Response.Body, 4096))
	_ = apiErr.Response.Body.Close()
	if readErr != nil || len(bytes.TrimSpace(raw)) == 0 {
		return err
	}
	detail := codexErrorDetail(raw)
	if detail == "" || strings.Contains(err.Error(), detail) {
		return err
	}
	return &codexDetailError{err: err, detail: detail}
}

// codexDetailError carries the Codex explanation next to the SDK error while
// keeping the original error unwrappable.
type codexDetailError struct {
	err    error
	detail string
}

func (e *codexDetailError) Error() string {
	return strings.TrimSpace(e.err.Error()) + ": " + e.detail
}

func (e *codexDetailError) Unwrap() error { return e.err }

// codexErrorDetail extracts a human-readable message from a Codex error body,
// falling back to a bounded snippet of the raw payload.
func codexErrorDetail(raw []byte) string {
	var envelope struct {
		Detail json.RawMessage `json:"detail"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil {
		if msg := strings.TrimSpace(envelope.Error.Message); msg != "" {
			return msg
		}
		if len(envelope.Detail) > 0 {
			var text string
			if err := json.Unmarshal(envelope.Detail, &text); err == nil {
				return strings.TrimSpace(text)
			}
			return strings.TrimSpace(string(envelope.Detail))
		}
	}
	return strings.TrimSpace(string(raw))
}

func codexStopReason(toolCalls []ToolCall) string {
	if len(toolCalls) > 0 {
		return "tool_use"
	}
	return "end_turn"
}

func (p *codexProvider) buildRequest(ctx context.Context, messages []Message, tools []ToolDefinition, scope string) (responses.ResponseNewParams, responsesReplayRequest) {
	// The Codex backend serves gpt-5* ids yet accepts only none/low/medium/
	// high/xhigh, so "minimal" (which coddy offers for every gpt-5 model) and
	// the "off" pseudo level both become its lowest tier, "none".
	opts := p.capabilities.options(scope)
	if ctx.Value(responsesProjectionEstimateKey{}) == nil {
		opts.replayDiagnostic = codexReplayAttemptFrom(ctx)
	}
	opts.leadingDeveloper = strings.TrimRight(p.baseURL, "/") == codexDefaultBaseURL
	opts.codex = true
	opts.persistent = p.reasoningEffort == config.ReasoningPersistent
	opts.configure = func(params *responses.ResponseNewParams) {
		if p.serviceTier != nil {
			params.SetExtraFields(map[string]any{"service_tier": *p.serviceTier})
		}
		if opts.persistent {
			configureCodexPersistent(params)
		}
		if ImageGenerationEnabled(ctx) {
			addResponsesImageTool(params)
		}
	}
	return buildResponsesRequest(p.model, codexReasoningEffort(p.reasoningEffort), func(signature string) []json.RawMessage {
		items, rejection := p.decodeReasoningCarrier(signature, scope)
		opts.replayDiagnostic.reject(rejection)
		return items
	}, messages, tools, opts.withProjection(ctx, responsesProjectionRoute(p)))
}

// newCodexSessionID returns a random UUIDv4 string for the session_id header.
func newCodexSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000-0000-4000-8000-000000000000"
	}
	return formatCodexUUID(b)
}

// Keep the UUIDv4 wire shape for both random and derived IDs.
func formatCodexUUID(b [16]byte) string {
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
