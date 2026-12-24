package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/version"
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/param"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"
	"github.com/tidwall/gjson"
)

// apiResponsesProvider is an explicit alternative to Chat Completions for an
// openai model row, including third-party endpoints that require /responses.
type apiResponsesProvider struct {
	client         openai.Client
	input          ProviderInput
	capabilities   responsesCapabilities
	scope          string
	promptCacheKey string
}

func newAPIResponsesProvider(in ProviderInput, hc *http.Client) (*apiResponsesProvider, error) {
	if hc == nil {
		return nil, errors.New("openai responses: missing provider HTTP client")
	}
	base := strings.TrimSpace(in.BaseURL)
	if base == "" {
		base = openAIDefaultAPIBase
		if fromEnv, ok := os.LookupEnv("OPENAI_BASE_URL"); ok {
			base = fromEnv
		}
	}
	key := in.APIKey
	if key == "" {
		key = os.Getenv("OPENAI_API_KEY")
	}
	org, project := os.Getenv("OPENAI_ORG_ID"), os.Getenv("OPENAI_PROJECT_ID")
	caps := effectiveResponsesCapabilities(in, base)
	if caps.losslessReplay || caps.dynamicInstructions {
		hc = responsesGuardRedirect(hc, true)
	}
	opts := []option.RequestOption{
		option.WithBaseURL(base), option.WithHTTPClient(hc), option.WithMaxRetries(0),
		option.WithAPIKey(key), option.WithOrganization(org), option.WithProject(project),
	}
	if in.UserAgent == "coddy" {
		opts = append(opts, option.WithHeader("User-Agent", "Coddy/"+version.Get()))
	}
	var scope string
	if caps.losslessReplay && in.SessionID != "" {
		if route, ok := codexSessionProxy(base, in.ProxyURL); ok {
			scope = responsesScope("openai", base, route, in.Name, in.Model, in.SessionID, key, org, project)
		}
	}
	return &apiResponsesProvider{
		client:         openai.NewClient(opts...),
		input:          in,
		capabilities:   caps,
		scope:          scope,
		promptCacheKey: openAIResponsesPromptCacheKey(in, base, org, project),
	}, nil
}

// openAIResponsesPromptCacheKey derives the prompt_cache_key an OpenAI
// Responses request sends for a conversation. It names the conversation's
// route, not its internal id, and stays stable across turns, provider rebuilds,
// restarts and credential rotation. An empty result means the request carries
// no prompt cache key.
func openAIResponsesPromptCacheKey(in ProviderInput, base, org, project string) string {
	if strings.TrimSpace(in.SessionID) == "" {
		return ""
	}
	endpoint, ok := responsesPromptCacheEndpoint(base)
	if !ok {
		return ""
	}
	route, ok := codexSessionProxy(base, in.ProxyURL)
	if !ok {
		return ""
	}
	if route != "" {
		u, err := url.Parse(route)
		if err != nil || u.Host == "" {
			return ""
		}
		route = u.Scheme + "://" + u.Host
	}
	h := sha256.New()
	hashCodexField(h, "coddy/openai/responses/prompt-cache-key/v1")
	for _, field := range []string{in.SessionID, in.Name, in.Model, endpoint, route, org, project} {
		hashCodexField(h, field)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// responsesPromptCacheEndpoint normalises the destination the SDK resolves the
// "responses" path against, so equivalent base URLs name the same cache key.
// Credentials, queries and fragments are not part of the conversation identity.
func responsesPromptCacheEndpoint(base string) (string, bool) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", false
	}
	if u.Path != "" && !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	target, err := u.Parse("responses")
	if err != nil {
		return "", false
	}
	target.User = nil
	target.RawQuery = ""
	target.Fragment = ""
	return target.String(), true
}

func (p *apiResponsesProvider) request(ctx context.Context, messages []Message, tools []ToolDefinition) (responses.ResponseNewParams, responsesReplayRequest) {
	opts := p.capabilities.options(p.scope)
	opts.validateTerminal = true
	opts.configure = func(params *responses.ResponseNewParams) {
		if p.input.MaxTokens > 0 {
			params.MaxOutputTokens = openai.Int(int64(p.input.MaxTokens))
		}
		if p.input.TemperatureSet || p.input.Temperature > 0 && p.input.ReasoningEffort == "" {
			params.Temperature = openai.Float(p.input.Temperature)
		}
		if p.input.TopP != nil {
			params.TopP = openai.Float(*p.input.TopP)
		}
		if p.input.ServiceTier != nil && ServiceTierSupported(p.input.Type, p.input.BaseURL) {
			params.SetExtraFields(map[string]any{"service_tier": *p.input.ServiceTier})
		}
		if ImageGenerationEnabled(ctx) {
			addResponsesImageTool(params)
		}
	}
	params, replay := buildResponsesRequest(p.input.Model, opencodeResponsesEffort(p.input.ReasoningEffort), nil, messages, tools, opts.withProjection(ctx, responsesProjectionRoute(p)))
	if p.promptCacheKey != "" {
		// The key is a routing hint, not part of the model input. Setting it
		// after buildResponsesRequest keeps the replay prefix digest and the
		// token estimate unchanged, so older lossless replay receipts still match.
		params.PromptCacheKey = openai.String(p.promptCacheKey)
	}
	return params, replay
}

