package llm

import "testing"

func TestResponsesPrivateReasoningBeforeTool(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
	var signals, names, calls int
	var args string
	resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
		if c.PrivateReasoningStarted {
			signals++
		}
		if c.ToolCallNamed != nil {
			names++
		}
		if c.ToolCallDelta != nil {
			args += c.ToolCallDelta.InputJSON
		}
		if c.ToolCall != nil {
			calls++
		}
		if c.ReasoningDelta != "" || c.TextDelta != "" {
			t.Error("unexpected private text")
		}
	}, `{"type":"response.reasoning_text.delta","delta":"PRIVATE_SENTINEL"}`, `{"type":"response.reasoning.delta","delta":"PRIVATE_SENTINEL"}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"look","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{}"}`,
		replayDone(0, replayCallItem), replayCompleted(`,"output":[`+replayCallItem+`]`))
	if err != nil || signals != 1 || names != 1 || calls != 1 || args != "{}" || len(resp.ToolCalls) != 1 || resp.Reasoning != "" || resp.Content != "" {
		t.Fatalf("signals=%d names=%d calls=%d args=%q err=%v", signals, names, calls, args, err)
	}
}
