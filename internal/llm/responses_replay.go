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
	responsesReplayVersion  = 2
	maxResponsesReplayItems = 256
	maxResponsesReplayBytes = 2 << 20
	// Reconciliation has a separate ceiling from the private replay record.
	maxResponsesObservedItems  = 4096
	maxResponsesCanonicalBytes = 16 * maxResponsesReplayBytes
	// Each input byte expands to at most six bytes when JSON-escaped. The
	// three fingerprints are capped separately; the rest is record framing
	// and the shallow indentation added by FileStore.
	maxResponsesFingerprintBytes = sha256.Size * 2
	maxResponsesStoredBytes      = 6*(maxResponsesReplayBytes+3*maxResponsesFingerprintBytes) + 1024
)

// ResponsesReplay is scoped, private provider history. It replaces a canonical
// assistant row only if both that row and its projected request prefix match.
type ResponsesReplay struct {
	scope, prefix, row string
	items              string
	parts              []string // immutable slices of the compact array, never a second copy
}

type responsesReplayRecord struct {
	Version int    `json:"version"`
	Scope   string `json:"scope"`
	Prefix  string `json:"prefix"`
	Row     string `json:"row"`
	// Keep this an escaped JSON string so indenting the enclosing document
	// doesn't expand provider-controlled nesting in the item array.
	Items string `json:"items"`
}

func (r ResponsesReplay) MarshalJSON() ([]byte, error) {
	if !r.fitsRecord() {
		return []byte("null"), nil
	}
	return json.Marshal(responsesReplayRecord{responsesReplayVersion, r.scope, r.prefix, r.row, r.items})
}

