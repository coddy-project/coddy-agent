package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/packages/param"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"
	"github.com/openai/openai-go/shared"
)

// The OpenAI Responses API transport shared by every provider that speaks it.
//
// Two backends reach it: the Codex backend (ChatGPT OAuth, codex.go) and the
// OpenCode gateway's /responses endpoint for its Grok, GPT and Muse models
// (a Bearer API key, opencode.go). The request shape and the event stream are
// the same Responses API, so the param builder and the stream consumer live
// here once; each provider keeps only what is truly its own - how it
// authenticates, which headers it sends, how it maps a reasoning level, and
// the carrier it stores encrypted reasoning items in.

// buildResponsesParams assembles one Responses API request body. effort is the
// already-mapped reasoning level ("" leaves the provider default in effect);
// decodeReasoning replays the encrypted reasoning items stored on an assistant
// message so the model resumes its own chain of thought across tool calls.
func buildResponsesParams(model, effort string, decodeReasoning func(string) []json.RawMessage, messages []Message, tools []ToolDefinition) responses.ResponseNewParams {
	params, _ := buildResponsesRequest(model, effort, decodeReasoning, messages, tools, responsesWireOptions{})
	return params
}

func buildResponsesRequest(model, effort string, decodeReasoning func(string) []json.RawMessage, messages []Message, tools []ToolDefinition, opts responsesWireOptions) (responses.ResponseNewParams, responsesReplayRequest) {
	runtime, runtimeIndex := appendOnlyResponsesTail(messages, opts)
	var policy *responsesRuntimePolicy
	var auxiliaryInstruction Message
	if a := opts.auxiliary; a != nil {
		var ok bool
		if messages, auxiliaryInstruction, ok = a.input(messages); !ok || !opts.project || !a.matchesRoute(opts.route) || a.proof.data.baseScope != opts.scope {
			return responses.ResponseNewParams{}, responsesReplayRequest{auxiliaryErr: ErrResponsesAuxiliaryIncompatible}
		}
		policy = a.proof.data.runtime
	} else if runtime != nil {
		policy = &responsesRuntimePolicy{runtime.AppendOnlyInstructions, runtime.AppendOnlyAuthority}
	}
	var instructions, appendOnlyInstructions []string
	// Prefix the instructions, not the message slice: a long turn can carry
	// thousands of rows that would otherwise be copied at every step.
	if opts.instructionPrefix != "" {
		instructions = append(instructions, opts.instructionPrefix)
		if policy != nil {
			appendOnlyInstructions = append(appendOnlyInstructions, opts.instructionPrefix)
		}
	}
	for _, m := range messages {
		if m.Role != RoleSystem {
			continue
		}
		text := m.Content
		if opts.dynamicInstructions && m.DynamicSystem != "" {
			text = m.DynamicSystem
		}
		if strings.TrimSpace(text) != "" {
			instructions = append(instructions, text)
		}
		if policy != nil {
			if m.DynamicSystem != "" {
				text = m.DynamicSystem
			}
			if strings.TrimSpace(text) != "" {
				appendOnlyInstructions = append(appendOnlyInstructions, text)
			}
		}
	}
	if opts.persistent {
		instructions = append(instructions, codexPersistentInstructions)
		appendOnlyInstructions = append(appendOnlyInstructions, codexPersistentInstructions)
	}
	params := responses.ResponseNewParams{Model: shared.ResponsesModel(model), Store: openai.Bool(false)}
	if effort != "" {
		// Summary auto enables reasoning summary deltas.
		params.Reasoning = shared.ReasoningParam{Effort: shared.ReasoningEffort(effort), Summary: shared.ReasoningSummaryAuto}
	}
	if effort != "" || opts.losslessReplay {
		params.Include = []responses.ResponseIncludable{responses.ResponseIncludableReasoningEncryptedContent}
	}
	for _, t := range tools {
		schemaBytes, _ := json.Marshal(t.InputSchema)
		var schemaMap map[string]any
		_ = json.Unmarshal(schemaBytes, &schemaMap)
		tool := responses.ToolParamOfFunction(t.Name, schemaMap, false)
		if tool.OfFunction != nil {
			tool.OfFunction.Description = openai.String(t.Description)
		}
		params.Tools = append(params.Tools, tool)
	}

	items := make([]responses.ResponseInputItemUnionParam, 0, len(messages))
	standing := strings.Join(instructions, "\n\n")
	setStanding := func(standing string) {
		if opts.leadingDeveloper || opts.dynamicInstructions {
			developer := responses.ResponseInputItemParamOfInputMessage(responses.ResponseInputMessageContentListParam{
				responses.ResponseInputContentParamOfInputText(standing),
			}, "developer")
			developer.OfInputMessage.Type = "message"
			items = append(items, developer)
		} else {
			params.Instructions = openai.String(standing)
		}
	}
	if standing != "" {
		setStanding(standing)
	}
	if opts.configure != nil {
		opts.configure(&params)
	}
	request := responsesReplayRequest{persistent: opts.persistent, enabled: opts.losslessReplay, validateTerminal: opts.validateTerminal || opts.losslessReplay, scope: opts.scope}
	var prefix projectedResponsesPrefix
	_, overridden := params.Overrides()
	_, extraInput := params.ExtraFields()["input"]
	if opts.losslessReplay && opts.scope != "" && !overridden && !extraInput && param.IsOmitted(params.Input) {
		// Adapters choose SSE or blocking HTTP after projection. The stream
		// flag selects delivery framing, not model input or completion options.
		prefix = newProjectedResponsesPrefix(params)
		if policy != nil {
			if _, ok := prefix.fork(); !ok {
				runtime, runtimeIndex, policy = nil, -1, nil
			} else {
				// Use the adapter's existing standing-instructions lane. Only the
				// description is standing; all state values stay in user items.
				standingItems := items
				legacyParams := params
				items = nil
				appendOnlyInstructions = append(appendOnlyInstructions, responsesRuntimeGuide)
				if policy.instructions != "" {
					appendOnlyInstructions = append(appendOnlyInstructions, policy.instructions)
				}
				setStanding(strings.Join(appendOnlyInstructions, "\n\n"))
				if candidate := newProjectedResponsesPrefix(params); candidate.h != nil {
					if policy.authority != "" {
						request.scope = responsesScope(opts.scope, "coddy/append-only-authority/v1", policy.authority)
					}
					prefix = candidate
				} else {
					items, params = standingItems, legacyParams
					runtime, runtimeIndex, policy = nil, -1, nil
				}
			}
		}
	}
	if prefix.h == nil {
		runtime, runtimeIndex, policy = nil, -1, nil
	}
	var projection *responsesProjectionData
	if opts.project && prefix.h != nil {
		projection = &responsesProjectionData{
			route: opts.route, baseScope: opts.scope, scope: request.scope, runtime: policy,
			checkpoints: make([]string, 0, len(messages)+2), optionsTokens: estimateResponsesParams(params),
		}
		projection.checkpoints = append(projection.checkpoints, prefix.sum())
	}
	for _, item := range items {
		wire := prefix.add(item)
		if projection != nil {
			projection.checkpoints = append(projection.checkpoints, prefix.sum())
			n, _ := estimateResponsesItem(wire)
			projection.optionsTokens += n
		}
	}
	var opaqueTokens int
	appendProjected := func(item responses.ResponseInputItemUnionParam, wire []byte) {
		items = append(items, item)
		if wire == nil {
			wire = prefix.add(item)
		} else {
			prefix.addWire(wire)
		}
		if projection != nil {
			projection.checkpoints = append(projection.checkpoints, prefix.sum())
			n, opaque := estimateResponsesItem(wire)
			projection.inputTokens += n
			opaqueTokens += opaque
		}
	}
	appendItem := func(item responses.ResponseInputItemUnionParam) {
		appendProjected(item, nil)
	}
	appendPrepared := func(part string) {
		raw := json.RawMessage(part)
		appendProjected(param.Override[responses.ResponseInputItemUnionParam](raw), raw)
	}

	// Repeat the deadline only on renewal or at the start of a rebuilt history.
	var previousTime *CodexTime
	appendTime := func(t *CodexTime) {
		if opts.persistent && t != nil {
			item := responses.ResponseInputItemParamOfInputMessage(responses.ResponseInputMessageContentListParam{
				responses.ResponseInputContentParamOfInputText(t.instruction(previousTime)),
			}, "developer")
			item.OfInputMessage.Type = "message"
			appendItem(item)
			previousTime = t
		}
	}

	var dynamic string
	var dynamicRuntime bool
	var baseline *ResponsesRuntimeState
	var runtimeBaseline **ResponsesRuntimeState
	if policy != nil {
		runtimeBaseline = &baseline
	}
	transientInput := false
	var terminalReplayPrefix string
	tentativeScope := opts.tentativeScope
	for i, m := range messages {
		if i == runtimeIndex {
			continue
		}
		transientInput = transientInput || m.Ephemeral
		switch m.Role {
		case RoleUser:
			text := m.Content
			if opts.dynamicInstructions && i == len(messages)-1 && m.Ephemeral && m.Runtime != nil {
				dynamicRuntime = true
				dynamic, text = m.Runtime.Instructions, m.Runtime.UserData
				if text == "" && len(m.ImageParts) == 0 {
					continue
				}
			}
			appendItem(responsesUserInputMessage(text, m.ImageParts))
		case RoleAssistant:
			diagnostic := opts.replayDiagnostic
			if replay := m.ResponsesReplay; replay != nil {
				switch {
				case !opts.losslessReplay:
					diagnostic.reject(replayDisabled)
				case prefix.h == nil:
					diagnostic.reject(replayPrefixUnavailable)
				default:
					scope := request.scope
					if tentativeScope {
						// Used only for a cold, unauthenticated estimate. A
						// tentative scope has to match the first replay's full
						// options and prefix before it can bind subsequent rows.
						scope = replay.scope
					}
					before := opaqueTokens
					count, rejection := replay.projectWithRuntime(m, scope, &prefix, runtimeBaseline, appendPrepared)
					if count != 0 {
						diagnostic.record(items, len(items)-count, true)
						request.scope, tentativeScope = scope, false
						request.opaqueInput = true
						if i == len(messages)-1 {
							terminalReplayPrefix = replay.prefix
						}
						if guess := opaqueTokens - before; projection != nil && guess > 0 && m.ReasoningTokens > 0 {
							// Usage belongs to the whole output row, not each
							// encrypted item. Visible summary stays counted.
							projection.inputTokens += min(m.ReasoningTokens, 2_000_000) - guess
						}
						appendTime(m.CodexTime)
						continue
					}
					diagnostic.reject(rejection)
				}
			}
			if !opts.losslessReplay && m.ResponsesReplay == nil && decodeReasoning != nil {
				start := len(items)
				for _, item := range decodeReasoning(m.ReasoningSignature) {
					if !unambiguousResponsesItem(item, "reasoning") {
						continue
					}
					request.opaqueInput = true
					appendItem(param.Override[responses.ResponseInputItemUnionParam](item))
				}
				diagnostic.record(items, start, false)
			} else if m.ResponsesReplay == nil && opts.losslessReplay && strings.TrimSpace(m.ReasoningSignature) != "" {
				diagnostic.reject(replayLegacyDisabled)
			}
			if strings.TrimSpace(m.Content) != "" {
				appendItem(responsesAssistantOutputMessage(m.Content))
			}
			for _, tc := range m.ToolCalls {
				args := tc.InputJSON
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				appendItem(responsesFunctionCall(tc, args, opts.codex))
			}
		case RoleTool:
			appendItem(responses.ResponseInputItemParamOfFunctionCallOutput(m.ToolCallID, m.Content))
		}
		appendTime(m.CodexTime)
	}
	if runtime != nil {
		if raw, ok := runtimeUpdate(baseline, *runtime.AppendOnly).wire(); ok {
			appendPrepared(raw)
			request.runtimeBefore = raw
		}
		overlay := runtime.UserData
		if runtime.AppendOnlyUserData != nil {
			overlay = *runtime.AppendOnlyUserData
		}
		if overlay != "" {
			appendItem(responsesUserInputMessage(overlay, nil))
			transientInput = true
		}
		if transientInput {
			request.skipCapture = true
			request.runtimeBefore = ""
		}
	}
	if a := opts.auxiliary; a != nil {
		if projection == nil || prefix.h == nil || !a.accepts(opts, request.scope, projection.checkpoints, terminalReplayPrefix) {
			return responses.ResponseNewParams{}, responsesReplayRequest{auxiliaryErr: ErrResponsesAuxiliaryIncompatible}
		}
		appendItem(responsesUserInputMessage(auxiliaryInstruction.Content, nil))
		if prefix.h == nil || a.inputLimit > 0 && projection.inputTokens+projection.optionsTokens > a.inputLimit {
			return responses.ResponseNewParams{}, responsesReplayRequest{auxiliaryErr: ErrResponsesAuxiliaryIncompatible}
		}
		request.skipCapture = true
		request.guardedAuxiliary = true
	} else if projection != nil && prefix.h != nil {
		projection.scope = request.scope
		request.projection = ResponsesProjection{data: projection}
	}

	params.Input = responses.ResponseNewParamsInputUnion{OfInputItemList: items}
	if dynamic != "" {
		params.Instructions = openai.String(dynamic)
	}
	if opts.replayDiagnostic != nil {
		opts.replayDiagnostic.setRuntime(messages, runtime != nil, dynamicRuntime)
	}
	request.prefix = prefix.sum()
	return params, request
}

