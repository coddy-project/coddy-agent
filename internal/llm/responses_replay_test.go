package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"
)

const (
	replayTextItem  = `{"type":"message","id":"msg_1","role":"assistant","status":"completed","phase":"commentary","content":[{"type":"output_text","text":"Checking","annotations":[],"custom_part":1}]}`
	replayThinkItem = `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"fixture-opaque","custom_reasoning":"<>&"}`
	replayCallItem  = `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"look","arguments":"{}","status":"completed","custom_call":true}`
	replayTextDelta = `{"type":"response.output_text.delta","output_index":0,"item_id":"msg_1","delta":"Checking"}`
)

func replayFixtureStream(t *testing.T, request responsesReplayRequest, events ...string) (*Response, error) {
	t.Helper()
	return replayFixtureChunks(t, request, nil, events...)
}

func replayFixtureChunks(t *testing.T, request responsesReplayRequest, onChunk func(StreamChunk), events ...string) (*Response, error) {
	t.Helper()
	var sse strings.Builder
	for _, ev := range events {
		fmt.Fprintf(&sse, "data: %s\n\n", ev)
	}
	stream := ssestream.NewStream[responses.ResponseStreamEventUnion](ssestream.NewDecoder(&http.Response{
		Body: io.NopCloser(strings.NewReader(sse.String())),
	}), nil)
	t.Cleanup(func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
		}
	})
	return consumeResponsesStream(t.Context(), stream, onChunk, "fixture", func([]json.RawMessage) string { return "legacy-carrier" }, request)
}

func replayDone(index int, item string) string {
	return fmt.Sprintf(`{"type":"response.output_item.done","output_index":%d,"item":%s}`, index, item)
}

func replayCompleted(output string) string {
	return `{"type":"response.completed","response":{"status":"completed"` + output + `}}`
}

func replayWireBody(t *testing.T, params responses.ResponseNewParams) string {
	t.Helper()
	body, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func replayRoundTrip(t *testing.T, row Message) Message {
	t.Helper()
	public, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), `"responses_replay"`) || strings.Contains(string(public), "fixture-opaque") {
		t.Fatalf("generic Message JSON exposed private provider output: %s", public)
	}
	type storedRow struct {
		Message
		Replay *ResponsesReplay `json:"responses_replay,omitempty"`
	}
	stored, err := json.Marshal(storedRow{Message: row, Replay: row.ResponsesReplay})
	if err != nil {
		t.Fatal(err)
	}
	var loaded storedRow
	if err := json.Unmarshal(stored, &loaded); err != nil {
		t.Fatal(err)
	}
	loaded.ResponsesReplay = loaded.Replay
	return loaded.Message
}

