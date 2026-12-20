package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/tidwall/gjson"
)

// OpenAI-compatible servers deviate from the OpenAI SSE shape in ways the
// openai-go decoder does not tolerate: llama.cpp builds through 2025 report
// mid-stream failures with a non-standard "error:" SSE field, and servers or
// proxies may interleave keep-alive comments and empty data frames. The SDK
// decoder turns every such frame into an empty JSON document and aborts the
// whole stream with "unexpected end of JSON input", hiding the real server
// message (issue #104). This file owns the lenient SSE path used instead:
// the request still goes through the SDK client (auth, base URL, params
// encoding, HTTP error mapping), but frames are decoded here. The Codex
// Responses stream frames through the same scanner (codexEventDecoder): its
// backend sends a ": keep-alive" comment while the model is silent, which the
// SDK decoder dispatches as an empty event the same way.

// sseFrame is one server-sent event accumulated from the wire.
type sseFrame struct {
	// event is the value of the frame's "event:" field, "" when it has none.
	event string
	// data is the newline-joined payload of "data:" lines.
	data []byte
	// errData is the payload of the non-standard "error:" field
	// (llama.cpp <= 2025 mid-stream errors).
	errData []byte
}

// sseMaxScanSize mirrors the openai-go decoder buffer cap (32 MiB).
const sseMaxScanSize = bufio.MaxScanTokenSize << 9

// sseScanner reads SSE frames leniently: comments are dropped, the llama.cpp
// "error:" field is preserved, and frames with no payload are skipped instead
// of being dispatched as empty JSON documents.
type sseScanner struct {
	scn   *bufio.Scanner
	cur   sseFrame
	err   error
	first bool
}

func newSSEScanner(r io.Reader) *sseScanner {
	scn := bufio.NewScanner(r)
	scn.Buffer(nil, sseMaxScanSize)
	return &sseScanner{scn: scn, first: true}
}

// Next advances to the next non-empty frame. It returns false at end of
// stream or on transport error (see Err).
func (s *sseScanner) Next() bool {
	if s.err != nil {
		return false
	}
	var data, errData bytes.Buffer
	var event string
	flush := func() bool {
		if data.Len() == 0 && errData.Len() == 0 {
			// Nothing accumulated: comment-only frame or a run of blank
			// lines. Skip instead of dispatching an empty document.
			return false
		}
		s.cur = sseFrame{event: event, data: data.Bytes(), errData: errData.Bytes()}
		return true
	}
	for s.scn.Scan() {
		line := s.scn.Bytes()
		if s.first {
			// The EventSource spec strips one leading U+FEFF BOM.
			line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
			s.first = false
		}
		if len(line) == 0 {
			if flush() {
				return true
			}
			data.Reset()
			errData.Reset()
			event = ""
			continue
		}
		name, value, _ := bytes.Cut(line, []byte(":"))
		if len(value) > 0 && value[0] == ' ' {
			value = value[1:]
		}
		switch string(name) {
		case "": // comment line (": keep-alive")
		case "event":
			event = string(value)
		case "data":
			if data.Len()+len(value)+1 > sseMaxScanSize {
				s.err = fmt.Errorf("SSE frame exceeds %d bytes", sseMaxScanSize)
				return false
			}
			data.Write(value)
			data.WriteByte('\n')
		case "error":
			errData.Write(value)
			errData.WriteByte('\n')
		}
	}
	s.err = s.scn.Err()
	// A final frame not terminated by a blank line is still dispatched, like
	// browsers do, so a server that closes right after the last payload is
	// not silently truncated.
	if s.err == nil && flush() {
		return true
	}
	return false
}

func (s *sseScanner) Frame() sseFrame { return s.cur }

func (s *sseScanner) Err() error { return s.err }

// streamErrorSnippetLimit bounds how much of an undecodable frame is carried
// into the returned error for diagnostics.
const streamErrorSnippetLimit = 2048