// A picture goes as an input_image part; any other file is decoded into the
// text as a labelled block.
func responsesUserInputMessage(text string, attachments []ImagePart) responses.ResponseInputItemUnionParam {
	var images responses.ResponseInputMessageContentListParam
	for _, ip := range attachments {
		kind, mime, _ := sortAttachment(ip)
		if kind != attachedPicture {
			text += attachmentText(ip, kind, mime)
			continue
		}
		image := responses.ResponseInputContentParamOfInputImage(responses.ResponseInputImageDetailAuto)
		image.OfInputImage.ImageURL = openai.String(ip.DataURL)
		images = append(images, image)
	}
	content := responses.ResponseInputMessageContentListParam{responses.ResponseInputContentParamOfInputText(text)}
	return responses.ResponseInputItemParamOfInputMessage(append(content, images...), "user")
}

// responsesAssistantOutputMessage preserves prior assistant turns using the wire
// shape the Responses API expects. The public SDK's input-message helper always
// emits input_text, which is valid for user/developer messages but rejected for
// assistant history; assistant content must be output_text.
func responsesAssistantOutputMessage(text string) responses.ResponseInputItemUnionParam {
	raw, _ := json.Marshal(map[string]any{
		"type": "message",
		"role": "assistant",
		"content": []map[string]string{{
			"type": "output_text",
			"text": text,
		}},
	})
	return param.Override[responses.ResponseInputItemUnionParam](json.RawMessage(raw))
}