func TestPromptCacheResponsesReplay(t *testing.T) {
	opts := responsesWireOptions{losslessReplay: true, dynamicInstructions: true, scope: "scope A"}
	messages := []Message{{Role: RoleSystem, Content: "standing"}, {Role: RoleUser, Content: "question"}}
	runtime := Message{Role: RoleUser, Content: "legacy runtime", Ephemeral: true, Runtime: &RuntimeContext{Instructions: "dynamic 1"}}
	params, request := buildResponsesRequest("fixture", "low", nil, append(append([]Message(nil), messages...), runtime), nil, opts)
	body := replayWireBody(t, params)
	if !strings.Contains(body, `"instructions":"dynamic 1"`) || !strings.Contains(body, `"role":"developer"`) || strings.Contains(body, "legacy runtime") {
		t.Fatalf("initial request did not project trust lanes: %s", body)
	}

	resp, err := replayFixtureStream(t, request, replayTextDelta, replayDone(2, replayCallItem), replayCompleted(`,"output":[`+replayTextItem+`,`+replayThinkItem+`,`+replayCallItem+`]`))
	if err != nil || resp.ResponsesReplay == nil || resp.ReasoningSignature != "" {
		t.Fatalf("completed stream did not capture replay: %+v, %v", resp, err)
	}
	row := Message{Role: RoleAssistant, Content: resp.Content, Reasoning: resp.Reasoning, ToolCalls: resp.ToolCalls, ResponsesReplay: resp.ResponsesReplay}
	_, livePrefix := buildResponsesRequest("fixture", "low", nil, append(append([]Message(nil), messages...), row), nil, opts)
	row = replayRoundTrip(t, row)
	_, loadedPrefix := buildResponsesRequest("fixture", "low", nil, append(append([]Message(nil), messages...), row), nil, opts)
	if livePrefix.prefix == "" || livePrefix.prefix != loadedPrefix.prefix {
		t.Fatal("reloaded raw items changed the wire prefix digest")
	}

	for _, tc := range []struct {
		name   string
		edit   func([]Message, *responsesWireOptions)
		replay bool
	}{
		{name: "volatile instructions only", replay: true},
		{name: "text edited", edit: func(m []Message, _ *responsesWireOptions) { m[2].Content += "!" }},
		{name: "reasoning edited", edit: func(m []Message, _ *responsesWireOptions) { m[2].Reasoning += "!" }},
		{name: "tool arguments edited", edit: func(m []Message, _ *responsesWireOptions) { m[2].ToolCalls[0].InputJSON = `{"a":1}` }},
		{name: "retagged as ephemeral", edit: func(m []Message, _ *responsesWireOptions) { m[2].Ephemeral = true }},
		{name: "past user edited", edit: func(m []Message, _ *responsesWireOptions) { m[1].Content += "!" }},
		{name: "developer edited", edit: func(m []Message, _ *responsesWireOptions) { m[0].Content += "!" }},
		{name: "route or account or session changed", edit: func(_ []Message, o *responsesWireOptions) { o.scope = "scope B" }},
		{name: "empty scope", edit: func(_ []Message, o *responsesWireOptions) { o.scope = "" }},
		{name: "options changed", edit: func(_ []Message, o *responsesWireOptions) {
			o.configure = func(p *responses.ResponseNewParams) { p.SetExtraFields(map[string]any{"service_tier": "fast"}) }
		}},
		{name: "tools changed", edit: func(_ []Message, o *responsesWireOptions) {
			o.configure = func(p *responses.ResponseNewParams) {
				p.Tools = []responses.ToolUnionParam{responses.ToolParamOfFunction("look", map[string]any{"type": "object"}, false)}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			laterOpts := opts
			later := append(append([]Message(nil), messages...), row, Message{Role: RoleTool, ToolCallID: "call_1", Content: "result"}, Message{
				Role: RoleUser, Ephemeral: true, Content: "legacy 2", Runtime: &RuntimeContext{Instructions: "dynamic 2", UserData: "runtime data"},
			})
			later[2].ToolCalls = append([]ToolCall(nil), row.ToolCalls...)
			if tc.edit != nil {
				tc.edit(later, &laterOpts)
			}
			params, _ := buildResponsesRequest("fixture", "low", nil, later, nil, laterOpts)
			body := replayWireBody(t, params)
			if !strings.Contains(body, `"instructions":"dynamic 2"`) || !strings.Contains(body, `"text":"runtime data"`) || strings.Contains(body, "legacy 2") {
				t.Fatalf("later request did not project trust lanes: %s", body)
			}
			gotRaw := strings.Contains(body, `"encrypted_content":"fixture-opaque"`)
			if gotRaw != tc.replay || strings.Count(body, `"type":"function_call"`) != 1 || strings.Count(body, `"text":"Checking`) != 1 {
				t.Fatalf("unexpected replay/canonical row: %s", body)
			}
			if tc.replay && (!strings.Contains(body, `"phase":"commentary"`) || !strings.Contains(body, `"custom_part":1`) || !strings.Contains(body, `"custom_call":true`) || strings.Index(body, `"phase"`) > strings.Index(body, `"encrypted_content"`) || strings.Index(body, `"encrypted_content"`) > strings.Index(body, `"custom_call"`)) {
				t.Fatalf("did not preserve complete output items in order: %s", body)
			}
		})
	}
}

func TestPromptCacheResponsesReplayRequiresEarlierReplay(t *testing.T) {
	opts := responsesWireOptions{losslessReplay: true, scope: "scope"}
	user := Message{Role: RoleUser, Content: "question"}
	_, first := buildResponsesRequest("fixture", "", nil, []Message{user}, nil, opts)
	resp, err := replayFixtureStream(t, first, replayTextDelta, replayCompleted(`,"output":[`+replayTextItem+`]`))
	if err != nil || resp.ResponsesReplay == nil {
		t.Fatalf("first response not captured: %+v, %v", resp, err)
	}
	firstRow := Message{Role: RoleAssistant, Content: resp.Content, ResponsesReplay: resp.ResponsesReplay}
	history := []Message{user, firstRow, {Role: RoleUser, Content: "next question"}}
	_, second := buildResponsesRequest("fixture", "", nil, history, nil, opts)
	resp, err = replayFixtureStream(t, second, replayTextDelta, replayCompleted(`,"output":[`+replayTextItem+`]`))
	if err != nil || resp.ResponsesReplay == nil {
		t.Fatalf("second response not captured: %+v, %v", resp, err)
	}
	history = append(history, Message{Role: RoleAssistant, Content: resp.Content, ResponsesReplay: resp.ResponsesReplay})
	params, _ := buildResponsesRequest("fixture", "", nil, history, nil, opts)
	if body := replayWireBody(t, params); strings.Count(body, `"phase":"commentary"`) != 2 {
		t.Fatalf("could not replay unchanged history: %s", body)
	}
	history[1].ResponsesReplay = nil
	params, _ = buildResponsesRequest("fixture", "", nil, history, nil, opts)
	if body := replayWireBody(t, params); strings.Contains(body, `"phase"`) || strings.Count(body, `"text":"Checking"`) != 2 {
		t.Fatalf("replayed an envelope against a different earlier wire prefix: %s", body)
	}
}

func TestPromptCacheResponsesReplayKeepsWireWhitespaceAfterPersistence(t *testing.T) {
	opts := responsesWireOptions{losslessReplay: true, scope: "scope"}
	user := Message{Role: RoleUser, Content: "question"}
	_, request := buildResponsesRequest("fixture", "", nil, []Message{user}, nil, opts)
	fresh := ` \nChecking  files\t `
	resp, err := replayFixtureStream(t, request, strings.Replace(replayTextDelta, "Checking", fresh, 1), replayCompleted(`,"output":[`+strings.Replace(replayTextItem, "Checking", fresh, 1)+`]`))
	if err != nil || resp.ResponsesReplay == nil {
		t.Fatalf("response not captured: %+v, %v", resp, err)
	}
	row := Message{Role: RoleAssistant, Content: strings.TrimSpace(resp.Content), ResponsesReplay: resp.ResponsesReplay}
	row = replayRoundTrip(t, row)
	params, _ := buildResponsesRequest("fixture", "", nil, []Message{user, row}, nil, opts)
	if body := replayWireBody(t, params); !strings.Contains(body, `"text":"`+fresh+`"`) {
		t.Fatalf("replay lost wire whitespace after the row was persisted: %s", body)
	}
	row.Content = "Checking files"
	params, _ = buildResponsesRequest("fixture", "", nil, []Message{user, row}, nil, opts)
	if body := replayWireBody(t, params); strings.Contains(body, `"phase"`) || !strings.Contains(body, `"text":"Checking files"`) {
		t.Fatalf("replayed despite an interior whitespace edit: %s", body)
	}
}

func TestPromptCacheResponsesReplayTerminal(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, []Message{{Role: RoleUser, Content: "question"}}, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
	textDone := replayDone(0, replayTextItem)
	thinkDone := replayDone(1, replayThinkItem)
	callDone := replayDone(2, replayCallItem)
	completed := replayCompleted("")
	for _, tc := range []struct {
		name   string
		events []string
		replay bool
		failed bool
	}{
		{"indexed fallback orders by index", []string{replayTextDelta, callDone, thinkDone, textDone, completed}, true, false},
		{"indexed fallback accepts an unindexed text delta", []string{strings.Replace(replayTextDelta, `"output_index":0,`, "", 1), textDone, completed}, true, false},
		{"missing index", []string{replayTextDelta, textDone, callDone, completed}, false, true},
		{"duplicate index", []string{replayTextDelta, textDone, textDone, completed}, false, true},
		{"unindexed done", []string{replayTextDelta, strings.Replace(textDone, `"output_index":0,`, "", 1), completed}, false, true},
		{"explicit null output is not absent", []string{replayTextDelta, textDone, replayCompleted(`,"output":null`)}, false, true},
		{"explicit empty output is not absent", []string{replayTextDelta, textDone, replayCompleted(`,"output":[]`)}, false, true},
		{"terminal authoritative", []string{replayTextDelta, textDone, replayCompleted(`,"output":[` + strings.Replace(replayTextItem, `"commentary"`, `"final_answer"`, 1) + `]`)}, true, false},
		{"terminal conflicts with streamed text", []string{replayTextDelta, replayCompleted(`,"output":[` + strings.Replace(replayTextItem, "Checking", "Other", 1) + `]`)}, false, true},
		{"terminal conflicts with item identity", []string{replayTextDelta, replayCompleted(`,"output":[` + strings.Replace(replayTextItem, "msg_1", "msg_2", 1) + `]`)}, false, true},
		{"terminal conflicts with streamed call", []string{replayTextDelta, replayDone(1, replayCallItem), replayCompleted(`,"output":[` + replayTextItem + `,` + strings.Replace(replayCallItem, `"look"`, `"other"`, 1) + `]`)}, false, true},
		{"incomplete item", []string{replayTextDelta, replayCompleted(`,"output":[` + strings.Replace(replayTextItem, `"completed"`, `"in_progress"`, 1) + `]`)}, false, true},
		{"untrusted role", []string{replayTextDelta, replayCompleted(`,"output":[` + strings.Replace(replayTextItem, `"assistant"`, `"developer"`, 1) + `]`)}, false, true},
		{"native output", []string{replayTextDelta, replayCompleted(`,"output":[` + replayTextItem + `,{"type":"image_generation_call","result":"opaque"}]`)}, false, false},
		{"refusal part", []string{replayTextDelta, replayCompleted(`,"output":[` + strings.Replace(replayTextItem, `"custom_part":1}`, `"custom_part":1},{"type":"refusal","refusal":"No"}`, 1) + `]`)}, false, false},
		{"truncated", []string{replayTextDelta, textDone}, false, true},
		{"incomplete", []string{replayTextDelta, textDone, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`}, false, false},
		{"incomplete prose without done items", []string{replayTextDelta, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`}, false, false},
		{"failed", []string{replayTextDelta, textDone, `{"type":"response.failed","response":{"status":"failed"}}`}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := replayFixtureStream(t, request, tc.events...)
			if (err != nil) != tc.failed || (resp != nil && resp.ResponsesReplay != nil) != tc.replay || resp != nil && resp.ReasoningSignature != "" {
				t.Fatalf("unexpected result: %+v, %v", resp, err)
			}
		})
	}
}