func (r *ResponsesReplay) UnmarshalJSON(data []byte) error {
	*r = ResponsesReplay{}
	// Invalid or obsolete private metadata should not make history unreadable.
	if len(data) > maxResponsesStoredBytes {
		return nil
	}
	var record responsesReplayRecord
	if err := json.Unmarshal(data, &record); err != nil || record.Version != responsesReplayVersion {
		return nil
	}
	loaded := ResponsesReplay{scope: record.Scope, prefix: record.Prefix, row: record.Row, items: record.Items}
	if !loaded.fitsRecord() || loaded.items[0] != '[' || !json.Valid([]byte(loaded.items)) || !loaded.split() {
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

func (r *ResponsesReplay) split() bool {
	gjson.Parse(r.items).ForEach(func(_, item gjson.Result) bool {
		r.parts = append(r.parts, item.Raw)
		return len(r.parts) <= maxResponsesReplayItems
	})
	return len(r.parts) > 0 && len(r.parts) <= maxResponsesReplayItems
}

func (r ResponsesReplay) fitsRecord() bool {
	return r.scope != "" && len(r.scope) <= maxResponsesFingerprintBytes && r.prefix != "" && len(r.prefix) <= maxResponsesFingerprintBytes &&
		r.row != "" && len(r.row) <= maxResponsesFingerprintBytes && r.items != "" && len(r.items) <= maxResponsesReplayBytes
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
	leadingDeveloper, dynamicInstructions, losslessReplay bool
	validateTerminal                                      bool
	scope                                                 string
	configure                                             func(*responses.ResponseNewParams)
}

type responsesReplayRequest struct {
	enabled          bool
	validateTerminal bool
	opaqueInput      bool
	scope, prefix    string
	terminal         func(string)
}

type responsesProtocolError struct{ label string }

func (e *responsesProtocolError) Error() string {
	return e.label + " stream: inconsistent terminal output"
}

// IsResponsesProtocolError identifies a refused terminal response. The partial
// text returned alongside it can be kept, but the response is not executable.
func IsResponsesProtocolError(err error) bool {
	var protocol *responsesProtocolError
	return errors.As(err, &protocol)
}

func (r responsesReplayRequest) active() bool {
	return r.enabled && r.scope != "" && len(r.scope) <= maxResponsesFingerprintBytes && r.prefix != ""
}

func (r responsesReplayRequest) seal(rawItems []json.RawMessage, resp *Response) *ResponsesReplay {
	if !r.active() || resp == nil || resp.CutToolCall != nil || len(resp.GeneratedImages) != 0 || !replayItemsMatch(rawItems, resp) {
		return nil
	}
	items, err := json.Marshal(rawItems)
	if err != nil || len(items) > maxResponsesReplayBytes {
		return nil
	}
	replay := &ResponsesReplay{scope: r.scope, prefix: r.prefix, row: responsesReplayRow(resp.Content, resp.Reasoning, resp.ToolCalls), items: string(items)}
	if !replay.split() {
		return nil
	}
	return replay
}

// projectedResponsesPrefix hashes options once and then each input item once.
// A newline separates JSON values: Marshal never emits a literal newline in a
// string. Hashing each item uses the SDK's own representation, including its
// raw JSON overrides and any otherwise unmodeled item fields.
type projectedResponsesPrefix struct{ h hash.Hash }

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

func (p *projectedResponsesPrefix) add(value any) {
	if p.h == nil {
		return
	}
	wire, err := json.Marshal(value)
	if err != nil {
		p.h = nil
		return
	}
	p.addWire(wire)
}

func (p *projectedResponsesPrefix) addWire(wire []byte) {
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
	Role      string `json:"role"`
	Status    string `json:"status"`
	CallID    string `json:"call_id"`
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
	seen := make(map[string]bool)
	valid := true
	gjson.ParseBytes(data).ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		switch strings.ToUpper(name) {
		case "TYPE", "ROLE", "ID", "CALL_ID", "NAME", "ARGUMENTS", "STATUS", "CONTENT", "SUMMARY":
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

func (i replayWireItem) call() ToolCall {
	return ToolCall{ID: i.CallID, Name: i.Name, InputJSON: i.Arguments}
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
	return parseObservedOutput(raw, stop, nil, nil)
}

func parseObservedOutput(raw []json.RawMessage, stop string, arguments map[argumentKey]*argumentStream, indexes []int64) (projectedResponsesOutput, bool) {
	var text, summary strings.Builder
	var output projectedResponsesOutput
	output.replayable = stop == "" && len(raw) != 0
	ids := make(map[string]bool)
	callIDs := make(map[string]bool)
	for index, data := range raw {
		var item replayWireItem
		if json.Unmarshal(data, &item) != nil || item.Type == "" || item.ID != "" && ids[item.ID] || !unambiguousResponsesItem(data, item.Type) {
			return projectedResponsesOutput{}, false
		}
		if item.ID != "" {
			ids[item.ID] = true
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
			if id == "" || strings.TrimSpace(item.Name) == "" || callIDs[id] || output.cut != nil {
				return projectedResponsesOutput{}, false
			}
			callIDs[id] = true
			position := int64(index)
			if indexes != nil {
				position = indexes[index]
			}
			if len(arguments) != 0 && !matchArguments(arguments, position, item) {
				return projectedResponsesOutput{}, false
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
	if len(arguments) != 0 {
		return projectedResponsesOutput{}, false
	}
	output.text, output.reasoning = text.String(), summary.String()
	if stop == "content_filter" {
		output.calls = nil
	}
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
	finished, invalid, invalidFallback, fallbackOverBudget bool
	sawCall, sawDone                                       bool
	output                                                 string
	done                                                   map[int64]json.RawMessage
	identities                                             map[int64]replayItemIdentity
	provisionalCalls                                       map[[32]byte]replayObservedCall
	announcedCalls                                         map[[32]byte]replayObservedCall
	arguments                                              map[argumentKey]*argumentStream
	legacyCalls                                            []json.RawMessage
	legacyIndexes                                          []int64
	doneBytes                                              int
	canonicalDoneBytes                                     int
}

type replayItemIdentity struct {
	id   [32]byte
	kind [32]byte
	done bool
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

// Keep a fixed-size digest per call, even when arguments arrive in many chunks.
// Some gateways omit output_index or item_id. Match whichever they supplied.
type argumentKey struct {
	id    [32]byte
	index int64
}

type argumentStream struct {
	delta hash.Hash
	done  bool
}

func (s *responsesReplayStream) observeArguments(ev responses.ResponseStreamEventUnion) {
	key := argumentKey{id: replayFieldDigest(ev.ItemID), index: -1}
	if ev.ItemID == "" {
		if !ev.JSON.OutputIndex.Valid() {
			s.invalid = true
			return
		}
		key.index = ev.OutputIndex
	}
	a := s.arguments[key]
	if a == nil {
		if len(s.arguments) >= maxResponsesObservedItems {
			s.invalid = true
			return
		}
		if s.arguments == nil {
			s.arguments = make(map[argumentKey]*argumentStream)
		}
		a = &argumentStream{}
		s.arguments[key] = a
	}
	if a.done {
		s.invalid = true
		return
	}
	if ev.Type == "response.function_call_arguments.delta" {
		if a.delta == nil {
			a.delta = sha256.New()
		}
		_, _ = io.WriteString(a.delta, ev.Delta.OfString)
		return
	}
	a.done = true
	if !ev.JSON.Arguments.Valid() {
		s.invalid = true
	} else if a.delta == nil {
		a.delta = sha256.New()
		_, _ = io.WriteString(a.delta, ev.Arguments)
	} else if [32]byte(a.delta.Sum(nil)) != sha256.Sum256([]byte(ev.Arguments)) {
		s.invalid = true
	}
}

func matchArguments(streams map[argumentKey]*argumentStream, index int64, item replayWireItem) bool {
	for _, key := range []argumentKey{{index: index}, {id: replayFieldDigest(item.ID), index: -1}} {
		if a := streams[key]; a != nil {
			if [32]byte(a.delta.Sum(nil)) != sha256.Sum256([]byte(item.Arguments)) {
				return false
			}
			delete(streams, key)
		}
	}
	return true
}

func (s *responsesReplayStream) observe(ev responses.ResponseStreamEventUnion, strict bool) {
	if s.finished || s.invalid {
		s.invalid = true
		return
	}
	switch ev.Type {
	case "response.completed", "response.incomplete":
		s.finished = true
		status := strings.TrimPrefix(ev.Type, "response.")
		s.invalid = s.invalid || ev.JSON.Response.Raw() != "" && !ev.JSON.Response.Valid() ||
			ev.Response.JSON.Status.Raw() != "" && string(ev.Response.Status) != status
		s.output = ev.Response.JSON.Output.Raw()
	case "response.output_item.added", "response.output_item.done":
		if !strict && ev.Item.Type != "function_call" {
			return
		}
		done := ev.Type == "response.output_item.done"
		s.sawDone = s.sawDone || done
		if ev.Item.Type == "function_call" {
			s.sawCall = true
			call := ToolCall{ID: ev.Item.CallID, Name: ev.Item.Name, InputJSON: ev.Item.Arguments}
			if ev.Type == "response.output_item.done" {
				status := ev.Item.Status
				switch status {
				case "", "completed", "incomplete", "in_progress":
				default:
					s.invalid = true
					return
				}
				s.recordCall(&s.provisionalCalls, call, status)
			} else if call.ID != "" && call.Name != "" {
				s.recordCall(&s.announcedCalls, call, "")
			}
		}
		if !strict {
			if ev.JSON.OutputIndex.Valid() {
				s.track(ev, ev.Item.ID, ev.Item.Type, done)
			}
			if done && !s.invalid {
				raw := ev.Item.RawJSON()
				if len(raw) > maxResponsesCanonicalBytes-s.doneBytes {
					s.invalid = true
					return
				}
				s.doneBytes += len(raw)
				s.legacyCalls = append(s.legacyCalls, json.RawMessage(raw))
				index := int64(-1)
				if ev.JSON.OutputIndex.Valid() {
					index = ev.OutputIndex
				}
				s.legacyIndexes = append(s.legacyIndexes, index)
			}
			return
		}
		if !s.track(ev, ev.Item.ID, ev.Item.Type, done) || !done || s.invalidFallback {
			return
		}
		raw := ev.Item.RawJSON()
		if raw == "" {
			s.invalidFallback = true
			return
		}
		var item json.RawMessage
		if s.fallbackOverBudget || len(raw) > maxResponsesReplayBytes-s.doneBytes {
			s.fallbackOverBudget = true
			// Drop provider-only metadata, but retain the canonical fields
			// needed to validate a done-only terminal. Never seal this form.
			var canonical replayWireItem
			if json.Unmarshal([]byte(raw), &canonical) != nil {
				s.invalidFallback = true
				return
			}
			encoded, err := json.Marshal(canonical)
			if err != nil || len(encoded) > maxResponsesCanonicalBytes-s.canonicalDoneBytes {
				s.invalidFallback = true
				return
			}
			s.canonicalDoneBytes += len(encoded)
			item = encoded
		} else {
			s.doneBytes += len(raw)
			item = json.RawMessage(raw)
		}
		if s.done == nil {
			s.done = make(map[int64]json.RawMessage)
		}
		s.done[ev.OutputIndex] = item
	case "response.output_text.delta", "response.output_text.done", "response.output_text.annotation.added", "response.refusal.delta", "response.refusal.done":
		if strict {
			s.trackDelta(ev, "message")
		}
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		s.sawCall = true
		s.trackDelta(ev, "function_call")
		s.observeArguments(ev)
	case "response.reasoning_summary_part.added", "response.reasoning_summary_part.done", "response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_summary.delta", "response.reasoning_summary.done":
		if strict {
			s.trackDelta(ev, "reasoning")
		}
	}
}

func (s *responsesReplayStream) trackDelta(ev responses.ResponseStreamEventUnion, kind string) {
	// An omitted delta index supplies no identity evidence. The terminal
	// still has to reconcile its canonical fields with what reached the user.
	if ev.JSON.OutputIndex.Raw() != "" {
		s.track(ev, ev.ItemID, kind, false)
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

func (s *responsesReplayStream) track(ev responses.ResponseStreamEventUnion, id, kind string, done bool) bool {
	if !ev.JSON.OutputIndex.Valid() {
		s.invalidFallback = true
		return false
	}
	if ev.OutputIndex < 0 {
		s.invalid = true
		return false
	}
	if s.identities == nil {
		s.identities = make(map[int64]replayItemIdentity)
	}
	prior, seen := s.identities[ev.OutputIndex]
	if !seen && len(s.identities) >= maxResponsesObservedItems {
		s.invalid = true
		return false
	}
	item := replayItemIdentity{replayFieldDigest(id), replayFieldDigest(kind), done}
	var zero [32]byte
	if prior.done && item.done || prior.id != zero && item.id != zero && prior.id != item.id || prior.kind != zero && item.kind != zero && prior.kind != item.kind {
		s.invalid = true
		return false
	}
	if item.id == zero {
		item.id = prior.id
	}
	if item.kind == zero {
		item.kind = prior.kind
	}
	item.done = item.done || prior.done
	s.identities[ev.OutputIndex] = item
	return true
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
		for i, observed := range s.identities {
			var terminal struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			}
			var zero [32]byte
			if i >= int64(len(items)) || json.Unmarshal(items[i], &terminal) != nil ||
				observed.id != zero && replayFieldDigest(terminal.ID) != observed.id || observed.kind != zero && replayFieldDigest(terminal.Type) != observed.kind {
				return nil, false
			}
		}
		return items, true
	}
	if len(s.legacyCalls) > 0 {
		return s.legacyCalls, true
	}
	if s.invalidFallback || len(s.done) != len(s.identities) {
		return nil, false
	}
	items := make([]json.RawMessage, len(s.done))
	for i := range items {
		items[i] = s.done[int64(i)]
		if items[i] == nil {
			return nil, false
		}
	}
	return items, true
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
	output, ok := parseObservedOutput(items, stop, s.arguments, indexes)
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
	if stop == "content_filter" {
		return output, nil, true
	}
	return output, items, matched == len(s.provisionalCalls) && announced == len(s.announcedCalls)
}
