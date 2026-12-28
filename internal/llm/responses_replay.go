package llm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"slices"
	"strings"

	"github.com/openai/openai-go/responses"
	"github.com/tidwall/gjson"
)

const (
	responsesReplayVersion        = 2
	responsesReplayRuntimeVersion = 3
	maxResponsesReplayItems       = 256
	maxResponsesReplayBytes       = 2 << 20
	// Reconciliation has a separate ceiling from the private replay record.
	maxResponsesObservedItems     = 4096
	maxResponsesArgumentFragments = 1 << 18
	maxResponsesCanonicalBytes    = 16 * maxResponsesReplayBytes
	// Each input byte expands to at most six bytes when JSON-escaped. The
	// three fingerprints are capped separately; the rest is record framing
	// and the shallow indentation added by FileStore.
	maxResponsesFingerprintBytes = sha256.Size * 2
	maxResponsesStoredBytes      = 6*(maxResponsesReplayBytes+maxResponsesRuntimeBytes+3*maxResponsesFingerprintBytes) + 1024
)

// ResponsesReplay is scoped, private provider history. It replaces a canonical
// assistant row only if both that row and its projected request prefix match.
type ResponsesReplay struct {
	scope, prefix, row string
	items              string
	runtimeBefore      string
	parts              []string // immutable slices of the compact array, never a second copy
	runtime            *responsesRuntimeUpdate
}

type responsesReplayRecord struct {
	Version int    `json:"version"`
	Scope   string `json:"scope"`
	Prefix  string `json:"prefix"`
	Row     string `json:"row"`
	// Keep this an escaped JSON string so indenting the enclosing document
	// doesn't expand provider-controlled nesting in the item array.
	Items         string `json:"items"`
	RuntimeBefore string `json:"runtime_before,omitempty"`
}

func (r ResponsesReplay) MarshalJSON() ([]byte, error) {
	if !r.fitsRecord() {
		return []byte("null"), nil
	}
	version := responsesReplayVersion
	if r.runtimeBefore != "" {
		version = responsesReplayRuntimeVersion
	}
	return json.Marshal(responsesReplayRecord{version, r.scope, r.prefix, r.row, r.items, r.runtimeBefore})
}

func (r *ResponsesReplay) UnmarshalJSON(data []byte) error {
	*r = ResponsesReplay{}
	// Invalid or obsolete private metadata should not make history unreadable.
	if len(data) > maxResponsesStoredBytes {
		return nil
	}
	var record responsesReplayRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil
	}
	if !validResponsesReplayEnvelope(data, record.Version) {
		return nil
	}
	switch record.Version {
	case responsesReplayVersion:
		if record.RuntimeBefore != "" {
			return nil
		}
	case responsesReplayRuntimeVersion:
		if record.RuntimeBefore == "" {
			return nil
		}
	default:
		return nil
	}
	loaded := ResponsesReplay{scope: record.Scope, prefix: record.Prefix, row: record.Row, items: record.Items, runtimeBefore: record.RuntimeBefore}
	if !loaded.fitsRecord() || loaded.items[0] != '[' || !json.Valid([]byte(loaded.items)) || !loaded.prepare() {
		return nil
	}
	raw := make([]json.RawMessage, len(loaded.parts))
	for i, part := range loaded.parts {
		raw[i] = json.RawMessage(part)
	}
	output, ok := parseResponsesOutput(raw, "")
	if !ok || !output.replayable || loaded.row != responsesReplayRow(output.text, output.reasoning, output.calls) {
		return nil
	}
	// Only seal's compact encoding can be hashed directly as SDK input.
	if encoded, err := json.Marshal(raw); err == nil && string(encoded) == loaded.items {
		*r = loaded
	}
	return nil
}

func validResponsesReplayEnvelope(data []byte, version int) bool {
	if version != responsesReplayVersion && version != responsesReplayRuntimeVersion {
		return false
	}
	// Unmarshal has already checked JSON syntax and field types. Walk the
	// original keys because struct decoding hides duplicates and case aliases.
	seen := make(map[string]bool, 6)
	strict, runtimeVersion := true, false
	gjson.ParseBytes(data).ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "version", "scope", "prefix", "row", "items", "runtime_before":
			strict = strict && !seen[key.Str]
			seen[key.Str] = true
		default:
			strict = false
		}
		// A later v2 tag must not hide an earlier v3 tag from validation.
		runtimeVersion = runtimeVersion || strings.EqualFold(key.Str, "version") && value.Int() == responsesReplayRuntimeVersion
		return true
	})
	if version == responsesReplayVersion {
		return !runtimeVersion
	}
	return strict && runtimeVersion
}