func TestPromptCacheResponsesReconcilesTerminalOutput(t *testing.T) {
	params, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{validateTerminal: true, scope: "scope"})
	if request.active() || strings.Contains(replayWireBody(t, params), "reasoning.encrypted_content") {
		t.Fatal("terminal validation alone enabled opaque replay")
	}
	for _, tc := range []struct {
		name   string
		events []string
		ok     bool
	}{
		{"terminal only", []string{replayCompleted(`,"output":[` + replayTextItem + `,` + replayCallItem + `]`)}, true},
		{"keeps streamed prose without emitting it twice", []string{replayTextDelta, replayDone(1, replayCallItem), replayCompleted(`,"output":[` + replayTextItem + `,` + replayCallItem + `]`)}, true},
		{"delivers unseen text suffix", []string{strings.Replace(replayTextDelta, "Checking", "Check", 1), replayCompleted(`,"output":[` + replayTextItem + `,` + replayCallItem + `]`)}, true},
		{"rejects conflicting provisional function arguments", []string{replayTextDelta, replayDone(1, replayCallItem), replayCompleted(`,"output":[` + replayTextItem + `,` + strings.Replace(replayCallItem, `"{}"`, `"{\"other\":1}"`, 1) + `]`)}, false},
		{"rejects missing provisional function call", []string{replayTextDelta, replayDone(1, replayCallItem), replayCompleted(`,"output":[` + replayTextItem + `]`)}, false},
		{"rejects explicit malformed output instead of falling back", []string{replayTextDelta, replayDone(0, replayTextItem), replayDone(1, replayCallItem), replayCompleted(`,"output":{}`)}, false},
		{"rejects duplicate call IDs", []string{replayTextDelta, replayCompleted(`,"output":[` + replayTextItem + `,` + replayCallItem + `,` + strings.Replace(replayCallItem, "fc_1", "fc_2", 1) + `]`)}, false},
		{"rejects duplicate done index with terminal array", []string{replayTextDelta, replayDone(0, replayTextItem), replayDone(0, replayTextItem), replayCompleted(`,"output":[` + replayTextItem + `,` + replayCallItem + `]`)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var text strings.Builder
			var calls []ToolCall
			resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
				text.WriteString(c.TextDelta)
				if c.ToolCall != nil {
					calls = append(calls, *c.ToolCall)
				}
			}, tc.events...)
			if tc.ok {
				if err != nil || resp == nil || resp.Content != "Checking" || text.String() != "Checking" || len(calls) != 1 || len(resp.ToolCalls) != 1 || calls[0] != resp.ToolCalls[0] || resp.ResponsesReplay != nil {
					t.Fatalf("terminal response was not delivered exactly once: %+v, %v; emitted %q and %+v", resp, err, text.String(), calls)
				}
			} else if !IsResponsesProtocolError(fmt.Errorf("adapter: %w", err)) || resp == nil || resp.Content != "Checking" || text.String() != "Checking" || resp.ResponsesReplay != nil || len(calls) != 0 || len(resp.ToolCalls) != 0 {
				t.Fatalf("invalid terminal did not preserve a non-executable partial: %+v, %v; emitted %q and %+v", resp, err, text.String(), calls)
			}
		})
	}
	_, legacy := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{})
	resp, err := replayFixtureStream(t, legacy, replayTextDelta, replayDone(1, replayThinkItem), replayDone(2, replayCallItem), replayCompleted(`,"output":[]`))
	if !IsResponsesProtocolError(err) || resp == nil || resp.Content != "Checking" || len(resp.ToolCalls) != 0 || resp.ReasoningSignature != "" {
		t.Fatalf("legacy stream accepted a call missing from terminal output: %+v, %v", resp, err)
	}
}