func streamErrorSnippet(payload []byte) string {
	s := strings.TrimSpace(string(payload))
	if len(s) <= streamErrorSnippetLimit {
		return s
	}
	cut := streamErrorSnippetLimit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// streamServerError is a failure the server reported inside an SSE stream.
// It keeps the HTTP-style status code structurally so retry classification
// (httpStatusFromError) treats streamed errors like their pre-stream
// equivalents: 5xx retryable, 4xx not. emitted records whether chunks were
// already delivered to the caller before the failure: retrying such a call
// would stream the same deltas twice, so classification refuses the code.
type streamServerError struct {
	code       int
	msg        string
	diagnostic string
	emitted    bool
	retryAfter time.Duration
}

func (e *streamServerError) Error() string {
	if e.code > 0 {
		return fmt.Sprintf("server error %d: %s", e.code, e.msg)
	}
	return "server error: " + e.msg
}

// streamTruncatedError reports an SSE stream that was cut mid-generation by
// the server or a proxy. Two forms: a stream that ended cleanly at the
// transport level but never carried a terminal marker (no [DONE] and no
// finish_reason for the OpenAI dialect, no stop_reason-bearing message_delta
// for the Anthropic one, neither response.completed nor response.incomplete
// for Codex; issue #86), and a frame or event that arrived framed but ended
// inside its JSON, which the decoder reports as a syntax error at the end of
// its input (issue #384); the second form carries that error as cause.
// emitted mirrors streamServerError.emitted: once deltas reached the caller a
// retry would stream the same text twice, so classification refuses to retry
// (see isRetryableLLMError).
type streamTruncatedError struct {
	emitted bool
	// cause is the decoder's error for an event cut inside its JSON, nil for
	// a stream cut between events; reachable through Unwrap for logs.
	cause error
}

func (e *streamTruncatedError) Error() string {
	if e.cause != nil {
		// The cause can carry server bytes (the OpenAI reader's frame
		// snippet); httpStatusFromError matches this type ahead of its
		// message scan, so they are never read as a status.
		return "stream truncated: an event arrived with incomplete JSON (" + e.cause.Error() + ")"
	}
	// Digit-free on purpose: httpStatusFromError falls back to scanning the
	// message for status-code substrings.
	return "stream truncated: connection closed before a terminal marker ([DONE] or finish_reason)"
}

func (e *streamTruncatedError) Unwrap() error { return e.cause }

// streamDecodeTruncation classifies err, the failure of decoding one framed
// SSE event, as a cut inside that event: a *json.SyntaxError whose diagnostic
// is the decoder's end-of-input one (endOfInputDiagnostic names its spellings
// across Go releases). Every other syntax error names a byte the server did
// send: a malformed event, not a cut, and nil is returned so the caller keeps
// its own contract for it.
//
// payloadLen, when the caller has the decoded payload (the OpenAI-compatible
// reader), is its length, and the error must then lie inside it - at its very
// end for a spelling that names a byte, since the decoder consumed the whole
// payload before it ran out: that rules out a malformed but complete event
// whose whitespace happens to fall inside a token, such as `{"a":nu ll}` or a
// JSON string split across two data: lines, where the same diagnostic fires
// short of the end. The SDK streams hand out no payload, so Codex and
// Anthropic pass 0 and take the diagnostic alone: a bounded heuristic that
// treats such an event as a cut too - kept text, no tool call, a retry before
// output or a continue after it, never a replay - which is the safe side of
// the ambiguity, and no encoder writes a raw space or newline inside a
// literal, a number or an SSE data string. The one SDK error with no syntax
// error in its chain is the in-band error event, spelled "received error
// while streaming: <payload>" by both SDKs; when that payload ends inside its
// JSON it is re-parsed and classified here. The spelling is pinned by the
// stream tests, which drive the real SDK decoders, so a renamed message fails
// the suite instead of silently falling back to the transport branch.
func streamDecodeTruncation(err error, emitted bool, payloadLen int) *streamTruncatedError {
	var syn *json.SyntaxError
	if err == nil {
		return nil
	}
	if !errors.As(err, &syn) {
		// The SDK decoders answer an event carrying an "error" member without
		// decoding the rest of the frame - openai-go extracts the member with
		// gjson, anthropic's reports an event typed "error" - and both spell
		// the result "received error while streaming: <payload>". When that
		// payload itself ends inside its JSON the event was cut like any
		// other (issue #384); a payload that decodes whole is a real in-band
		// error and keeps the transport contract it had.
		if payload, ok := sdkStreamErrorPayload(err); ok {
			var v any
			if syn, ok := json.Unmarshal([]byte(payload), &v).(*json.SyntaxError); ok && endOfInputDiagnostic(syn.Error(), syn.Offset, 0) {
				// The decoder error is derived here, so keep both the SDK's
				// error and it reachable for logs.
				return &streamTruncatedError{emitted: emitted, cause: errors.Join(err, syn)}
			}
		}
		return nil
	}
	if !endOfInputDiagnostic(syn.Error(), syn.Offset, payloadLen) {
		return nil
	}
	return &streamTruncatedError{emitted: emitted, cause: err}
}

// sdkStreamErrorPrefix is how both SDK stream decoders spell an in-band error
// event: "received error while streaming: <payload>". openai-go hands over the
// event's "error" member (the Codex backend's {"message":..., "type":...,
// "code":...}), anthropic-sdk-go the whole event ({"type":"error","error":
// {...}}).
const sdkStreamErrorPrefix = "received error while streaming: "

// sdkStreamErrorPayload returns the payload of the SDK's in-band error event
// in err's chain, however deep it is wrapped: the text of the error the SDK
// built after its own prefix, so a message that quotes the prefix does not
// move where the payload starts.
func sdkStreamErrorPayload(err error) (string, bool) {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if s := e.Error(); strings.HasPrefix(s, sdkStreamErrorPrefix) {
			return s[len(sdkStreamErrorPrefix):], true
		}
	}
	return "", false
}

