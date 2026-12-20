package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// anthropicProvider implements Provider using the Anthropic API.
type anthropicProvider struct {
	client    anthropic.Client
	model     string
	maxTokens int
	temp      float64
	// tempSet sends temp even at zero: the caller asked for that value.
	tempSet          bool
	reasoningEffort  string
	openCodeMessages bool
	// blocking is set for a model configured with stream: false: Complete
	// then sends one non-streaming request instead of reading a stream.
	blocking bool
}

// anthropicBlockingTimeout is the deadline of one non-streaming request that
// may generate maxTokens tokens: the estimate anthropic-sdk-go makes itself
// (an hour per 128000 tokens), between the ten minutes it gives any request
// and an hour. Passing it keeps the client from refusing the request.
func anthropicBlockingTimeout(maxTokens int64) time.Duration {
	tokens := time.Duration(min(max(maxTokens, 0), 128000))
	return max(time.Hour*tokens/128000, 10*time.Minute)
}

func newAnthropicProvider(model, apiKey, baseURL string, httpClient *http.Client, maxTokens int, temp float64, reasoningEffort string, userAgent string) *anthropicProvider {
	opts := []option.RequestOption{option.WithMaxRetries(0)}
	if userAgent == "coddy" {
		opts = append(opts, option.WithHeader("User-Agent", "Coddy/"+version.Get()))
	}
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	if httpClient != nil {
		opts = append(opts, option.WithHTTPClient(httpClient))
	}
	if maxTokens == 0 {
		maxTokens = 8192
	}
	return &anthropicProvider{
		client:          anthropic.NewClient(opts...),
		model:           model,
		maxTokens:       maxTokens,
		temp:            temp,
		reasoningEffort: reasoningEffort,
	}
}

// anthropicMinThinkingBudget is the smallest budget the Anthropic API accepts for extended thinking.
const anthropicMinThinkingBudget int64 = 1024

// OpenCode also advertises xhigh and max on budget-based Messages
// models. Continue the high tier's 3/4 split by halving the remaining
// answer space per tier. Adaptive Claude models send the effort directly.
func (p *anthropicProvider) thinkingBudget() int64 {
	if p.openCodeMessages && (p.reasoningEffort == "xhigh" || p.reasoningEffort == "max") {
		tokens := p.maxTokens
		if tokens <= 0 {
			tokens = 8192
		}
		divisor := 8
		if p.reasoningEffort == "max" {
			divisor = 16
		}
		return max(anthropicMinThinkingBudget, int64(tokens-max(1, tokens/divisor)))
	}
	return anthropicThinkingBudget(p.reasoningEffort, p.maxTokens)
}

// thinkingEnabled reports whether the model thinks on this request, so its
// signed thinking has to be replayed in front of the tool calls it made.
func (p *anthropicProvider) thinkingEnabled() bool {
	if t := config.ClaudeThinkingFor(p.model); t.Adaptive {
		switch p.reasoningEffort {
		case reasoningOff:
			return false
		case "":
			return t.OnByDefault
		}
		return true
	}
	return p.thinkingBudget() >= anthropicMinThinkingBudget
}

// validateAnthropicReasoningEffort refuses a level the model cannot run before
// anything is sent: "off" for a model whose thinking cannot be turned off,
// which the API would answer with HTTP 400. The configuration never offers it
// for such a model (config.ReasoningOffOffered); this guards the callers that
// name a level of their own.
func validateAnthropicReasoningEffort(model, effort string) error {
	if effort == reasoningOff && config.ClaudeThinkingFor(model).AlwaysOn {
		return fmt.Errorf("reasoning_effort %q is not supported by model %q: its thinking cannot be turned off", effort, model)
	}
	return nil
}