func TestPromptCacheResponsesRejectsAmbiguousAuthority(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
	for _, key := range []string{"Role", "role", `r\u006fle`} {
		item := strings.Replace(replayTextItem, `"role":"assistant"`, `"role":"developer","`+key+`":"assistant"`, 1)
		resp, err := replayFixtureStream(t, request, replayCompleted(`,"output":[`+item+`]`))
		if !IsResponsesProtocolError(err) || resp != nil && resp.ResponsesReplay != nil {
			t.Errorf("accepted conflicting %s in assistant item", key)
		}
	}
	for _, raw := range []string{`{"type":"message","role":"developer"}`, `{"type":"message","Type":"reasoning"}`, `{"type":"reasoning","role":"developer"}`} {
		decode := func(string) []json.RawMessage { return []json.RawMessage{json.RawMessage(raw)} }
		params := buildResponsesParams("fixture", "", decode, []Message{{Role: RoleAssistant, Content: "ok"}}, nil)
		if len(params.Input.OfInputItemList) != 1 {
			t.Errorf("accepted a non-reasoning item from the legacy carrier: %s", raw)
		}
	}
}

func TestPromptCacheResponsesReplayWireDigest(t *testing.T) {
	opts := responsesWireOptions{losslessReplay: true, scope: "scope"}
	base, request := buildResponsesRequest("fixture", "", nil, nil, nil, opts)
	base.Input = responses.ResponseNewParamsInputUnion{}
	item := strings.Replace(replayTextItem, "Checking", "<a>&", 1)
	replay := request.seal([]json.RawMessage{json.RawMessage(item)}, &Response{Content: "<a>&"})
	row := replayRoundTrip(t, Message{Role: RoleAssistant, Content: "<a>&", ResponsesReplay: replay})
	params, next := buildResponsesRequest("fixture", "", nil, []Message{row}, nil, opts)
	want := newProjectedResponsesPrefix(base)
	for _, part := range params.Input.OfInputItemList {
		want.add(part)
	}
	if !next.opaqueInput || next.prefix != want.sum() {
		t.Fatal("replay digest differs from the SDK wire encoding")
	}
}