// inBandStatus reads the SDK's in-band error event in err's chain. decoded
// reports a payload that is whole JSON: such an event is judged by its fields
// alone, so a status or a connection phrase in the words of its message
// decides nothing. Its status is 503 for an overload (isOverloadPayload),
// else the HTTP status its numeric code names (a number or a numeric string,
// at the top level or in a nested error object), else 0. A payload that does
// not decode leaves err to the usual classification.
func inBandStatus(err error) (status int, decoded bool) {
	payload, ok := sdkStreamErrorPayload(err)
	if !ok || !gjson.Valid(payload) {
		return 0, false
	}
	if isOverloadPayload(payload) {
		return 503, true
	}
	obj := gjson.Parse(payload)
	for _, o := range []gjson.Result{obj, obj.Get("error")} {
		if code := numericCode(o); code >= 400 && code < 600 {
			return code, true
		}
	}
	return 0, true
}

// isOverloadPayload reports whether the error object of a stream says the
// provider is overloaded or unavailable: the type is service_unavailable_error
// or overloaded_error, the code is server_is_overloaded, or a gateway put the
// status 503 or 529 in a numeric code. The verdict is read from those fields
// and from nothing else, so a refusal whose message happens to say
// "overloaded" stays final. The payload is the object itself, the event that
// wraps it (anthropic), or an object nested one level deeper by a gateway, and
// either level may carry the verdict. It is the one test of an overload: the
// SDK-decoded streams (Codex, Anthropic) and the lenient OpenAI-compatible
// reader (newStreamServerError) both ask it.
func isOverloadPayload(payload string) bool {
	if !gjson.Valid(payload) {
		return false
	}
	obj := gjson.Parse(payload)
	return isOverloadObject(obj) || isOverloadObject(obj.Get("error"))
}

// isOverloadObject reads the verdict of isOverloadPayload off one JSON object.
func isOverloadObject(obj gjson.Result) bool {
	if !obj.IsObject() {
		return false
	}
	switch obj.Get("type").String() {
	case "service_unavailable_error", "overloaded_error":
		return true
	}
	if obj.Get("code").String() == "server_is_overloaded" {
		return true
	}
	switch numericCode(obj) {
	case 503, 529:
		return true
	}
	return false
}