// anthropicThinkingBudget maps a reasoning level to an extended-thinking token budget.
// Returns 0 when the level is empty/unknown (thinking disabled). The budget is a
// fraction of maxTokens, floored at the API minimum; callers must still ensure
// max_tokens stays strictly greater than the returned budget.
func anthropicThinkingBudget(level string, maxTokens int) int64 {
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	var frac float64
	switch level {
	case "minimal":
		return anthropicMinThinkingBudget
	case "low":
		frac = 0.25
	case "medium":
		frac = 0.5
	case "high":
		frac = 0.75
	default:
		return 0
	}
	b := int64(float64(maxTokens) * frac)
	if b < anthropicMinThinkingBudget {
		b = anthropicMinThinkingBudget
	}
	// No upper clamp here: buildParams guarantees max_tokens stays greater than the budget
	// (bumping max_tokens when needed), so the budget never drops below the API minimum.
	return b
}

// Complete waits for the whole answer: a compaction summary, a goal check, the
// turns of a model with stream: false. Sent as one blocking request it falls
// under a limit of the client's own: anthropic-sdk-go refuses it before
// sending once max_tokens promises more than ten minutes of generation (above
// 21333 tokens, 8192 for Claude Opus 4 and 4.1), so a model configured with a
// larger max_tokens could not compact. A streaming model reads the answer
// from a stream, which has no such limit; a model the operator told not to
// stream sends the one blocking request with a deadline sized to max_tokens,
// and the API decides the rest.
func (p *anthropicProvider) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	if !p.blocking {
		return p.Stream(ctx, messages, tools, nil)
	}
	params, err := p.requestParams(messages, tools)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Messages.New(ctx, params, option.WithRequestTimeout(anthropicBlockingTimeout(params.MaxTokens)))
	if err != nil {
		return nil, withToolSchemaRequest(fmt.Errorf("anthropic complete: %w", err), params, true)
	}
	return p.parseResponse(*resp)
}