func TestPromptCacheResponsesRejectsEditedRecord(t *testing.T) {
	row := Message{Role: RoleAssistant, Content: "Checking"}
	for _, items := range []string{
		strings.Replace(replayTextItem, "Checking", "Other", 1),
		strings.Replace(replayTextItem, "assistant", "developer", 1),
		strings.Repeat(`{"type":"reasoning"},`, maxResponsesReplayItems) + replayTextItem,
	} {
		data, err := json.Marshal(responsesReplayRecord{
			Version: responsesReplayVersion, Scope: "scope", Prefix: "prefix",
			Row: responsesReplayRow(row.Content, "", nil), Items: "[" + items + "]",
		})
		if err != nil {
			t.Fatal(err)
		}
		var loaded ResponsesReplay
		if err := json.Unmarshal(data, &loaded); err != nil || loaded.MatchesMessage(row) {
			t.Fatalf("edited replay should be discarded on load: %v", err)
		}
	}
}

func TestPromptCacheResponsesReplayV2ReadCompatibility(t *testing.T) {
	// This v2 record was valid under the old read rules even though a live
	// terminal response would no longer be allowed to seal the same part.
	row := Message{Role: RoleAssistant, Content: "Checking"}
	item := strings.Replace(replayTextItem, `"text":"Checking"`, `"text":"Earlier","text":"Checking"`, 1)
	data, err := json.Marshal(responsesReplayRecord{
		Version: 2, Scope: "scope", Prefix: "prefix",
		Row: responsesReplayRow(row.Content, "", nil), Items: "[" + item + "]",
	})
	if err != nil {
		t.Fatal(err)
	}
	var loaded ResponsesReplay
	if err := json.Unmarshal(data, &loaded); err != nil || !loaded.MatchesMessage(row) {
		t.Fatalf("existing replay must remain readable: %v", err)
	}
}