func addResponsesImageTool(params *responses.ResponseNewParams) {
	params.Tools = append(params.Tools, param.Override[responses.ToolUnionParam](json.RawMessage(`{"type":"image_generation"}`)))
}

func (p *apiResponsesProvider) Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (*Response, error) {
	params, replay := p.request(ctx, messages, tools)
	if err := replay.beforeDispatch(ctx); err != nil {
		return nil, err
	}
	var raw *http.Response
	reqErr := p.client.Post(ctx, "responses", params, &raw, option.WithJSONSet("stream", true), option.WithHeader("Accept", "text/event-stream"))
	stream := ssestream.NewStream[responses.ResponseStreamEventUnion](newCodexEventDecoder(raw), reqErr)
	defer func() { _ = stream.Close() }()
	resp, err := consumeResponsesStream(ctx, stream, onChunk, "openai responses", nil, replay)
	return resp, withToolSchemaRequest(redactResponsesError(err), params, false)
}

func (p *apiResponsesProvider) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	if ImageGenerationEnabled(ctx) {
		return p.Stream(ctx, messages, tools, nil)
	}
	params, replay := p.request(ctx, messages, tools)
	if err := replay.beforeDispatch(ctx); err != nil {
		return nil, err
	}
	wire, err := p.client.Responses.New(ctx, params, option.WithMiddleware(limitResponsesBody))
	if err != nil {
		return nil, withToolSchemaRequest(fmt.Errorf("openai responses: %w", redactResponsesError(err)), params, false)
	}
	resp, err := parseAPIResponsesCompletion(wire, replay)
	return resp, withToolSchemaRequest(err, params, false)
}

const maxBlockingResponsesBytes = 32 << 20

func limitResponsesBody(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	if err != nil || res == nil || res.Body == nil {
		return res, err
	}
	res.Body = http.MaxBytesReader(nil, res.Body, maxBlockingResponsesBytes)
	return res, nil
}

func parseAPIResponsesCompletion(wire *responses.Response, replay responsesReplayRequest) (*Response, error) {
	if wire == nil {
		return nil, errors.New("openai responses: missing terminal answer")
	}
	terminal, valid := responsesTerminalFields(gjson.Parse(wire.RawJSON()), string(wire.Status))
	if !valid || !terminal["status"].Exists() {
		return nil, &responsesProtocolError{label: "openai responses", blocking: true}
	}
	transformed := terminal["input_transformations"].Get("0").Exists()
	if err := replay.auxiliaryTerminalError(transformed); err != nil {
		return nil, err
	}
	var stop string
	switch wire.Status {
	case responses.ResponseStatusCompleted:
	case responses.ResponseStatusIncomplete:
		switch terminal["incomplete_details"].Get("reason").Str {
		case "max_output_tokens":
			stop = "max_tokens"
		case "content_filter":
			stop = "content_filter"
		default:
			return nil, fmt.Errorf("openai responses: incomplete answer")
		}
	case responses.ResponseStatusFailed:
		return nil, redactResponsesError(responsesStreamFailure("openai responses", responsesFailureMessage(string(wire.Error.Code), wire.Error.Message), wire.Error.RawJSON(), "response failed", false))
	default:
		return nil, fmt.Errorf("openai responses: missing terminal answer")
	}
	var rawItems []json.RawMessage
	if json.Unmarshal([]byte(terminal["output"].Raw), &rawItems) != nil || rawItems == nil {
		return nil, &responsesProtocolError{label: "openai responses", blocking: true}
	}
	output, ok := parseObservedOutput(rawItems, stop, true, nil, nil)
	if !ok {
		return nil, &responsesProtocolError{label: "openai responses", blocking: true}
	}
	if stop == "content_filter" {
		output.calls = nil
	}
	if stop == "" {
		stop = codexStopReason(output.calls)
	}
	resp := apiResponsesResult(wire, output.text, output.reasoning, stop, output.calls, output.cut)
	resp.ResponsesProjection = ResponsesProjection{data: replay.projection.data, accepted: replay.projection.Valid() && !transformed && wire.Status == responses.ResponseStatusCompleted}
	if output.replayable && !transformed {
		resp.ResponsesReplay = replay.seal(rawItems, resp)
	}
	return resp, nil
}

func apiResponsesResult(wire *responses.Response, text, reasoning, stop string, calls []ToolCall, cut *ToolCall) *Response {
	u := wire.Usage
	reported := gjson.Get(wire.RawJSON(), "usage")
	known := reported.Get("input_tokens").Type == gjson.Number && reported.Get("output_tokens").Type == gjson.Number
	return &Response{
		ServiceTier: string(wire.ServiceTier), Content: text, Reasoning: reasoning,
		ToolCalls: calls, CutToolCall: cut, StopReason: stop,
		InputTokens: int(u.InputTokens), OutputTokens: int(u.OutputTokens), UsageKnown: known, UsageIncomplete: !known,
		CachedInputTokens: int(u.InputTokensDetails.CachedTokens), ReasoningTokens: int(u.OutputTokensDetails.ReasoningTokens),
	}
}