func (p *anthropicProvider) Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (_ *Response, retErr error) {
	params, err := p.requestParams(messages, tools)
	if err != nil {
		return nil, err
	}
	defer func() { retErr = withToolSchemaRequest(retErr, params, true) }()

	stream := p.client.Messages.NewStreaming(ctx, params)
	defer func() { _ = stream.Close() }()

	var fullContent string
	var toolCalls []ToolCall
	var stopReason string
	var inputTokens, outputTokens, cachedInputTokens int
	var uncachedInput, cacheCreation, cacheRead int64
	var thinkingBuf strings.Builder
	// Every block of the answer by index, which is what its thinking is
	// replayed from (anthropicThinkingSignature).
	blockLog := anthropicBlockLog{}
	thinkingSignature := func() string { return anthropicThinkingSignature(blockLog.ordered()) }

	// Accumulate tool use blocks by index. The index is the block's position in
	// the whole answer, text and thinking blocks included, so the keys of this
	// map are not 0..n-1: a tool_use behind a text block sits at index 1.
	type toolUseAccum struct {
		id    string
		name  string
		input string
	}
	toolUseMap := make(map[int64]*toolUseAccum)

	// finalizeAnthropicToolUses returns every tool_use block started so far, in
	// the order the model wrote them. A call with no arguments streams no
	// input at all and reads "{}", the object the non-streaming reader gets.
	finalizeAnthropicToolUses := func() []ToolCall {
		indexes := make([]int64, 0, len(toolUseMap))
		for i := range toolUseMap {
			indexes = append(indexes, i)
		}
		sort.Slice(indexes, func(a, b int) bool { return indexes[a] < indexes[b] })
		var out []ToolCall
		for _, i := range indexes {
			acc := toolUseMap[i]
			input := acc.input
			if strings.TrimSpace(input) == "" {
				input = "{}"
			}
			out = append(out, ToolCall{ID: acc.id, Name: acc.name, InputJSON: input})
		}
		return out
	}

	// emitted flips once any chunk reached the caller; a truncated stream
	// after that must not be retried, or the same deltas would stream twice.
	// Complete passes no callback: nothing reaches a caller then, and a
	// failure stays as safe to retry as one before the first event.
	var emitted bool
	emit := func(c StreamChunk) {
		if onChunk == nil {
			return
		}
		emitted = true
		onChunk(c)
	}

	for stream.Next() {
		event := stream.Current()
		switch e := event.AsAny().(type) {
		case anthropic.ContentBlockDeltaEvent:
			switch d := e.Delta.AsAny().(type) {
			case anthropic.TextDelta:
				fullContent += d.Text
				if b := blockLog[e.Index]; b != nil {
					b.Text += d.Text
				}
				emit(StreamChunk{TextDelta: d.Text})
			case anthropic.ThinkingDelta:
				b := blockLog[e.Index]
				// A later thinking block (a progress note before the next tool
				// call) reads as a paragraph of its own.
				if d.Thinking != "" && b != nil && b.Thinking == "" && thinkingBuf.Len() > 0 {
					thinkingBuf.WriteString("\n\n")
					emit(StreamChunk{ReasoningDelta: "\n\n"})
				}
				if b != nil {
					b.Thinking += d.Thinking
				}
				thinkingBuf.WriteString(d.Thinking)
				emit(StreamChunk{ReasoningDelta: d.Thinking})
			case anthropic.SignatureDelta:
				if b := blockLog[e.Index]; b != nil {
					b.Signature = d.Signature
				}
			case anthropic.InputJSONDelta:
				if acc, ok := toolUseMap[e.Index]; ok {
					acc.input += d.PartialJSON
					emit(StreamChunk{ToolCallDelta: &ToolCall{ID: acc.id, Name: acc.name, InputJSON: d.PartialJSON}})
				}
			}

		case anthropic.ContentBlockStartEvent:
			cb := e.ContentBlock
			switch cb.Type {
			case anthropicBlockThinking:
				blockLog[e.Index] = &anthropicReplayBlock{Type: anthropicBlockThinking, Signature: cb.Signature}
			case anthropicBlockRedacted:
				blockLog[e.Index] = &anthropicReplayBlock{Type: anthropicBlockRedacted, Data: cb.Data}
			case anthropicBlockText:
				blockLog[e.Index] = &anthropicReplayBlock{Type: anthropicBlockText}
			case anthropicBlockToolUse:
				blockLog[e.Index] = &anthropicReplayBlock{Type: anthropicBlockToolUse, ID: cb.ID}
				toolUseMap[e.Index] = &toolUseAccum{
					id:   cb.ID,
					name: cb.Name,
				}
				emit(StreamChunk{ToolCallNamed: &ToolCall{ID: cb.ID, Name: cb.Name}})
			}

		case anthropic.MessageDeltaEvent:
			stopReason = mapAnthropicStopReason(string(e.Delta.StopReason))
			outputTokens = int(e.Usage.OutputTokens)
			// A final delta normally carries only output usage. Anthropic may
			// also replace the input counters after a model fallback mid-stream.
			if anthropicDeltaReportsInput(e.Usage) {
				if e.Usage.JSON.InputTokens.Valid() {
					uncachedInput = e.Usage.InputTokens
				}
				if e.Usage.JSON.CacheCreationInputTokens.Valid() {
					cacheCreation = e.Usage.CacheCreationInputTokens
				}
				if e.Usage.JSON.CacheReadInputTokens.Valid() {
					cacheRead = e.Usage.CacheReadInputTokens
				}
				inputTokens = anthropicTotalInputTokens(uncachedInput, cacheCreation, cacheRead)
				cachedInputTokens = int(cacheRead)
			}

		case anthropic.MessageStartEvent:
			uncachedInput = e.Message.Usage.InputTokens
			cacheCreation = e.Message.Usage.CacheCreationInputTokens
			cacheRead = e.Message.Usage.CacheReadInputTokens
			inputTokens = anthropicTotalInputTokens(uncachedInput, cacheCreation, cacheRead)
			cachedInputTokens = int(cacheRead)
		}
	}

	if err := stream.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			partialTools := finalizeAnthropicToolUses()
			if strings.TrimSpace(fullContent) != "" || len(partialTools) > 0 {
				sr := stopReason
				if sr == "" {
					if len(partialTools) > 0 {
						sr = "tool_use"
					} else {
						sr = "end_turn"
					}
				}
				return &Response{
					Content:            fullContent,
					ToolCalls:          partialTools,
					Reasoning:          thinkingBuf.String(),
					ReasoningSignature: thinkingSignature(),
					StopReason:         sr,
					InputTokens:        inputTokens,
					OutputTokens:       outputTokens,
					CachedInputTokens:  cachedInputTokens,
				}, fmt.Errorf("anthropic stream: %w", err)
			}
		}
		// The SDK decodes every framed event with json.Unmarshal, so an event
		// whose JSON stops short surfaces here as a syntax error at the end
		// of its input: a cut inside the event (issue #384), held to the
		// truncation contract of the branch below - the delivered text and
		// thinking next to the error, no tool_use blocks, whose input may be
		// cut mid-JSON, the decoder's error kept as the cause. With nothing
		// delivered the truncation error goes back alone, unlike the stall
		// branch, whose transport wrapper carries the guard's own error: here
		// the decoder's error is the more specific cause.
		if trunc := streamDecodeTruncation(err, emitted, 0); trunc != nil {
			truncErr := fmt.Errorf("anthropic stream: %w", trunc)
			if strings.TrimSpace(fullContent) != "" || strings.TrimSpace(thinkingBuf.String()) != "" {
				return &Response{
					Content:            fullContent,
					Reasoning:          thinkingBuf.String(),
					ReasoningSignature: thinkingSignature(),
					InputTokens:        inputTokens,
					OutputTokens:       outputTokens,
					CachedInputTokens:  cachedInputTokens,
				}, truncErr
			}
			return nil, truncErr
		}
		// Same transport wrapper as the openai path: the emitted flag lets
		// classification retry status-less failures only while nothing was
		// delivered. HTTP errors keep their status reachable through Unwrap.
		wrapped := fmt.Errorf("anthropic stream: %w", &streamTransportError{cause: err, emitted: emitted})
		if IsStreamStalled(err) && (strings.TrimSpace(fullContent) != "" || strings.TrimSpace(thinkingBuf.String()) != "") {
			// The stall guard cut the stream: keep what the user watched
			// arrive, as the truncation branch below does, and drop the
			// tool_use blocks whose input may be cut mid-JSON.
			return &Response{
				Content:            fullContent,
				Reasoning:          thinkingBuf.String(),
				ReasoningSignature: thinkingSignature(),
				InputTokens:        inputTokens,
				OutputTokens:       outputTokens,
				CachedInputTokens:  cachedInputTokens,
			}, wrapped
		}
		return nil, wrapped
	}

	if stopReason == "" {
		// The stream ended without a stop_reason-bearing message_delta: the
		// terminal event never arrived and the response was cut
		// mid-generation. Mirror the openai path: keep the delivered text
		// and reasoning next to the truncation error, and drop unfinished
		// tool_use blocks, whose input JSON may be cut mid-way.
		truncErr := fmt.Errorf("anthropic stream: %w", &streamTruncatedError{emitted: emitted})
		if strings.TrimSpace(fullContent) != "" || strings.TrimSpace(thinkingBuf.String()) != "" {
			return &Response{
				Content:            fullContent,
				Reasoning:          thinkingBuf.String(),
				ReasoningSignature: thinkingSignature(),
				InputTokens:        inputTokens,
				OutputTokens:       outputTokens,
				CachedInputTokens:  cachedInputTokens,
			}, truncErr
		}
		return nil, truncErr
	}

	toolCalls = finalizeAnthropicToolUses()
	for i := range toolCalls {
		tc := toolCalls[i]
		emit(StreamChunk{ToolCall: &tc})
	}

	return &Response{
		Content:            fullContent,
		ToolCalls:          toolCalls,
		Reasoning:          thinkingBuf.String(),
		ReasoningSignature: thinkingSignature(),
		StopReason:         stopReason,
		InputTokens:        inputTokens,
		OutputTokens:       outputTokens,
		CachedInputTokens:  cachedInputTokens,
	}, nil
}