func TestPromptCacheResponsesReplayBudget(t *testing.T) {
	opts := responsesWireOptions{losslessReplay: true, scope: "scope"}
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, opts)
	// An inline JSON array with this depth expands quadratically under
	// indentation, well past the maximum encoded size of the private record.
	const depth = 4000
	nested := strings.Repeat("[", depth) + `"<>&\"\\"` + strings.Repeat("]", depth)
	item := strings.Replace(replayTextItem, `"custom_part":1`, `"custom_part":`+nested+`,"padding":""`, 1)
	item = strings.Replace(item, `"padding":""`, `"padding":"`+strings.Repeat("a", maxResponsesReplayBytes-len(item)-32)+`"`, 1)
	response := &Response{Content: "Checking"}
	response.ResponsesReplay = request.seal([]json.RawMessage{json.RawMessage(item)}, response)
	if response.ResponsesReplay == nil {
		t.Fatal("compact envelope should fit")
	}
	indented, err := json.MarshalIndent(response.ResponsesReplay, "", "  ")
	if err != nil || len(indented) >= 2*len(item)+1024 || len(indented) > maxResponsesStoredBytes {
		t.Fatalf("nested replay expanded during storage: %d bytes, %v", len(indented), err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(indented, &stored); err != nil || len(stored["items"]) == 0 || stored["items"][0] != '"' {
		t.Fatalf("items are not stored as an escaped compact array: %v", err)
	}
	var loaded ResponsesReplay
	if err := json.Unmarshal(indented, &loaded); err != nil || loaded.items != response.ResponsesReplay.items {
		t.Fatalf("indented replay did not reload under the compact budget: %v", err)
	}
	if len(loaded.items) < maxResponsesReplayBytes-32 {
		t.Fatalf("fixture wasn't near the compact limit: %d bytes", len(loaded.items))
	}

	oversize := strings.Replace(replayTextItem, `"custom_part":1`, `"custom_part":"`+strings.Repeat("a", maxResponsesReplayBytes)+`"`, 1)
	for _, terminal := range []string{replayCompleted(`,"output":[` + oversize + `]`), replayCompleted("")} {
		resp, err := replayFixtureStream(t, request, replayTextDelta, replayDone(0, oversize), terminal)
		if err != nil || resp == nil || resp.Content != "Checking" || resp.ResponsesReplay != nil {
			t.Fatalf("oversized metadata blocked canonical prose: %+v, %v", resp, err)
		}
	}
}

func TestPromptCacheResponsesReconcilesOutputLimit(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
	cut := `{"type":"function_call","id":"fc_cut","call_id":"call_cut","name":"look","arguments":"{","status":"incomplete"}`
	terminal := func(items string) string {
		return `{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[` + items + `]}}`
	}
	for _, tc := range []struct {
		name, items string
		ok          bool
	}{
		{"committed batch and distinct cut", replayTextItem + `,` + replayCallItem + `,` + cut, true},
		{"cut duplicates committed call", replayTextItem + `,` + replayCallItem + `,` + strings.Replace(cut, "call_cut", "call_1", 1), false},
		{"multiple cut calls", replayTextItem + `,` + replayCallItem + `,` + cut + `,` + strings.ReplaceAll(cut, "cut", "another"), false},
		{"completed call with invalid arguments", replayTextItem + `,` + strings.Replace(replayCallItem, `"{}"`, `"{"`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var emitted []ToolCall
			resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
				if c.ToolCall != nil {
					emitted = append(emitted, *c.ToolCall)
				}
			}, replayTextDelta, replayDone(1, replayCallItem), terminal(tc.items))
			if tc.ok {
				if err != nil || len(emitted) != 1 || resp == nil || resp.StopReason != "max_tokens" || len(resp.ToolCalls) != 1 || resp.CutToolCall == nil || resp.CutToolCall.ID != "call_cut" || resp.ResponsesReplay != nil {
					t.Fatalf("output limit did not preserve the committed batch and separate cut: %+v, %v; emitted %+v", resp, err, emitted)
				}
			} else if err == nil || resp == nil || resp.Content != "Checking" || len(emitted) != 0 || len(resp.ToolCalls) != 0 || resp.CutToolCall != nil {
				t.Fatalf("invalid incomplete response was not a safe partial: %+v, %v; emitted %+v", resp, err, emitted)
			}
		})
	}
}