// numericCode is the code member of a JSON object as a number, written as one
// or as a numeric string; 0 when it is neither.
func numericCode(obj gjson.Result) int {
	if !obj.IsObject() {
		return 0
	}
	code := obj.Get("code")
	if code.Type != gjson.Number && code.Type != gjson.String {
		return 0
	}
	return int(code.Int())
}

// endOfInputDiagnostic reports whether msg, the text of the decoder's syntax
// error at offset, is its end-of-input diagnostic for a payload of payloadLen
// bytes (0 when the caller has none). encoding/json gives it as:
//
//   - "unexpected end of JSON input": the input stopped. Up to Go 1.26 the
//     offset is the end of the payload, between tokens or inside a string.
//     From Go 1.27, which runs encoding/json on encoding/json/v2, a cut inside
//     a number, an escape sequence or a multi-byte character reads the same,
//     with the offset at the start of that token, while a cut literal still
//     stands at the end (issue #610). The decoder gives it only when the
//     input has ended, so any offset inside the payload is a cut;
//   - "invalid character ' ' ...": up to Go 1.26, the end-of-input probe (a
//     single space) landing inside an unfinished literal, number or escape;
//   - the newline the SDK decoders append to every data line, landing inside
//     a token: "invalid character '\n' ..." on every release, and from Go
//     1.27 an escape sequence the newline cut short (sdkEscapeCut).
//
// The last two name a byte, which in a complete event is whitespace inside a
// token rather than a cut, so with the payload at hand the error must stand
// at its end.
func endOfInputDiagnostic(msg string, offset int64, payloadLen int) bool {
	if payloadLen > 0 && offset > int64(payloadLen) {
		return false
	}
	if msg == "unexpected end of JSON input" {
		return true
	}
	namesByte := strings.HasPrefix(msg, "invalid character ' '") ||
		strings.HasPrefix(msg, `invalid character '\n'`) ||
		sdkEscapeCut.MatchString(msg)
	return namesByte && (payloadLen == 0 || offset == int64(payloadLen))
}

// sdkEscapeCut is how Go 1.27 names an escape sequence the SDK's newline cut
// short: the sequence quoted, a backslash and at most a "u" with three hex
// digits, then the newline - `invalid escape sequence "\\\n" in string`,
// `invalid escape sequence "\\u12\n" in string`. An escape that was broken
// before the newline (`\uzz`, `\u12\`) quotes bytes the server sent and is
// not a cut.
var sdkEscapeCut = regexp.MustCompile(`^invalid escape sequence "\\\\(?:u[0-9A-Fa-f]{0,3})?\\n" in string$`)

// streamUndecodableError is a non-empty data frame of the OpenAI-compatible
// stream that is not JSON: the stream is corrupt (a server or a proxy wrote
// something else into it), so the read stops there. The message carries the
// frame so the operator sees what the server sent, and the decoder's own
// error stays reachable through Unwrap. It is final: never retried, before
// or after output, since a malformed stream is not a cut
// (isRetryableLLMError), and its text is never scanned for a status
// (httpStatusFromError), whatever the frame holds. A frame whose JSON merely
// stops short is not this error but a streamTruncatedError with this one as
// its cause (streamDecodeTruncation).
type streamUndecodableError struct {
	snippet string
	cause   error
}

func (e *streamUndecodableError) Error() string { return "undecodable SSE frame: " + e.snippet }

func (e *streamUndecodableError) Unwrap() error { return e.cause }

// IsStreamTruncated reports whether err carries a mid-response stream
// truncation, so callers (the ReAct loop) can persist the partial answer the
// same way they do for a user cancellation.
func IsStreamTruncated(err error) bool {
	var trunc *streamTruncatedError
	return errors.As(err, &trunc)
}

// streamTransportError wraps a transport-level failure that killed an SSE
// stream mid-read (connection reset, unexpected EOF, http2 stream error).
// emitted carries the same no-replay contract as streamServerError; the
// cause stays reachable for errors.Is/As through Unwrap, so cancellation
// and status classification see through the wrapper.
type streamTransportError struct {
	cause   error
	emitted bool
}

func (e *streamTransportError) Error() string { return e.cause.Error() }

func (e *streamTransportError) Unwrap() error { return e.cause }