// splitMessages extracts the system message and converts messages to Anthropic format.
func (p *anthropicProvider) splitMessages(messages []Message) (string, []anthropic.MessageParam, error) {
	if err := validateAnthropicReasoningEffort(p.model, p.reasoningEffort); err != nil {
		return "", nil, err
	}
	var system string
	var result []anthropic.MessageParam
	var skippedTrailingAssistant bool

	for _, m := range messages {
		if m.Role == RoleSystem {
			system = m.Content
			continue
		}

		switch m.Role {
		case RoleUser:
			result = append(result, anthropic.NewUserMessage(anthropicUserBlocks(m, !p.openCodeMessages)...))
			skippedTrailingAssistant = false

		case RoleAssistant:
			// Thinking requires the signed thinking blocks to be replayed
			// unchanged (in front of the tool_use they lead to) when thinking is
			// on, or the API rejects the turn.
			blocks := anthropicAssistantBlocks(m, p.thinkingEnabled())
			if len(blocks) == 0 {
				// Nothing in this assistant turn can be replayed: no text, no
				// call, and no thinking this request takes back.
				skippedTrailingAssistant = true
				continue
			}
			result = append(result, anthropic.NewAssistantMessage(blocks...))
			skippedTrailingAssistant = false

		case RoleTool:
			if skippedTrailingAssistant {
				return "", nil, fmt.Errorf("anthropic: tool result follows an assistant turn with no replayable content")
			}
			result = append(result, anthropic.NewUserMessage(
				anthropic.NewToolResultBlock(m.ToolCallID, m.Content, false),
			))
			skippedTrailingAssistant = false
		}
	}

	if skippedTrailingAssistant {
		return "", nil, fmt.Errorf("anthropic: final assistant turn has no replayable content")
	}
	return system, result, nil
}