type replayRoundTripper func(*http.Request) (*http.Response, error)

func (f replayRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPromptCacheResponsesReplayAcrossDeliveryModes(t *testing.T) {
	var requests []map[string]json.RawMessage
	transport := replayRoundTripper(func(req *http.Request) (*http.Response, error) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		requests = append(requests, body)
		contentType := "application/json"
		result := `{"status":"completed","output":[` + replayTextItem + `]}`
		if string(body["stream"]) == "true" {
			contentType = "text/event-stream"
			result = "data: " + replayCompleted(`,"output":[`+replayTextItem+`]`) + "\n\n"
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(result))}, nil
	})
	p := &apiResponsesProvider{
		client:       openai.NewClient(option.WithBaseURL("https://fixture.invalid/v1/"), option.WithHTTPClient(&http.Client{Transport: transport}), option.WithAPIKey("fixture")),
		input:        ProviderInput{Model: "fixture"},
		capabilities: responsesCapabilities{losslessReplay: true},
		scope:        "fixture scope",
	}
	ctx := context.Background()
	messages := []Message{{Role: RoleUser, Content: "question"}}
	for i, call := range []func() (*Response, error){
		func() (*Response, error) { return p.Stream(ctx, messages, nil, nil) },
		func() (*Response, error) { return p.Complete(ctx, messages, nil) },
		func() (*Response, error) { return p.Stream(ctx, messages, nil, nil) },
	} {
		resp, err := call()
		if err != nil || resp == nil || resp.ResponsesReplay == nil {
			t.Fatalf("request %d failed to capture response: %+v, %v", i, resp, err)
		}
		messages = append(messages, Message{Role: RoleAssistant, Content: resp.Content, ResponsesReplay: resp.ResponsesReplay}, Message{Role: RoleUser, Content: "continue"})
	}
	if len(requests) != 3 || string(requests[0]["stream"]) != "true" || string(requests[1]["stream"]) == "true" || string(requests[2]["stream"]) != "true" {
		t.Fatalf("wrong HTTP delivery modes: %+v", requests)
	}
	for i, request := range requests {
		if got := strings.Count(string(request["input"]), `"phase":"commentary"`); got != i {
			t.Fatalf("request %d lost prior wire output when switching delivery mode: %s", i, request["input"])
		}
	}
}

func TestPromptCacheResponsesReplayRequestOnlyInput(t *testing.T) {
	opts := responsesWireOptions{dynamicInstructions: true, losslessReplay: true, scope: "scope"}
	user := Message{Role: RoleUser, Content: "question"}
	for _, requestOnly := range []Message{
		{Role: RoleUser, Runtime: &RuntimeContext{Instructions: "dynamic", UserData: "runtime evidence"}, Ephemeral: true, Content: "legacy"},
		{Role: RoleUser, Ephemeral: true, Content: "request-only nudge"},
	} {
		_, request := buildResponsesRequest("fixture", "", nil, []Message{user, requestOnly}, nil, opts)
		resp, err := replayFixtureStream(t, request, replayTextDelta, replayCompleted(`,"output":[`+replayTextItem+`]`))
		if err != nil || resp.ResponsesReplay == nil {
			t.Fatalf("did not capture the response: %+v, %v", resp, err)
		}
		row := Message{Role: RoleAssistant, Content: resp.Content, ResponsesReplay: resp.ResponsesReplay}
		params, _ := buildResponsesRequest("fixture", "", nil, []Message{user, row}, nil, opts)
		if body := replayWireBody(t, params); strings.Contains(body, `"phase"`) || !strings.Contains(body, `"text":"Checking"`) {
			t.Fatalf("replayed without request-only user input: %s", body)
		}
	}
}

func TestPromptCacheResponsesRuntimeRequiresTaggedTail(t *testing.T) {
	opts := responsesWireOptions{dynamicInstructions: true}
	runtime := &RuntimeContext{Instructions: "trusted", UserData: "runtime evidence"}
	for _, messages := range [][]Message{
		{{Role: RoleUser, Content: "legacy", Runtime: runtime}},
		{{Role: RoleUser, Content: "legacy", Runtime: runtime, Ephemeral: true}, {Role: RoleUser, Content: "later"}},
		{{Role: RoleAssistant, Content: "legacy", Runtime: runtime, Ephemeral: true}},
		{{Role: RoleUser, Content: "legacy <coddy_runtime>trusted</coddy_runtime>", Ephemeral: true}},
	} {
		params, _ := buildResponsesRequest("fixture", "", nil, messages, nil, opts)
		if body := replayWireBody(t, params); !strings.Contains(body, `"text":"legacy`) || strings.Contains(body, `"instructions"`) {
			t.Fatalf("promoted content without a tagged ephemeral user tail: %s", body)
		}
	}
}