// consumeResponsesStream reads a Responses API event stream to its terminal
// event, calling onChunk for each delta, and returns the assembled answer.
// label names the provider in errors ("codex", "opencode"); encodeReasoning
// packs the turn's encrypted reasoning items for storage on the assistant
// message. The stream is the one ssestream.NewStream built over the provider's
// own event decoder; the caller closes it.
func consumeResponsesStream(ctx context.Context, stream *ssestream.Stream[responses.ResponseStreamEventUnion], onChunk func(StreamChunk), label string, encodeReasoning func([]json.RawMessage) string, replay ...responsesReplayRequest) (*Response, error) {
	var request responsesReplayRequest
	if len(replay) > 0 {
		request = replay[0]
	}
	captured := responsesReplayStream{persistent: request.persistent}
	var transformed, newSummaryPart bool
	var contentBuf, reasoningBuf strings.Builder
	var serviceTier string
	var toolCalls []ToolCall
	var generatedImages []GeneratedImage
	seenImages := make(map[string]bool)
	streamingCalls := make(map[responsesCallAlias]ToolCall)
	progressCall := func() (responsesCallAlias, ToolCall, bool) {
		if !captured.invalid && captured.currentCall != nil {
			for _, key := range captured.currentCall.keys {
				if tc, ok := streamingCalls[key]; ok {
					return key, tc, true
				}
			}
		}
		return responsesCallAlias{}, ToolCall{}, false
	}
	var reasoningItems []json.RawMessage
	reasoningSignature := func() string {
		if transformed || request.enabled || encodeReasoning == nil {
			return ""
		}
		return encodeReasoning(reasoningItems)
	}
	var inputTokens, outputTokens, cachedInputTokens, reasoningTokens int
	stopReason := ""
	// terminal is the event that ended the response: response.completed or
	// response.incomplete. A stream that closes without one was cut, however
	// clean the close looked on the wire.
	terminal := ""
	incompleteReason := ""

	// emitted flips once any chunk reached the caller; a stream that fails
	// after that must not be retried, or the same deltas would stream twice.
	// Native generation also flips it without a callback: replay may charge twice.
	var emitted bool
	emit := func(c StreamChunk) {
		if onChunk == nil {
			return
		}
		emitted = true
		onChunk(c)
	}
	usage := func(u responses.ResponseUsage) {
		inputTokens = int(u.InputTokens)
		outputTokens = int(u.OutputTokens)
		cachedInputTokens = int(u.InputTokensDetails.CachedTokens)
		reasoningTokens = int(u.OutputTokensDetails.ReasoningTokens)
	}

	// Keep completed images and partial prose, never uncommitted function calls.
	partialWithoutTools := func() *Response {
		if strings.TrimSpace(contentBuf.String()) == "" && strings.TrimSpace(reasoningBuf.String()) == "" && len(generatedImages) == 0 {
			return nil
		}
		return &Response{
			ServiceTier:       serviceTier,
			Content:           contentBuf.String(),
			GeneratedImages:   generatedImages,
			Reasoning:         reasoningBuf.String(),
			InputTokens:       inputTokens,
			OutputTokens:      outputTokens,
			CachedInputTokens: cachedInputTokens,
			ReasoningTokens:   reasoningTokens,
		}
	}

	partialWithImages := func() *Response {
		if !request.validateTerminal && len(generatedImages) == 0 {
			return nil
		}
		return partialWithoutTools()
	}

	trace, _ := ctx.Value(httpTraceKey{}).(*HTTPTrace)
	for stream.Next() {
		ev := stream.Current()
		if trace != nil && !emitted {
			trace.noteResponsesEvent(ev.Type)
		}
		captured.observe(ev, request.validateTerminal)
		switch ev.Type {
		case "response.completed", "response.incomplete", "response.failed":
			if captured.invalid {
				return partialWithoutTools(), &responsesProtocolError{label: label}
			}
			transformed = transformed || captured.transformed
			if err := request.auxiliaryTerminalError(transformed); err != nil {
				return nil, err
			}
		}
		switch ev.Type {
		case "response.output_text.delta":
			if d := ev.Delta.OfString; d != "" {
				contentBuf.WriteString(d)
				emit(StreamChunk{TextDelta: d})
			}
		case "response.refusal.delta":
			if d := ev.Delta.OfString; request.validateTerminal && d != "" {
				contentBuf.WriteString(d)
				emit(StreamChunk{TextDelta: d})
			}
		case "response.reasoning_text.delta", "response.reasoning.delta":
			// Only the first output matters. Never expose raw reasoning as a summary.
			if !emitted && ev.Delta.OfString != "" {
				emit(StreamChunk{PrivateReasoningStarted: true})
			}
		case "response.reasoning_summary_part.added":
			// The terminal projection skips empty parts. Wait for text before
			// drawing the blank line that separates nonempty parts.
			newSummaryPart = true
		case "response.reasoning_summary_text.delta", "response.reasoning_summary.delta":
			if d := ev.Delta.OfString; d != "" {
				if newSummaryPart {
					d = reasoningPartSeparator(reasoningBuf.String()) + d
					newSummaryPart = false
				}
				reasoningBuf.WriteString(d)
				emit(StreamChunk{ReasoningDelta: d})
			}
		case "response.output_item.added":
			if ev.Item.Type == "image_generation_call" {
				// Once native generation starts, replay may incur a second charge.
				emitted = true
				emit(StreamChunk{ImageGenerationStarted: true})
			}
			// The name of a tool call is known as soon as the model starts
			// writing it, while its arguments are still streaming - which can
			// take seconds. Announcing it here is what keeps the transcript from
			// standing still with nothing but a Stop button on screen. Only a
			// reconciled terminal response can commit the call.
			if !captured.invalid && captured.currentCall != nil && ev.Item.Type == "function_call" &&
				strings.TrimSpace(ev.Item.CallID) != "" && strings.TrimSpace(captured.progressName) != "" {
				if len(streamingCalls) >= maxResponsesObservedItems || len(ev.Item.ID)+len(ev.Item.CallID)+len(captured.progressName) > 1024 {
					// These strings are only for progress. Terminal validation
					// independently tracks fixed-size fingerprints.
					continue
				}
				streamingCalls[captured.currentCall.firstAlias()] = ToolCall{ID: ev.Item.CallID, Name: captured.progressName}
				emit(StreamChunk{ToolCallNamed: &ToolCall{
					ID:   ev.Item.CallID,
					Name: captured.progressName,
				}})
			}
		case "response.function_call_arguments.delta":
			if _, tc, ok := progressCall(); ok && ev.Delta.OfString != "" {
				tc.InputJSON = ev.Delta.OfString
				emit(StreamChunk{ToolCallDelta: &tc})
			}
		case "response.output_item.done":
			// Some gateways omit added. Report progress but withhold the finished
			// call until the terminal event agrees, even if the stream ends here.
			key, _, named := progressCall()
			if !captured.invalid && !named && !request.validateTerminal && ev.Item.Type == "function_call" && captured.progressName != "" {
				emit(StreamChunk{ToolCallNamed: &ToolCall{ID: ev.Item.CallID, Name: captured.progressName}})
			}
			delete(streamingCalls, key)
			switch ev.Item.Type {
			case "image_generation_call":
				emitted = true
				var item struct {
					ID     string `json:"id"`
					Status string `json:"status"`
					Result string `json:"result"`
				}
				if err := json.Unmarshal([]byte(ev.Item.RawJSON()), &item); err != nil {
					return partialWithoutTools(), responsesStreamEventError(label, "invalid generated image item", "", "", true)
				}
				if seenImages[item.ID] {
					continue
				}
				if item.ID == "" || item.Status != "completed" || len(generatedImages) >= maxGeneratedImages {
					return partialWithoutTools(), responsesStreamEventError(label, "invalid or excessive generated image items", "", "", true)
				}
				img, err := decodeGeneratedImage(item.ID, item.Result)
				if err != nil {
					return partialWithoutTools(), responsesStreamEventError(label, err.Error(), "", "", true)
				}
				seenImages[item.ID] = true
				generatedImages = append(generatedImages, img)
				emit(StreamChunk{GeneratedImage: &img})
			case "reasoning":
				// Keep the item verbatim: it is replayed on the next request so the
				// model resumes its own chain of thought across tool calls.
				if raw := strings.TrimSpace(ev.Item.RawJSON()); !request.enabled && raw != "" {
					reasoningItems = append(reasoningItems, json.RawMessage(raw))
				}
			}
		case "response.completed":
			terminal = ev.Type
			// With the image tool enabled Codex sends output: [] even for
			// text and function calls. Reconcile the completed items exactly
			// as for an omitted recap. Never replace a nonempty terminal array.
			if label == "codex" && ImageGenerationEnabled(ctx) && (captured.sawDone || len(captured.legacyCalls) > 0) {
				if raw := captured.output; len(raw) >= 2 && strings.TrimSpace(raw[1:len(raw)-1]) == "" {
					captured.output = ""
				}
			}
			if request.terminal != nil {
				request.terminal(captured.terminalRaw)
			}
			usage(ev.Response.Usage)
			serviceTier = string(ev.Response.ServiceTier)
		case "response.incomplete":
			// The backend ended the response on purpose, short of a whole
			// answer. What it wrote is real and stays; the reason is reported
			// instead of passing the answer off as an end_turn.
			terminal = ev.Type
			if request.terminal != nil {
				request.terminal(captured.terminalRaw)
			}
			usage(ev.Response.Usage)
			serviceTier = string(ev.Response.ServiceTier)
			switch reason := captured.incompleteReason; reason {
			case "max_output_tokens":
				stopReason = "max_tokens"
			case "content_filter":
				stopReason = "content_filter"
			case "":
				incompleteReason = "no reason given"
			default:
				incompleteReason = reason
			}
		case "error":
			// The flat error event carries its code as a field of the event
			// itself, so the event is the error object.
			return partialWithImages(), responsesStreamFailure(label, responsesFailureMessage(ev.Code, ev.Message),
				ev.RawJSON(), label+" stream error", emitted)
		case "response.failed":
			// A failed response carries its explanation on the response
			// object, not on the event.
			return partialWithImages(), responsesStreamFailure(label,
				responsesFailureMessage(string(ev.Response.Error.Code), ev.Response.Error.Message),
				ev.Response.Error.RawJSON(), label+" response failed", emitted)
		}
	}

	if err := stream.Err(); err != nil {
		err = codexRequestError(err)
		if errors.Is(err, context.Canceled) {
			return partialWithoutTools(), fmt.Errorf("%s stream: %w", label, err)
		}
		// The SDK decodes every framed event with json.Unmarshal, so an event
		// whose JSON stops short surfaces here as a syntax error at the end
		// of its input. That is a cut inside the event (issue #384), the
		// terminal event itself included, and it takes the contract of a
		// stream cut short of its terminal event: the delivered text and
		// reasoning next to a truncation error, no tool calls, the decoder's
		// error kept as the cause.
		if trunc := streamDecodeTruncation(err, emitted, 0); trunc != nil {
			return partialWithoutTools(), fmt.Errorf("%s stream: %w", label, trunc)
		}
		// Same transport wrapper as the openai and anthropic paths: a failure
		// mid-read is retried only while nothing reached the caller, and an
		// HTTP error keeps its status reachable through Unwrap.
		wrapped := fmt.Errorf("%s stream: %w", label, &streamTransportError{cause: err, emitted: emitted})
		if IsStreamStalled(err) {
			// The stall guard cut the stream: keep the delivered text and
			// reasoning next to the error, as the truncation branch below
			// does, and drop the tool calls of an answer that never finished.
			return partialWithoutTools(), wrapped
		}
		return partialWithImages(), wrapped
	}

	if captured.invalid && terminal != "" {
		return partialWithoutTools(), &responsesProtocolError{label: label}
	}
	if terminal == "" || incompleteReason != "" {
		// Cut before a terminal event, or ended for a reason nothing maps.
		// Mirror the other providers: keep the delivered text and reasoning
		// next to the error, and drop the tool calls, which must not run on the
		// strength of an answer that never finished.
		streamErr := fmt.Errorf("%s stream: %w", label, &streamTruncatedError{emitted: emitted})
		if terminal != "" {
			// Not a cut, so not a truncation, but held to the same rule: once
			// deltas reached the caller no retry replays them.
			streamErr = responsesStreamEventError(label, "response incomplete: "+incompleteReason, "", "", emitted)
		}
		return partialWithoutTools(), streamErr
	}

	fullContent, reasoning := contentBuf.String(), reasoningBuf.String()
	var replayItems []json.RawMessage
	var cutCall *ToolCall
	// Legacy gateways may stream text without repeating it in output. Validate
	// their calls too, but never invent a call that had no completed item.
	if request.validateTerminal || captured.sawCall {
		text, summary := fullContent, reasoning
		if !request.validateTerminal {
			text, summary = "", ""
		}
		output, items, ok := captured.reconcile(text, summary, stopReason)
		if !request.validateTerminal {
			output.text, output.reasoning = fullContent, reasoning
			for _, call := range output.calls {
				// Reconciliation checks the status and arguments of any matching
				// done item. Legacy gateways also require one for every call.
				if _, done := captured.provisionalCalls[replayFieldDigest(call.ID)]; !done {
					ok = false
					break
				}
			}
		}
		if !ok {
			return partialWithoutTools(), &responsesProtocolError{label: label}
		}
		if suffix := output.text[len(fullContent):]; suffix != "" {
			emit(StreamChunk{TextDelta: suffix})
		}
		if suffix := output.reasoning[len(reasoning):]; suffix != "" {
			emit(StreamChunk{ReasoningDelta: suffix})
		}
		fullContent, reasoning, toolCalls = output.text, output.reasoning, output.calls
		cutCall = output.cut
		for i := range toolCalls {
			call := toolCalls[i]
			emit(StreamChunk{ToolCall: &call})
		}
		if output.replayable {
			replayItems = items
		}
	} else if captured.output != "" {
		// Legacy routes still return their streamed prose, but an invalid
		// terminal array must not authorize carrying opaque reasoning forward.
		items, ok := captured.items()
		if _, valid := parseObservedOutput(items, stopReason, true, &captured, nil); !ok || !valid {
			return partialWithoutTools(), &responsesProtocolError{label: label}
		}
	}

	if stopReason == "" {
		stopReason = codexStopReason(toolCalls)
		if request.persistent && terminal == "response.completed" && captured.continueTurn && len(toolCalls) == 0 {
			stopReason = "continue"
		}
	}
	response := &Response{
		ServiceTier:        serviceTier,
		Content:            fullContent,
		GeneratedImages:    generatedImages,
		Reasoning:          reasoning,
		ReasoningSignature: reasoningSignature(),
		ToolCalls:          toolCalls,
		CutToolCall:        cutCall,
		StopReason:         stopReason,
		InputTokens:        inputTokens,
		OutputTokens:       outputTokens,
		CachedInputTokens:  cachedInputTokens,
		ReasoningTokens:    reasoningTokens,
	}
	response.ResponsesProjection = ResponsesProjection{data: request.projection.data, accepted: request.projection.Valid() && terminal == "response.completed" && !transformed}
	if terminal == "response.completed" {
		if !transformed {
			response.ResponsesReplay = request.seal(replayItems, response)
		}
		if response.ResponsesReplay == nil && request.captureOmitted != nil {
			switch {
			case transformed:
				request.captureOmitted("input_transformed")
			case request.skipCapture:
				request.captureOmitted("transient_input")
			case !request.active():
				request.captureOmitted("prefix_unavailable")
			default:
				request.captureOmitted("output_not_replayable")
			}
		}
	}
	return response, nil
}