// newStreamServerError parses a server-reported streaming failure. obj is
// the error object ({"code":400,"message":"...","type":"..."} for llama.cpp)
// or any other payload the server put in the error frame.
func newStreamServerError(obj []byte, emitted bool) error {
	msg := gjson.GetBytes(obj, "message").String()
	if msg == "" {
		msg = streamErrorSnippet(obj)
	}
	// The code is read where the SDK-decoded streams read it (inBandStatus):
	// the object itself, then an error object a gateway nested in it.
	parsed := gjson.ParseBytes(obj)
	code := 0
	var retryAfter time.Duration
	if parsed.Get("type").String() == "upstream_error" {
		v := parsed.Get("upstream_status")
		if v.Type == gjson.Number && v.Float() == float64(v.Int()) && v.Int() >= 400 && v.Int() < 600 {
			code = int(v.Int())
			r := parsed.Get("retry_after")
			if r.Type == gjson.Number && r.Float() > 0 && r.Float() <= 86400 {
				retryAfter = time.Duration(r.Float() * float64(time.Second))
			}
		}
	}
	if code == 0 {
		code = numericCode(parsed)
	}
	if code == 0 {
		code = numericCode(parsed.Get("error"))
	}
	if code == 0 && isOverloadPayload(string(obj)) {
		// An overload spelled by type or by a named code carries no status:
		// it is the 503 the SDK-decoded streams treat it as.
		code = 503
	}
	return &streamServerError{code: code, msg: msg, emitted: emitted, retryAfter: retryAfter}
}

type chatStreamText struct {
	reasoning, content strings.Builder
}

func (s *chatStreamText) appendDelta(delta *openai.ChatCompletionChunkChoiceDelta, emit func(StreamChunk)) {
	// One delta can finish reasoning and start the answer. Sending text
	// first would reopen the thinking row inside the first word.
	if r := openAIReasoningText(delta.RawJSON()); r != "" {
		s.reasoning.WriteString(r)
		emit(StreamChunk{ReasoningDelta: r})
	}
	if delta.Content != "" {
		s.content.WriteString(delta.Content)
		emit(StreamChunk{TextDelta: delta.Content})
	}
}