func (r *ResponsesReplay) prepare() bool {
	if r.runtimeBefore != "" {
		update, ok := decodeResponsesRuntime(r.runtimeBefore)
		if !ok {
			return false
		}
		r.runtime = &update
	}
	gjson.Parse(r.items).ForEach(func(_, item gjson.Result) bool {
		r.parts = append(r.parts, item.Raw)
		return len(r.parts) <= maxResponsesReplayItems
	})
	return len(r.parts) > 0 && len(r.parts) <= maxResponsesReplayItems
}

func (r ResponsesReplay) fitsRecord() bool {
	return r.scope != "" && len(r.scope) <= maxResponsesFingerprintBytes && r.prefix != "" && len(r.prefix) <= maxResponsesFingerprintBytes &&
		r.row != "" && len(r.row) <= maxResponsesFingerprintBytes && r.items != "" && len(r.items) <= maxResponsesReplayBytes &&
		len(r.runtimeBefore) <= maxResponsesRuntimeBytes
}

// MatchesMessage reports whether the accepted assistant row still represents
// this response. Projection additionally checks the scope and prefix.
func (r *ResponsesReplay) MatchesMessage(m Message) bool {
	return r != nil && r.row != "" && m.Role == RoleAssistant && !m.Ephemeral && !m.Truncated && len(m.ImageParts) == 0 &&
		r.row == responsesReplayRow(m.Content, m.Reasoning, m.ToolCalls)
}