// anthropicUserBlocks is a user message as the Messages API takes it: the
// text, with every attached file that is not a picture appended as a labelled
// block the way the other providers carry it, then the pictures as image
// blocks - base64 data from a data URL, an https address as it is. A message
// of pictures alone sends no empty text block, which the API refuses.
// Only Anthropic requests replace oversized inline pictures with text.
func anthropicUserBlocks(m Message, limitInlineImages bool) []anthropic.ContentBlockParamUnion {
	text := m.Content
	var images []anthropic.ContentBlockParamUnion
	for _, ip := range m.ImageParts {
		kind, mime, payload := sortAttachment(ip)
		switch {
		case kind == attachedPicture && payload != "":
			if limitInlineImages {
				if omission := anthropicImageOmission(ip.Name, payload); omission != "" {
					text += "\n\n" + omission
					continue
				}
			}
			images = append(images, anthropic.NewImageBlockBase64(mime, payload))
		case kind == attachedPicture:
			images = append(images, anthropic.NewImageBlock(anthropic.URLImageSourceParam{URL: ip.DataURL}))
		default:
			text += attachmentText(ip, kind, mime)
		}
	}
	if text == "" && len(images) > 0 {
		return images
	}
	return append([]anthropic.ContentBlockParamUnion{anthropic.NewTextBlock(text)}, images...)
}

