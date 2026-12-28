package llm

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

// Check only fields the Responses consumer interprets. SDK and standard-library
// decoders can disagree on duplicate keys, escaped keys and case aliases.
func responsesWireFields(object gjson.Result, fields ...string) (map[string]gjson.Result, bool) {
	if !object.IsObject() {
		return nil, false
	}
	values := make(map[string]gjson.Result, len(fields))
	valid := true
	object.ForEach(func(key, value gjson.Result) bool {
		for _, field := range fields {
			if strings.EqualFold(key.Str, field) {
				_, duplicate := values[field]
				valid = !duplicate && key.Str == field
				values[field] = value
				break
			}
		}
		return valid
	})
	return values, valid
}

func responsesWireType(value gjson.Result, want gjson.Type, optional bool) bool {
	return value.Type == want || optional && value.Type == gjson.Null
}

func responsesTerminalFields(object gjson.Result, status string) (map[string]gjson.Result, bool) {
	fields, ok := responsesWireFields(object, "status", "output", "incomplete_details", "input_transformations", "error")
	if value := fields["status"]; !ok || value.Exists() && (value.Type != gjson.String || value.Str != status) {
		return nil, false
	}
	if output := fields["output"]; output.Exists() && !output.IsArray() {
		return nil, false
	}
	if transformations := fields["input_transformations"]; transformations.Type != gjson.Null && !transformations.IsArray() {
		return nil, false
	}
	if details := fields["incomplete_details"]; details.Type != gjson.Null {
		reason, ok := responsesWireFields(details, "reason")
		if status != "incomplete" || !ok || !responsesWireType(reason["reason"], gjson.String, true) {
			return nil, false
		}
	}
	if detail := fields["error"]; detail.Type != gjson.Null {
		values, ok := responsesWireFields(detail, "code", "message")
		if status != "failed" || !ok || !responsesWireType(values["code"], gjson.String, true) || !responsesWireType(values["message"], gjson.String, true) {
			return nil, false
		}
	}
	return fields, true
}

func responsesWireIndex(value gjson.Result) (int64, bool) {
	if value.Type == gjson.Null {
		return -1, true
	}
	if value.Type != gjson.Number {
		return -1, false
	}
	index, err := strconv.ParseInt(value.Raw, 10, 64)
	return index, err == nil && index >= 0
}

func validLiveResponsesItem(raw gjson.Result, item replayWireItem, done bool) bool {
	if !unambiguousResponsesObject(raw, item.Type) || !validResponsesTextParts(raw, item.Type) {
		return false
	}
	if item.Type != "function_call" {
		return true
	}
	fields, ok := responsesWireFields(raw, "id", "call_id", "namespace", "name", "arguments", "status")
	if !ok || !responsesWireType(fields["id"], gjson.String, true) ||
		!responsesWireType(fields["namespace"], gjson.String, true) ||
		!responsesWireType(fields["call_id"], gjson.String, !done) || !responsesWireType(fields["name"], gjson.String, !done) ||
		!responsesWireType(fields["arguments"], gjson.String, !done) || !responsesWireType(fields["status"], gjson.String, !fields["status"].Exists()) {
		return false
	}
	return !done || strings.TrimSpace(item.CallID) != "" && strings.TrimSpace(item.Name) != "" &&
		(item.complete() && json.Valid([]byte(item.Arguments)) || item.unfinished())
}

func validProjectedResponsesItem(raw json.RawMessage, item replayWireItem, live bool) bool {
	if live {
		return validLiveResponsesItem(gjson.ParseBytes(raw), item, true)
	}
	// Saved envelopes retain their historical read validation.
	return unambiguousResponsesItem(raw, item.Type)
}