func responsesReplayRow(content, reasoning string, calls []ToolCall) string {
	// Session history trims the edges of a complete assistant answer. Keep
	// those edges on the wire without treating persistence as a row edit.
	data, _ := json.Marshal(struct {
		Content, Reasoning string
		Calls              []ToolCall `json:",omitempty"`
	}{strings.TrimSpace(content), reasoning, calls})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type responsesWireOptions struct {
	instructionPrefix                                     string
	codex, persistent                                     bool
	leadingDeveloper, dynamicInstructions, losslessReplay bool
	validateTerminal                                      bool
	scope                                                 string
	configure                                             func(*responses.ResponseNewParams)
	project                                               bool
	tentativeScope                                        bool
	route                                                 string
	auxiliary                                             *responsesAuxiliaryRequest
	replayDiagnostic                                      *codexReplayAttempt
}

type responsesReplayRequest struct {
	persistent       bool
	enabled          bool
	skipCapture      bool
	validateTerminal bool
	opaqueInput      bool
	scope, prefix    string
	runtimeBefore    string
	terminal         func(string)
	captureOmitted   func(string)
	projection       ResponsesProjection
	guardedAuxiliary bool
	auxiliaryErr     error
}

func (r responsesReplayRequest) auxiliaryTerminalError(transformed bool) error {
	if r.guardedAuxiliary && transformed {
		return errResponsesAuxiliaryTransformed
	}
	return nil
}

type responsesProtocolError struct {
	label    string
	blocking bool
}

func (e *responsesProtocolError) Error() string {
	if e.blocking {
		return e.label + ": invalid terminal output"
	}
	return e.label + " stream: inconsistent terminal output"
}

// IsResponsesProtocolError identifies a refused terminal response. The partial
// text returned alongside it can be kept, but the response is not executable.
func IsResponsesProtocolError(err error) bool {
	var protocol *responsesProtocolError
	return errors.As(err, &protocol)
}

func (r responsesReplayRequest) active() bool {
	return r.enabled && !r.skipCapture && r.scope != "" && len(r.scope) <= maxResponsesFingerprintBytes && r.prefix != ""
}

func (r responsesReplayRequest) seal(rawItems []json.RawMessage, resp *Response) *ResponsesReplay {
	if !r.active() || resp == nil || resp.CutToolCall != nil || len(resp.GeneratedImages) != 0 || !replayItemsMatch(rawItems, resp) {
		return nil
	}
	items, err := json.Marshal(rawItems)
	if err != nil || len(items) > maxResponsesReplayBytes {
		return nil
	}
	replay := &ResponsesReplay{scope: r.scope, prefix: r.prefix, row: responsesReplayRow(resp.Content, resp.Reasoning, resp.ToolCalls), items: string(items), runtimeBefore: r.runtimeBefore}
	if !replay.prepare() {
		return nil
	}
	return replay
}

func (r *ResponsesReplay) project(m Message, scope, prefix string) ([]string, replayRejection) {
	switch {
	case r == nil:
		return nil, replayInvalidEnvelope
	case r.scope != scope:
		return nil, replayScopeMismatch
	case r.prefix != prefix:
		return nil, replayPrefixMismatch
	case !r.MatchesMessage(m):
		return nil, replayRowMismatch
	case len(r.parts) == 0:
		return nil, replayInvalidEnvelope
	}
	return r.parts, ""
}

// projectedResponsesPrefix hashes options once and then each input item once.
// A newline separates JSON values: Marshal never emits a literal newline in a
// string. Hashing each item uses the SDK's own representation, including its
// raw JSON overrides and any otherwise unmodeled item fields.
type projectedResponsesPrefix struct{ h hash.Hash }

func (p projectedResponsesPrefix) fork() (projectedResponsesPrefix, bool) {
	cloner, ok := p.h.(hash.Cloner)
	if !ok {
		return projectedResponsesPrefix{}, false
	}
	h, err := cloner.Clone()
	return projectedResponsesPrefix{h}, err == nil
}

func newProjectedResponsesPrefix(params responses.ResponseNewParams) projectedResponsesPrefix {
	// The SDK applies extra fields by iterating a map. Their order in the
	// request object can vary even though their names and values are the same.
	wire, err := json.Marshal(params)
	if err != nil {
		return projectedResponsesPrefix{}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(wire, &fields); err != nil || fields == nil {
		return projectedResponsesPrefix{}
	}
	p := projectedResponsesPrefix{h: sha256.New()}
	_, _ = io.WriteString(p.h, "coddy-responses-prefix-v1\n")
	p.add(fields)
	return p
}

func (p *projectedResponsesPrefix) add(value any) []byte {
	if p.h == nil {
		return nil
	}
	wire, err := json.Marshal(value)
	if err != nil {
		p.h = nil
		return nil
	}
	p.addWire(wire)
	return wire
}

func (p *projectedResponsesPrefix) addWire(wire []byte) {
	if p.h == nil {
		return
	}
	_, _ = p.h.Write(wire)
	_, _ = io.WriteString(p.h, "\n")
}

func (p *projectedResponsesPrefix) sum() string {
	if p.h == nil {
		return ""
	}
	return hex.EncodeToString(p.h.Sum(nil))
}

type replayWireItem struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Role      string `json:"role,omitempty"`
	Status    string `json:"status"`
	CallID    string `json:"call_id"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Content   []struct {
		Type    string  `json:"type"`
		Text    *string `json:"text"`
		Refusal *string `json:"refusal"`
	} `json:"content"`
	Summary []struct {
		Type string  `json:"type"`
		Text *string `json:"text"`
	} `json:"summary"`
}

// encoding/json folds field names and accepts repeated keys. The provider
// receives the original JSON and may interpret those keys differently.
func unambiguousResponsesItem(data json.RawMessage, kind string) bool {
	return unambiguousResponsesObject(gjson.ParseBytes(data), kind)
}

func unambiguousResponsesObject(item gjson.Result, kind string) bool {
	seen := make(map[string]bool)
	valid := true
	item.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		switch strings.ToUpper(name) {
		case "TYPE", "ROLE", "ID", "CALL_ID", "NAMESPACE", "NAME", "ARGUMENTS", "STATUS", "CONTENT", "SUMMARY":
			valid = !seen[name] && name == strings.ToLower(name)
			seen[name] = true
			if name == "type" {
				valid = valid && value.Str == kind
			}
			if name == "role" {
				valid = valid && kind == "message" && value.Str == "assistant"
			}
		}
		return valid
	})
	return valid && seen["type"] && (kind != "message" || seen["role"])
}

// Only inspect the canonical part fields that slimming re-encodes. Extension
// data can differ from the terminal array or disappear from the slim copy.
func validResponsesTextParts(item gjson.Result, kind string) bool {
	var parts gjson.Result
	switch kind {
	case "message":
		parts = item.Get("content")
	case "reasoning":
		parts = item.Get("summary")
	default:
		return true
	}
	if parts.Type == gjson.Null {
		return true // Absent and explicit null both project to a nil slice.
	}
	if !parts.IsArray() {
		return false
	}
	valid := true
	parts.ForEach(func(_, part gjson.Result) bool {
		if !part.IsObject() {
			valid = false
			return false
		}
		seen := make(map[string]bool)
		part.ForEach(func(key, _ gjson.Result) bool {
			name := key.String()
			field := strings.ToUpper(name)
			if field == "TYPE" || field == "TEXT" || field == "REFUSAL" && kind == "message" {
				valid = name == strings.ToLower(field) && !seen[field]
				seen[field] = true
			}
			return valid
		})
		partType := part.Get("type")
		valid = valid && partType.Type == gjson.String
		switch {
		case kind == "reasoning" && partType.Str == "summary_text", kind == "message" && partType.Str == "output_text":
			valid = valid && part.Get("text").Type == gjson.String
		case kind == "message" && partType.Str == "refusal":
			valid = valid && part.Get("refusal").Type == gjson.String
		}
		return valid
	})
	return valid
}

// Only Persistent declares a namespace. A name from an undeclared namespace
// must never resolve to a local tool. Older Responses routes keep their
// existing flat names. Saved items retain the clock name for replay.
func (s *responsesReplayStream) resolveNamespace(i *replayWireItem) bool {
	if s != nil && !s.persistent {
		return i.Namespace == ""
	}
	switch i.Namespace {
	case "":
		return s == nil || i.Name != CodexClockTime && i.Name != CodexClockSleep
	case "clock":
		return i.Name == "" || i.Name == "curr_time" || i.Name == "sleep"
	default:
		return false
	}
}

func (i replayWireItem) toolName() string {
	if i.Namespace != "" && i.Name != "" {
		return i.Namespace + "." + i.Name
	}
	return i.Name
}

func (i replayWireItem) call() ToolCall {
	return ToolCall{ID: i.CallID, Name: i.toolName(), InputJSON: i.Arguments}
}

type projectedResponsesOutput struct {
	text, reasoning string
	calls           []ToolCall
	cut             *ToolCall
	replayable      bool
}

// Native actions do not contribute canonical text or calls. Anything we cannot
// represent must not be replayed as if the row still represented it verbatim.
func parseResponsesOutput(raw []json.RawMessage, stop string) (projectedResponsesOutput, bool) {
	return parseObservedOutput(raw, stop, false, nil, nil)
}

func parseObservedOutput(raw []json.RawMessage, stop string, live bool, stream *responsesReplayStream, indexes []int64) (projectedResponsesOutput, bool) {
	var text, summary strings.Builder
	var output projectedResponsesOutput
	output.replayable = stop == "" && len(raw) != 0
	ids := make(map[string]bool)
	callIDs := make(map[string]bool)
	var terminalCalls map[responsesCallAlias]string
	if stream != nil {
		terminalCalls = make(map[responsesCallAlias]string)
	}
	for index, data := range raw {
		var item replayWireItem
		if json.Unmarshal(data, &item) != nil || item.Type == "" || item.ID != "" && ids[item.ID] || !validProjectedResponsesItem(data, item, live) {
			return projectedResponsesOutput{}, false
		}
		if item.ID != "" {
			ids[item.ID] = true
		}
		position := int64(index)
		if indexes != nil {
			position = indexes[index]
		}
		if stream != nil && !stream.matchesItemID(position, item.ID, item.Type) {
			return projectedResponsesOutput{}, false
		}
		switch item.Type {
		case "message":
			if item.Role != "assistant" || len(item.Content) == 0 && !item.unfinished() || !item.complete() && (stop == "" || !item.unfinished()) {
				return projectedResponsesOutput{}, false
			}
			for _, part := range item.Content {
				switch {
				case part.Type == "output_text" && part.Text != nil:
					text.WriteString(*part.Text)
				case part.Type == "refusal" && part.Refusal != nil:
					text.WriteString(*part.Refusal)
					output.replayable = false
				default:
					return projectedResponsesOutput{}, false
				}
			}
		case "reasoning":
			if !item.complete() && (stop == "" || !item.unfinished()) {
				return projectedResponsesOutput{}, false
			}
			for _, part := range item.Summary {
				if part.Type != "summary_text" || part.Text == nil {
					return projectedResponsesOutput{}, false
				}
				if *part.Text == "" {
					continue
				}
				summary.WriteString(reasoningPartSeparator(summary.String()))
				summary.WriteString(*part.Text)
			}
		case "function_call":
			id := strings.TrimSpace(item.CallID)
			if id == "" || strings.TrimSpace(item.Name) == "" || callIDs[id] || output.cut != nil || !stream.resolveNamespace(&item) {
				return projectedResponsesOutput{}, false
			}
			callIDs[id] = true
			if stream != nil {
				identity, ok := stream.callAliases.bind(position, item.ID, item.CallID, item.Name, item.Namespace)
				if !ok || identity.namespace != replayFieldDigest(item.Namespace) {
					return projectedResponsesOutput{}, false
				}
				terminalCalls[identity.keys[responsesCallID]] = item.Arguments
			}
			call := item.call()
			switch {
			case stop == "max_tokens" && item.unfinished():
				output.cut = &call
			case item.complete() && (stop == "" || item.Status == "completed") && json.Valid([]byte(item.Arguments)):
				output.calls = append(output.calls, call)
			default:
				return projectedResponsesOutput{}, false
			}
		default:
			output.replayable = false
		}
	}
	if stream != nil && (!stream.matchesCallAliases(terminalCalls) || !stream.checkArguments(terminalCalls)) {
		return projectedResponsesOutput{}, false
	}
	output.text, output.reasoning = text.String(), summary.String()
	return output, true
}

func (i replayWireItem) complete() bool { return i.Status == "" || i.Status == "completed" }

func (i replayWireItem) unfinished() bool {
	return i.Status == "incomplete" || i.Status == "in_progress"
}

func replayItemsMatch(raw []json.RawMessage, resp *Response) bool {
	if len(raw) == 0 || len(raw) > maxResponsesReplayItems {
		return false
	}
	var size int
	for _, data := range raw {
		size += len(data)
		if size > maxResponsesReplayBytes {
			return false
		}
	}
	output, ok := parseResponsesOutput(raw, "")
	return ok && output.replayable && resp.Content == output.text && resp.Reasoning == output.reasoning && slices.Equal(resp.ToolCalls, output.calls)
}

// The completed response's output array is authoritative. Some Responses
// servers omit it; their indexed done events can stand in only when the
// observed indexes are contiguous and none of their item identities conflict.
type responsesReplayStream struct {
	persistent                                             bool
	continueTurn                                           bool
	progressName                                           string
	finished, invalid, invalidFallback, fallbackOverBudget bool
	sawCall, sawDone                                       bool
	transformed                                            bool
	terminalRaw, incompleteReason                          string
	output                                                 string
	done                                                   map[int64]json.RawMessage
	deferredDone                                           map[[32]byte]json.RawMessage
	identities                                             map[int64]replayItemIdentity
	itemIDs                                                map[[32]byte]observedResponsesItem
	provisionalCalls                                       map[[32]byte]replayObservedCall
	announcedCalls                                         map[[32]byte]replayObservedCall
	callAliases                                            responsesCallAliases
	currentCall                                            *responsesCallIdentity
	arguments                                              []responsesArgumentFragment
	argumentBytes                                          int
	legacyCalls                                            []json.RawMessage
	legacyIndexes                                          []int64
	doneBytes                                              int
	canonicalDoneBytes                                     int
}

type replayItemIdentity struct {
	id       [32]byte
	kind     [32]byte
	done     bool
	required bool
}

type observedResponsesItem struct {
	index int64
	kind  [32]byte
}

type replayObservedCall struct {
	name, arguments [32]byte
	status          string
}

func replayFieldDigest(field string) [32]byte {
	if field == "" {
		return [32]byte{}
	}
	return sha256.Sum256([]byte(field))
}

func (s *responsesReplayStream) observeArguments(ev responses.ResponseStreamEventUnion) {
	fields, ok := responsesWireFields(gjson.Parse(ev.RawJSON()), "output_index", "item_id", "call_id", "name", "namespace", "delta", "arguments")
	index, indexOK := responsesWireIndex(fields["output_index"])
	done := ev.Type == "response.function_call_arguments.done"
	value := fields["delta"]
	if done {
		value = fields["arguments"]
	}
	if !ok || !indexOK || value.Type != gjson.String || !responsesWireType(fields["item_id"], gjson.String, true) ||
		!responsesWireType(fields["call_id"], gjson.String, true) || !responsesWireType(fields["name"], gjson.String, true) {
		s.invalid = true
		return
	}
	// Argument fragments may repeat the short function name without its
	// namespace. Bind both parts independently across the whole stream.
	namespace := fields["namespace"].Str
	if !responsesWireType(fields["namespace"], gjson.String, true) || namespace != "" && (!s.persistent || namespace != "clock") {
		s.invalid = true
		return
	}
	identity, ok := s.callAliases.bind(index, fields["item_id"].Str, fields["call_id"].Str, fields["name"].Str, namespace)
	if !ok || identity == nil || len(s.arguments) >= maxResponsesArgumentFragments || len(value.Str) > maxResponsesCanonicalBytes-s.argumentBytes {
		s.invalid = true
		return
	}
	s.currentCall = identity
	s.trackItemID(index, fields["item_id"].Str, "function_call")
	if index >= 0 {
		s.track(index, fields["item_id"].Str, "function_call", false, false)
	}
	// An unescaped value can be a substring of the entire SDK frame.
	s.arguments = append(s.arguments, responsesArgumentFragment{identity.firstAlias(), strings.Clone(value.Str), done})
	s.argumentBytes += len(value.Str)
}

func (s *responsesReplayStream) observe(ev responses.ResponseStreamEventUnion, strict bool) {
	s.currentCall = nil
	s.progressName = ""
	if s.finished || s.invalid {
		s.invalid = true
		return
	}
	rawEvent := gjson.Parse(ev.RawJSON())
	// Validate the frequent text events in one pass over the frame.
	switch ev.Type {
	case "response.output_text.delta", "response.output_text.done", "response.output_text.annotation.added", "response.refusal.delta", "response.refusal.done":
		s.trackDelta(rawEvent, ev.Type, "message", strict)
		return
	case "response.reasoning_summary_part.added", "response.reasoning_summary_part.done", "response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_summary.delta", "response.reasoning_summary.done":
		s.trackDelta(rawEvent, ev.Type, "reasoning", strict)
		return
	}
	typeFields, ok := responsesWireFields(rawEvent, "type")
	if !ok || typeFields["type"].Str != ev.Type {
		s.invalid = true
		return
	}
	switch ev.Type {
	case "response.completed", "response.incomplete", "response.failed":
		s.finished = true
		fields, ok := responsesWireFields(rawEvent, "response")
		if !ok {
			s.invalid = true
			return
		}
		if response := fields["response"]; response.Exists() {
			terminal, ok := responsesTerminalFields(response, strings.TrimPrefix(ev.Type, "response."))
			if !ok {
				s.invalid = true
				return
			}
			if s.persistent {
				fields, valid := responsesWireFields(response, "end_turn")
				flag := fields["end_turn"]
				if !valid || flag.Type != gjson.Null && flag.Type != gjson.True && flag.Type != gjson.False {
					s.invalid = true
					return
				}
				s.continueTurn = flag.Type == gjson.False
			}
			s.output = terminal["output"].Raw
			s.transformed = terminal["input_transformations"].Get("0").Exists()
			s.incompleteReason = terminal["incomplete_details"].Get("reason").Str
			s.terminalRaw = response.Raw
		}
	case "response.output_item.added", "response.output_item.done":
		done := ev.Type == "response.output_item.done"
		fields, ok := responsesWireFields(rawEvent, "output_index", "item")
		parsed := fields["item"]
		identityFields, identityOK := responsesWireFields(parsed, "type", "id")
		kind, itemID := identityFields["type"].Str, identityFields["id"].Str
		index, indexOK := responsesWireIndex(fields["output_index"])
		if !ok || !identityOK || !indexOK || kind == "" || kind != ev.Item.Type || !responsesWireType(identityFields["id"], gjson.String, true) {
			s.invalid = true
			return
		}
		if !strict && kind != "function_call" {
			s.trackItemID(index, itemID, kind)
			if index >= 0 {
				s.track(index, itemID, kind, done, false)
			}
			return
		}
		s.sawDone = s.sawDone || done
		raw := parsed.Raw
		var canonical replayWireItem
		if done || kind == "function_call" {
			if json.Unmarshal([]byte(raw), &canonical) != nil || !validLiveResponsesItem(parsed, canonical, done) {
				s.invalid = true
				return
			}
		}
		if kind == "function_call" {
			s.sawCall = true
			if !s.resolveNamespace(&canonical) {
				s.invalid = true
				return
			}
			identity, ok := s.callAliases.bind(index, canonical.ID, canonical.CallID, canonical.Name, canonical.Namespace)
			if !ok {
				s.invalid = true
				return
			}
			s.currentCall = identity
			if index < 0 && identity != nil {
				if key := identity.keys[responsesOutputIndex]; key != (responsesCallAlias{}) {
					index = key.index
				}
			}
			call := canonical.call()
			s.progressName = call.Name
			if done {
				s.recordCall(&s.provisionalCalls, call, canonical.Status)
			} else if call.ID != "" && call.Name != "" {
				s.recordCall(&s.announcedCalls, call, "")
			}
		}
		s.trackItemID(index, itemID, kind)
		if !strict {
			if index >= 0 {
				s.track(index, itemID, kind, done, false)
			}
			if done && !s.invalid {
				item, err := json.Marshal(canonical)
				if err != nil || len(item) > maxResponsesCanonicalBytes-s.canonicalDoneBytes {
					s.invalidFallback = true
					return
				}
				s.canonicalDoneBytes += len(item)
				s.legacyCalls = append(s.legacyCalls, item)
				s.legacyIndexes = append(s.legacyIndexes, index)
			}
			return
		}
		deferred := kind == "function_call" && index < 0
		if !deferred {
			s.track(index, itemID, kind, done, true)
		}
		if !done || s.invalid {
			return
		}
		var item json.RawMessage
		if s.fallbackOverBudget || len(raw) > maxResponsesReplayBytes-s.doneBytes {
			s.fallbackOverBudget = true
			// Never seal the slim form: provider-only fields are omitted.
			if s.invalidFallback {
				return
			}
			encoded, err := json.Marshal(canonical)
			if err != nil {
				s.invalid = true
				return
			}
			if len(encoded) > maxResponsesCanonicalBytes-s.canonicalDoneBytes {
				s.invalidFallback = true
				return
			}
			s.canonicalDoneBytes += len(encoded)
			item = encoded
		} else {
			if s.invalidFallback {
				return
			}
			s.doneBytes += len(raw)
			item = json.RawMessage(raw)
		}
		if deferred {
			if s.deferredDone == nil {
				s.deferredDone = make(map[[32]byte]json.RawMessage)
			}
			s.deferredDone[replayFieldDigest(canonical.CallID)] = item
			return
		}
		if s.done == nil {
			s.done = make(map[int64]json.RawMessage)
		}
		s.done[index] = item
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		s.sawCall = true
		s.observeArguments(ev)
	}
}

func (s *responsesReplayStream) trackDelta(raw gjson.Result, event, kind string, strict bool) {
	fields, ok := responsesWireFields(raw, "type", "output_index", "item_id")
	index, indexOK := responsesWireIndex(fields["output_index"])
	if !ok || fields["type"].Str != event || !indexOK || !responsesWireType(fields["item_id"], gjson.String, true) {
		s.invalid = true
		return
	}
	id := fields["item_id"].Str
	s.trackItemID(index, id, kind)
	if index >= 0 {
		s.track(index, id, kind, false, strict)
	}
}

func (s *responsesReplayStream) matchesItemID(index int64, id, kind string) bool {
	prior, seen := s.itemIDs[replayFieldDigest(id)]
	return !seen || prior.kind == replayFieldDigest(kind) && (index < 0 || prior.index < 0 || prior.index == index)
}

func (s *responsesReplayStream) trackItemID(index int64, id, kind string) {
	if id == "" {
		return
	}
	key := replayFieldDigest(id)
	prior, seen := s.itemIDs[key]
	if !s.matchesItemID(index, id, kind) || !seen && len(s.itemIDs) >= maxResponsesObservedItems {
		s.invalid = true
		return
	}
	if s.itemIDs == nil {
		s.itemIDs = make(map[[32]byte]observedResponsesItem)
	}
	if !seen || prior.index < 0 {
		s.itemIDs[key] = observedResponsesItem{index, replayFieldDigest(kind)}
	}
}

func (s *responsesReplayStream) recordCall(calls *map[[32]byte]replayObservedCall, call ToolCall, status string) {
	id := replayFieldDigest(call.ID)
	if _, exists := (*calls)[id]; exists || call.ID == "" || len(*calls) >= maxResponsesObservedItems {
		s.invalid = true
		return
	}
	if *calls == nil {
		*calls = make(map[[32]byte]replayObservedCall)
	}
	(*calls)[id] = replayObservedCall{replayFieldDigest(call.Name), replayFieldDigest(call.InputJSON), status}
}

func (s *responsesReplayStream) track(index int64, id, kind string, done, strict bool) {
	if index < 0 {
		s.invalidFallback = true
		return
	}
	if s.identities == nil {
		s.identities = make(map[int64]replayItemIdentity)
	}
	prior, seen := s.identities[index]
	if !seen && len(s.identities) >= maxResponsesObservedItems {
		s.invalid = true
		return
	}
	// Legacy streams may omit non-call items from terminal output. A supplied
	// index still reserves that slot if another observed or terminal item uses it.
	required := strict || kind == "function_call"
	item := replayItemIdentity{replayFieldDigest(id), replayFieldDigest(kind), done && required, required}
	var zero [32]byte
	if prior.done && item.done || prior.id != zero && item.id != zero && prior.id != item.id || prior.kind != zero && item.kind != zero && prior.kind != item.kind {
		s.invalid = true
		return
	}
	if item.id == zero {
		item.id = prior.id
	}
	if item.kind == zero {
		item.kind = prior.kind
	}
	item.done = item.done || prior.done
	s.identities[index] = item
}

func (s *responsesReplayStream) items() ([]json.RawMessage, bool) {
	if !s.finished || s.invalid {
		return nil, false
	}
	if s.output != "" {
		var items []json.RawMessage
		if err := json.Unmarshal([]byte(s.output), &items); err != nil || items == nil {
			return nil, false
		}
		return items, s.matchesIndexedItems(items)
	}
	if s.invalidFallback {
		return nil, false
	}
	if len(s.legacyCalls) > 0 {
		return s.legacyCalls, true
	}
	items := make([]json.RawMessage, len(s.done)+len(s.deferredDone))
	for i, item := range s.done {
		if i >= int64(len(items)) {
			return nil, false
		}
		items[i] = item
	}
	var unresolved json.RawMessage
	for callID, item := range s.deferredDone {
		identity := s.callAliases[responsesCallAlias{kind: responsesCallID + 1, id: callID}]
		key := identity.keys[responsesOutputIndex]
		if key == (responsesCallAlias{}) {
			if unresolved != nil {
				return nil, false // Cannot order multiple unindexed done items.
			}
			unresolved = item
			continue
		}
		if key.index >= int64(len(items)) || items[key.index] != nil {
			return nil, false
		}
		items[key.index] = item
	}
	for i, item := range items {
		if item == nil {
			if unresolved == nil {
				return nil, false
			}
			items[i], unresolved = unresolved, nil
		}
	}
	return items, s.matchesIndexedItems(items)
}

func (s *responsesReplayStream) matchesIndexedItems(items []json.RawMessage) bool {
	for i, observed := range s.identities {
		if i >= int64(len(items)) {
			if observed.required {
				return false
			}
			continue
		}
		var terminal struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		var zero [32]byte
		if json.Unmarshal(items[i], &terminal) != nil ||
			terminal.ID != "" && observed.id != zero && replayFieldDigest(terminal.ID) != observed.id || observed.kind != zero && replayFieldDigest(terminal.Type) != observed.kind {
			return false
		}
	}
	return true
}

func (s *responsesReplayStream) reconcile(text, reasoning, stop string) (projectedResponsesOutput, []json.RawMessage, bool) {
	if s.output == "" && stop != "" && len(s.done) == 0 && len(s.announcedCalls) == 0 && len(s.provisionalCalls) == 0 && !s.invalid && !s.sawCall && !s.sawDone {
		return projectedResponsesOutput{text: text, reasoning: reasoning}, nil, true
	}
	items, ok := s.items()
	if !ok {
		return projectedResponsesOutput{}, nil, false
	}
	var indexes []int64
	if s.output == "" {
		indexes = s.legacyIndexes
	}
	output, ok := parseObservedOutput(items, stop, true, s, indexes)
	if !ok || !strings.HasPrefix(output.text, text) || !strings.HasPrefix(output.reasoning, reasoning) {
		return projectedResponsesOutput{}, nil, false
	}
	if s.output == "" && s.fallbackOverBudget {
		output.replayable = false
	}
	var matched, announced int
	for _, call := range output.calls {
		id := replayFieldDigest(call.ID)
		name := replayFieldDigest(call.Name)
		if done, ok := s.provisionalCalls[id]; ok {
			if done.status != "" && done.status != "completed" || done.name != name || done.arguments != replayFieldDigest(call.InputJSON) {
				return projectedResponsesOutput{}, nil, false
			}
			matched++
		}
		if added, ok := s.announcedCalls[id]; ok {
			if added.name != name {
				return projectedResponsesOutput{}, nil, false
			}
			announced++
		}
	}
	if output.cut != nil {
		id := replayFieldDigest(output.cut.ID)
		name := replayFieldDigest(output.cut.Name)
		if done, ok := s.provisionalCalls[id]; ok {
			if done.status != "incomplete" && done.status != "in_progress" || done.name != name || done.arguments != replayFieldDigest(output.cut.InputJSON) {
				return projectedResponsesOutput{}, nil, false
			}
			matched++
		}
		if added, ok := s.announcedCalls[id]; ok {
			if added.name != name {
				return projectedResponsesOutput{}, nil, false
			}
			announced++
		}
	}
	if matched != len(s.provisionalCalls) || announced != len(s.announcedCalls) {
		return projectedResponsesOutput{}, nil, false
	}
	if stop == "content_filter" {
		output.calls = nil
		return output, nil, true
	}
	return output, items, true
}