func (p *anthropicProvider) buildParams(system string, messages []anthropic.MessageParam, tools []ToolDefinition) anthropic.MessageNewParams {
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(p.model),
		MaxTokens: int64(p.maxTokens),
		Messages:  messages,
	}

	if system != "" {
		// The Messages API caches only what a request marks. The mark on the
		// system prompt covers the tool definitions too, which render before
		// it: the whole standing prefix is read back from the cache by every
		// later request of the session.
		params.System = []anthropic.TextBlockParam{{Type: "text", Text: system, CacheControl: anthropic.NewCacheControlEphemeralParam()}}
	}

	budget := p.thinkingBudget()
	if thinking := config.ClaudeThinkingFor(p.model); thinking.Adaptive {
		// These models refuse a thinking budget: the level is the output
		// effort, and no level keeps the model's own default (thinking on or
		// off, by model). The summarized display gives the chat readable
		// reasoning; the API default sends thinking blocks with empty text.
		switch {
		case p.reasoningEffort == reasoningOff:
			params.Thinking = anthropic.ThinkingConfigParamUnion{OfDisabled: &anthropic.ThinkingConfigDisabledParam{}}
		case p.reasoningEffort == "" && !thinking.OnByDefault:
			// Opus 4.7 and 4.8 think only when a request asks them to.
		default:
			params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{
				Display: anthropic.ThinkingConfigAdaptiveDisplaySummarized,
			}}
			if p.reasoningEffort != "" {
				params.OutputConfig.Effort = anthropic.OutputConfigEffort(p.reasoningEffort)
			}
		}
		// They take no sampling parameters either: a configured temperature
		// stays off the request, and one the caller asked for travels, as next
		// to extended thinking, for the backend to answer.
		if p.tempSet {
			params.Temperature = anthropic.Float(p.temp)
		}
	} else if budget >= anthropicMinThinkingBudget {
		// Extended thinking requires room for a response beyond the thinking budget
		// and forbids a custom temperature (only the default is allowed).
		if params.MaxTokens <= budget {
			params.MaxTokens = budget + anthropicMinThinkingBudget
		}
		params.Thinking = anthropic.ThinkingConfigParamOfEnabled(budget)
		// Same rule as the OpenAI path: only a temperature the caller asked for
		// travels next to thinking, and the backend decides whether it takes it.
		if p.tempSet {
			params.Temperature = anthropic.Float(p.temp)
		}
	} else if p.temp > 0 || p.tempSet {
		params.Temperature = anthropic.Float(p.temp)
	}

	if len(tools) > 0 {
		anthTools := make([]anthropic.ToolUnionParam, len(tools))
		for i, t := range tools {
			schemaBytes, _ := json.Marshal(t.InputSchema)
			var schemaMap map[string]interface{}
			_ = json.Unmarshal(schemaBytes, &schemaMap)

			var propsRaw interface{}
			if schemaMap != nil {
				propsRaw = schemaMap["properties"]
			}

			tp := anthropic.ToolParam{
				Name:        t.Name,
				Description: anthropic.String(t.Description),
				InputSchema: anthropic.ToolInputSchemaParam{
					Type:       "object",
					Properties: propsRaw,
				},
			}
			anthTools[i] = anthropic.ToolUnionParam{OfTool: &tp}
		}
		params.Tools = anthTools
	}

	return params
}

// requestParams is the Messages API request for a conversation: the system
// prompt and the turns in Anthropic's shape, with the cache marks.
func (p *anthropicProvider) requestParams(messages []Message, tools []ToolDefinition) (anthropic.MessageNewParams, error) {
	system, msgs, err := p.splitMessages(messages)
	if err != nil {
		return anthropic.MessageNewParams{}, err
	}
	params := p.buildParams(system, msgs, tools)
	params.Messages = withCacheTail(params.Messages, trailingEphemeral(messages))
	return params, nil
}

// trailingEphemeral counts the messages at the end of a conversation built
// for this request only - the turn context, a nudge - which the next request
// will not carry: each is a user message and becomes one message of the
// request.
func trailingEphemeral(messages []Message) int {
	n := 0
	for i := len(messages) - 1; i >= 0 && messages[i].Ephemeral; i-- {
		n++
	}
	return n
}

// withCacheTail marks the last block of the last message before the
// trailing request-only messages that takes a cache mark: the next request,
// the next step of the turn or the next turn, starts with everything up to
// there, so it reads it back from the cache and pays the write price only for
// what it adds. A mark on the turn context would name a prefix no later
// request holds. A message with nothing a mark sticks to - a replayed
// thinking-only turn - is walked past to the message before it, and an empty
// text is never marked: the API refuses a mark on one. The marked message and
// block are copies: the history the caller holds is never written to. Block
// marks only, never the request-level field, which Anthropic-compatible
// endpoints may not know.
func withCacheTail(messages []anthropic.MessageParam, skip int) []anthropic.MessageParam {
	out := append([]anthropic.MessageParam(nil), messages...)
	for at := len(out) - 1 - skip; at >= 0; at-- {
		content := append([]anthropic.ContentBlockParamUnion(nil), out[at].Content...)
		for i := len(content) - 1; i >= 0; i-- {
			block, copied := copyBlock(content[i])
			if !copied || (block.OfText != nil && block.OfText.Text == "") {
				continue
			}
			if cc := block.GetCacheControl(); cc != nil {
				*cc = anthropic.NewCacheControlEphemeralParam()
				content[i] = block
				out[at].Content = content
				return out
			}
		}
	}
	return messages
}