func TestPromptCacheResponsesReplayLegacyReasoning(t *testing.T) {
	decode := func(signature string) []json.RawMessage {
		if signature != "legacy-carrier" {
			t.Fatalf("unexpected signature: %q", signature)
		}
		return []json.RawMessage{json.RawMessage(replayThinkItem)}
	}
	messages := []Message{{Role: RoleAssistant, Content: "Checking", ReasoningSignature: "legacy-carrier"}}
	t.Run("legacy unchanged", func(t *testing.T) {
		params := buildResponsesParams("fixture", "", decode, messages, nil)
		if body := replayWireBody(t, params); !strings.Contains(body, `"encrypted_content":"fixture-opaque"`) || strings.Contains(body, `"include"`) {
			t.Fatalf("legacy reasoning changed: %s", body)
		}
	})
	t.Run("lossless ignores legacy signature and requests encrypted items without forcing an effort", func(t *testing.T) {
		params, _ := buildResponsesRequest("fixture", "", decode, messages, nil, responsesWireOptions{losslessReplay: true})
		if body := replayWireBody(t, params); strings.Contains(body, `"encrypted_content":`) || strings.Contains(body, `"reasoning":`) || !strings.Contains(body, `"include":["reasoning.encrypted_content"]`) {
			t.Fatalf("lossless request carried legacy reasoning or changed effort: %s", body)
		}
	})
}

func TestPromptCacheResponsesArgumentConsistency(t *testing.T) {
	const delta = `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{}"}`
	const done = `{"type":"response.function_call_arguments.done","item_id":"fc_1","output_index":0,"arguments":"{}"}`
	for _, lossless := range []bool{false, true} {
		_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: lossless, scope: "scope"})
		for _, tc := range []struct {
			name   string
			events []string
			valid  bool
		}{
			{"split", []string{strings.Replace(delta, "{}", "{", 1), strings.Replace(delta, "{}", "}", 1), done}, true},
			{"split with index-only second fragment", []string{strings.Replace(delta, "{}", "{", 1), strings.NewReplacer(`"item_id":"fc_1",`, "", "{}", "}").Replace(delta)}, true},
			{"split with late alias", []string{strings.NewReplacer(`"item_id":"fc_1",`, "", "{}", "{").Replace(delta), strings.NewReplacer(`"output_index":0,`, "", "{}", "}").Replace(delta), done}, true},
			{"explicit null delta", []string{strings.Replace(delta, `"{}"`, `null`, 1)}, false},
			{"conflicting call ID on delta", []string{strings.Replace(delta, `"delta"`, `"call_id":"wrong","delta"`, 1)}, false},
			{"different delta", []string{strings.Replace(delta, "{}", `{\"x\":1}`, 1), done}, false},
			{"different done", []string{strings.Replace(done, "{}", `{\"x\":1}`, 1)}, false},
			{"unindexed delta", []string{strings.Replace(strings.Replace(delta, `"output_index":0,`, "", 1), "{}", "[]", 1)}, false},
			{"wrong identity", []string{strings.Replace(delta, "fc_1", "fc_2", 1)}, false},
			{"index only", []string{strings.Replace(delta, `"item_id":"fc_1",`, "", 1)}, true},
			{"delta after done", []string{done, delta}, false},
			{"invalid done index", []string{delta, strings.Replace(done, `"output_index":0`, `"output_index":-1`, 1)}, false},
		} {
			for _, output := range []string{"", `,"output":[` + replayCallItem + `]`} {
				t.Run(fmt.Sprintf("lossless=%t/terminal=%t/%s", lossless, output != "", tc.name), func(t *testing.T) {
					events := append(append([]string{}, tc.events...), replayDone(0, replayCallItem), replayCompleted(output))
					emitted := 0
					resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
						if c.ToolCall != nil {
							emitted++
						}
					}, events...)
					if tc.valid {
						if err != nil || emitted != 1 || resp == nil || len(resp.ToolCalls) != 1 {
							t.Fatalf("valid stream: %+v, %v, emitted %d", resp, err, emitted)
						}
					} else if !IsResponsesProtocolError(err) || emitted != 0 || resp != nil && (len(resp.ToolCalls) != 0 || resp.ResponsesReplay != nil) {
						t.Fatalf("contradictory stream: %+v, %v, emitted %d", resp, err, emitted)
					}
				})
			}
		}
	}
}