// Stream implements Provider.Stream over the lenient SSE path.
func (p *openAIProvider) Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (_ *Response, retErr error) {
	if ImageGenerationEnabled(ctx) {
		return p.streamImageGeneration(ctx, messages, tools, onChunk)
	}
	params := p.buildParams(messages, tools, true)
	defer func() { retErr = withToolSchemaRequest(retErr, params, false) }()

	var raw *http.Response
	err := p.client.Post(ctx, "chat/completions", params, &raw, option.WithJSONSet("stream", true))
	if err != nil {
		return nil, fmt.Errorf("openai stream: %w", err)
	}
	defer func() { _ = raw.Body.Close() }()

	var text chatStreamText
	var toolCalls []ToolCall
	var stopReason string
	var inputTokens, outputTokens, cachedInputTokens, reasoningTokens int
	var usageKnown bool
	var serviceTier string

	// Accumulate tool call deltas by index.
	type tcBuilder struct {
		progressBytes int
		id            string
		name          string
		args          string
		// Set once the name has been announced, so the arguments streaming in
		// after it do not repeat the announcement on every delta.
		named bool
	}
	builders := make(map[int]*tcBuilder)

	finalizeOpenAIToolBuilders := func() []ToolCall {
		var out []ToolCall
		for i := 0; i < len(builders); i++ {
			b, ok := builders[i]
			if !ok {
				continue
			}
			out = append(out, ToolCall{ID: b.id, Name: b.name, InputJSON: b.args})
		}
		return out
	}

	// emitted flips once any chunk reached the caller; a retry after that
	// would deliver the same deltas twice, so streamed server errors carry
	// it to disable retry classification.
	var emitted bool
	emit := func(c StreamChunk) {
		emitted = true
		onChunk(c)
	}

	scanner := newSSEScanner(raw.Body)
	var streamErr error
	var done bool

	for scanner.Next() {
		frame := scanner.Frame()

		if payload := bytes.TrimSpace(frame.errData); len(payload) > 0 {
			// llama.cpp <= 2025 mid-stream error frame ("error: {...}").
			streamErr = newStreamServerError(payload, emitted)
			break
		}

		payload := bytes.TrimSpace(frame.data)
		if len(payload) == 0 {
			continue
		}
		if bytes.HasPrefix(payload, []byte("[DONE]")) {
			done = true
			continue
		}
		if done {
			continue
		}
		if e := gjson.GetBytes(payload, "error"); e.Exists() && e.Type != gjson.Null {
			// Standard-shaped in-band error object (llama.cpp b9038+, gateways).
			// gjson is lenient: it reports the member even when the frame was
			// cut after it. Only a payload that decodes whole is a real error
			// event; a cut or malformed one goes through the frame's own
			// classification so the delivered text and the truncation contract
			// apply to it (issue #384).
			var whole any
			if uerr := json.Unmarshal(payload, &whole); uerr == nil {
				streamErr = newStreamServerError([]byte(e.Raw), emitted)
			} else {
				und := &streamUndecodableError{snippet: streamErrorSnippet(payload), cause: uerr}
				if trunc := streamDecodeTruncation(und, emitted, len(payload)); trunc != nil {
					streamErr = trunc
				} else {
					streamErr = und
				}
			}
			break
		}

		var chunk openai.ChatCompletionChunk
		if err := json.Unmarshal(payload, &chunk); err != nil {
			// A non-empty data frame that is not JSON means the stream is
			// corrupt; failing silently here would truncate the response.
			// Carry the payload so the operator sees what the server sent.
			// The reader also dispatches a last frame the server closed
			// without a blank line after it (sseScanner.Next), so a body cut
			// inside a data: line arrives here: when the decoder says the
			// JSON stopped short, this is a truncation like a stream cut
			// between frames (issue #384), and the branch after the loop
			// keeps the delivered text and drops the unfinished tool calls.
			und := &streamUndecodableError{snippet: streamErrorSnippet(payload), cause: err}
			if trunc := streamDecodeTruncation(und, emitted, len(payload)); trunc != nil {
				streamErr = trunc
			} else {
				streamErr = und
			}
			break
		}

		if chunk.ServiceTier != "" {
			serviceTier = string(chunk.ServiceTier)
		}
		if len(chunk.Choices) == 0 {
			if openAIUsageKnown(string(payload)) {
				usageKnown = true
				inputTokens = int(chunk.Usage.PromptTokens)
				outputTokens = int(chunk.Usage.CompletionTokens)
				cachedInputTokens = openAICachedInputTokens(string(payload))
				reasoningTokens = int(chunk.Usage.CompletionTokensDetails.ReasoningTokens)
			}
			continue
		}
		choice := chunk.Choices[0]

		if choice.FinishReason != "" {
			stopReason = mapOpenAIStopReason(string(choice.FinishReason))
		}

		text.appendDelta(&choice.Delta, emit)
		for _, tc := range choice.Delta.ToolCalls {
			idx := int(tc.Index)
			if _, ok := builders[idx]; !ok {
				builders[idx] = &tcBuilder{}
			}
			b := builders[idx]
			if tc.ID != "" {
				b.id = tc.ID
			}
			if tc.Function.Name != "" {
				b.name = tc.Function.Name
			}
			b.args += tc.Function.Arguments
			// The name arrives in the first delta of the call and the arguments
			// stream after it, which can take seconds on a long command. Naming
			// the call here is what keeps the transcript from standing still with
			// nothing but a Stop button; the call itself is still collected from
			// the builders when the stream ends.
			if !b.named && b.name != "" && b.id != "" {
				b.named = true
				emit(StreamChunk{ToolCallNamed: &ToolCall{ID: b.id, Name: b.name}})
			}
			if b.named && len(b.args) > b.progressBytes {
				emit(StreamChunk{ToolCallDelta: &ToolCall{ID: b.id, Name: b.name, InputJSON: b.args[b.progressBytes:]}})
				b.progressBytes = len(b.args)
			}
		}

		if openAIUsageKnown(string(payload)) {
			usageKnown = true
			inputTokens = int(chunk.Usage.PromptTokens)
			outputTokens = int(chunk.Usage.CompletionTokens)
			cachedInputTokens = openAICachedInputTokens(string(payload))
			reasoningTokens = int(chunk.Usage.CompletionTokensDetails.ReasoningTokens)
		}
	}

	fullContent := text.content.String()
	if streamErr == nil && !done {
		// After [DONE] the response is complete whatever happens to the
		// connection next; before it, a transport failure mid-read (reset,
		// unexpected EOF, http2 stream error, the stall guard) carries no
		// HTTP status. The wrapper keeps the emitted flag so classification
		// can retry it only while no delta reached the caller.
		if err := scanner.Err(); err != nil {
			streamErr = &streamTransportError{cause: err, emitted: emitted}
		}
	}
	if streamErr == nil && !done && stopReason == "" {
		// The transport closed cleanly but the server never finished the
		// response: no [DONE] and no finish_reason arrived. Fabricating an
		// end_turn here would pass half an answer off as a whole one
		// (issue #86), so the cut surfaces as an error instead. A stream
		// that carries a finish_reason without the [DONE] marker still
		// counts as complete: not every compatible server sends it.
		streamErr = &streamTruncatedError{emitted: emitted}
	}

	if streamErr != nil {
		if IsStreamTruncated(streamErr) || IsStreamStalled(streamErr) {
			// Keep the user-visible output the caller already saw, like the
			// cancellation branch below. Unfinished tool-call builders are dropped
			// deliberately: their arguments may be cut mid-JSON, and
			// replaying an invalid call is worse than losing it. A stall is
			// a cut the guard made instead of the server, and keeps the same
			// contract.
			if strings.TrimSpace(fullContent) != "" || strings.TrimSpace(text.reasoning.String()) != "" {
				return &Response{
					ServiceTier:       serviceTier,
					Content:           fullContent,
					Reasoning:         text.reasoning.String(),
					UsageKnown:        usageKnown,
					UsageIncomplete:   !usageKnown,
					InputTokens:       inputTokens,
					OutputTokens:      outputTokens,
					CachedInputTokens: cachedInputTokens,
					ReasoningTokens:   reasoningTokens,
				}, fmt.Errorf("openai stream: %w", streamErr)
			}
			return nil, fmt.Errorf("openai stream: %w", streamErr)
		}
		if errors.Is(streamErr, context.Canceled) {
			toolCalls = finalizeOpenAIToolBuilders()
			if strings.TrimSpace(fullContent) != "" || len(toolCalls) > 0 {
				sr := stopReason
				if sr == "" {
					if len(toolCalls) > 0 {
						sr = "tool_use"
					} else {
						sr = "end_turn"
					}
				}
				return &Response{
					ServiceTier:       serviceTier,
					Content:           fullContent,
					ToolCalls:         toolCalls,
					StopReason:        sr,
					UsageKnown:        usageKnown,
					UsageIncomplete:   !usageKnown,
					InputTokens:       inputTokens,
					OutputTokens:      outputTokens,
					CachedInputTokens: cachedInputTokens,
					ReasoningTokens:   reasoningTokens,
				}, fmt.Errorf("openai stream: %w", streamErr)
			}
		}
		return nil, fmt.Errorf("openai stream: %w", streamErr)
	}

	toolCalls = finalizeOpenAIToolBuilders()
	for i := range toolCalls {
		tc := toolCalls[i]
		emit(StreamChunk{ToolCall: &tc})
	}

	if stopReason == "" {
		if len(toolCalls) > 0 {
			stopReason = "tool_use"
		} else {
			stopReason = "end_turn"
		}
	}

	return &Response{
		ServiceTier:       serviceTier,
		Content:           fullContent,
		ToolCalls:         toolCalls,
		StopReason:        stopReason,
		UsageKnown:        usageKnown,
		UsageIncomplete:   !usageKnown,
		InputTokens:       inputTokens,
		OutputTokens:      outputTokens,
		CachedInputTokens: cachedInputTokens,
		ReasoningTokens:   reasoningTokens,
	}, nil
}