// copyBlock copies the variant a content block points to, for the variants a
// request built here carries and that take a cache mark; copied is false for
// any other, which is then left unmarked rather than marked in place.
func copyBlock(b anthropic.ContentBlockParamUnion) (_ anthropic.ContentBlockParamUnion, copied bool) {
	switch {
	case b.OfText != nil:
		v := *b.OfText
		b.OfText = &v
	case b.OfImage != nil:
		v := *b.OfImage
		b.OfImage = &v
	case b.OfDocument != nil:
		v := *b.OfDocument
		b.OfDocument = &v
	case b.OfToolResult != nil:
		v := *b.OfToolResult
		b.OfToolResult = &v
	case b.OfToolUse != nil:
		v := *b.OfToolUse
		b.OfToolUse = &v
	default:
		return b, false
	}
	return b, true
}

func (p *anthropicProvider) parseResponse(resp anthropic.Message) (*Response, error) {
	r := &Response{
		StopReason: mapAnthropicStopReason(string(resp.StopReason)),
		InputTokens: anthropicTotalInputTokens(resp.Usage.InputTokens,
			resp.Usage.CacheCreationInputTokens, resp.Usage.CacheReadInputTokens),
		OutputTokens:      int(resp.Usage.OutputTokens),
		CachedInputTokens: int(resp.Usage.CacheReadInputTokens),
	}

	var blocks []anthropicReplayBlock
	for _, block := range resp.Content {
		switch b := block.AsAny().(type) {
		case anthropic.TextBlock:
			r.Content += b.Text
			blocks = append(blocks, anthropicReplayBlock{Type: anthropicBlockText, Text: b.Text})
		case anthropic.ThinkingBlock:
			if b.Thinking != "" && r.Reasoning != "" {
				r.Reasoning += "\n\n"
			}
			r.Reasoning += b.Thinking
			blocks = append(blocks, anthropicReplayBlock{Type: anthropicBlockThinking, Thinking: b.Thinking, Signature: b.Signature})
		case anthropic.RedactedThinkingBlock:
			blocks = append(blocks, anthropicReplayBlock{Type: anthropicBlockRedacted, Data: b.Data})
		case anthropic.ToolUseBlock:
			r.ToolCalls = append(r.ToolCalls, ToolCall{
				ID:        b.ID,
				Name:      b.Name,
				InputJSON: string(b.Input),
			})
			blocks = append(blocks, anthropicReplayBlock{Type: anthropicBlockToolUse, ID: b.ID})
		}
	}
	r.ReasoningSignature = anthropicThinkingSignature(blocks)

	return r, nil
}

// Anthropic reports uncached input, cache writes and cache reads separately.
// Response.InputTokens includes all three, like OpenAI prompt_tokens does.
func anthropicTotalInputTokens(input, cacheCreation, cacheRead int64) int {
	return int(input + cacheCreation + cacheRead)
}

// anthropicDeltaReportsInput says whether a message_delta carries input
// counters to take over. They are cumulative, so the ones present replace what
// message_start said. A delta whose input counters add up to zero reports
// nothing: no prompt has zero input, and an Anthropic-compatible gateway that
// fills the fields with zeros must not erase the counts it sent at the start.
func anthropicDeltaReportsInput(u anthropic.MessageDeltaUsage) bool {
	var input int64
	if u.JSON.InputTokens.Valid() {
		input += u.InputTokens
	}
	if u.JSON.CacheCreationInputTokens.Valid() {
		input += u.CacheCreationInputTokens
	}
	if u.JSON.CacheReadInputTokens.Valid() {
		input += u.CacheReadInputTokens
	}
	return input > 0
}

func mapAnthropicStopReason(reason string) string {
	switch reason {
	case "tool_use":
		return "tool_use"
	case "end_turn":
		return "end_turn"
	case "max_tokens":
		return "max_tokens"
	default:
		return reason
	}
}