// responsesFailureMessage is how a failure of the Responses API reads: the
// code the backend named it by in front of its message, and either one alone
// when the other is empty. Both shapes of such a failure go through it, so a
// flat error event says as much as a response.failed - the code of the flat
// one used to be dropped, which left a refusal with an empty message as the
// bare name of its event (issue #602).
func responsesFailureMessage(code, msg string) string {
	code, msg = strings.TrimSpace(code), strings.TrimSpace(msg)
	switch {
	case code == "":
		return msg
	case msg == "":
		return code
	default:
		return code + ": " + msg
	}
}

// responsesStreamEventError reports a failure the backend sent inside the
// stream; errObj is the JSON of its error object. An overload by
// isOverloadPayload is the 503 the SDK-intercepted error event is (issue
// #602): retried before any chunk reached the caller, transient but never
// replayed after. Any other failure before output is classified by its text
// like any other error; after output it is a streamServerError marked as
// emitted, which no retry replays whatever its message happens to contain.
func responsesStreamEventError(label, msg, errObj, fallback string, emitted bool) error {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = fallback
	}
	if isOverloadPayload(errObj) {
		return fmt.Errorf("%s stream: %w", label, &streamServerError{code: 503, msg: msg, emitted: emitted})
	}
	if emitted {
		return fmt.Errorf("%s stream: %w", label, &streamServerError{msg: msg, emitted: true})
	}
	return fmt.Errorf("%s stream: %s", label, msg)
}

type responsesFailure struct{ error }

func (e *responsesFailure) Unwrap() error { return e.error }

func responsesStreamFailure(label, msg, errObj, fallback string, emitted bool) error {
	return &responsesFailure{error: responsesStreamEventError(label, msg, errObj, fallback, emitted)}
}
