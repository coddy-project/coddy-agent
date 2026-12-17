package llm

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"
)

func TestPromptCacheResponsesRawTerminalAuthority(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
	for _, tc := range []struct{ name, fields string }{
		{"duplicate status", `"status":"failed","status":"completed","output":[` + replayCallItem + `]`},
		{"completed but filtered", `"status":"completed","incomplete_details":{"reason":"content_filter"},"output":[` + replayCallItem + `]`},
		{"completed with error", `"status":"completed","error":{"code":"server_error","message":"failed"},"output":[` + replayCallItem + `]`},
		{"duplicate output", `"status":"completed","output":[],"output":[` + replayCallItem + `]`},
		{"escaped duplicate output", `"status":"completed","outp\u0075t":[` + replayCallItem + `],"output":[]`},
		{"ambiguous transformation", `"status":"completed","output":[` + replayCallItem + `],"input_transformations":[],"input_transformations":[{}]`},
		{"malformed terminal part", `"status":"completed","output":[` + strings.Replace(replayTextItem, `"text":"Checking"`, `"text":"Other","text":"Checking"`, 1) + `,` + replayCallItem + `]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{` + tc.fields + `}`
			var wire responses.Response
			if err := json.Unmarshal([]byte(raw), &wire); err != nil {
				t.Fatal(err)
			}
			if resp, err := parseAPIResponsesCompletion(&wire, request); !IsResponsesProtocolError(err) || resp != nil {
				t.Errorf("blocking accepted ambiguous terminal: %+v, %v", resp, err)
			}
			assertResponsesUnexecutable(t, request, `{"type":"response.completed","response":`+raw+`}`)
		})
	}
	assertResponsesUnexecutable(t, request, `{"type":"response.failed","type":"response.completed","response":{"status":"completed","output":[`+replayCallItem+`]}}`)
	assertResponsesUnexecutable(t, request, replayDone(0, replayCallItem), `{"type":"response.completed","response":{"incomplete_details":{"reason":"content_filter"}}}`)
	assertResponsesUnexecutable(t, request, replayDone(0, replayCallItem), `{"type":"response.incomplete","response":{"error":{"code":"server_error"},"incomplete_details":{"reason":"max_output_tokens"}}}`)
	assertResponsesUnexecutable(t, request, `{"type":"response.completed","response":{"status":"failed"},"response":{"status":"completed","output":[`+replayCallItem+`]}}`)
}

func assertResponsesUnexecutable(t *testing.T, request responsesReplayRequest, events ...string) {
	t.Helper()
	emitted := 0
	resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
		if c.ToolCall != nil {
			emitted++
		}
	}, events...)
	if !IsResponsesProtocolError(err) || emitted != 0 || resp != nil && (len(resp.ToolCalls) != 0 || resp.CutToolCall != nil || resp.ResponsesReplay != nil) {
		t.Fatalf("contradictory output became executable: %+v, %v, emitted %d", resp, err, emitted)
	}
}

func TestPromptCacheResponsesTerminalCallIdentity(t *testing.T) {
	for _, lossless := range []bool{false, true} {
		_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: lossless, scope: "scope"})
		call2 := strings.NewReplacer("fc_1", "fc_2", "call_1", "call_2").Replace(replayCallItem)
		output := `,"output":[` + replayCallItem + `,` + call2 + `]`
		swapped := strings.NewReplacer("call_1", "call_2", "call_2", "call_1").Replace(output)
		assertResponsesUnexecutable(t, request, replayDone(0, replayCallItem), replayDone(1, call2), replayCompleted(swapped))
		// A done item is not authoritative when its significant fields repeat,
		// regardless of its wire size or the presence of terminal output.
		for _, extension := range []string{"", `,"extension":"` + strings.Repeat("a", maxResponsesReplayBytes) + `"`} {
			for _, terminal := range []string{"", output} {
				bad := strings.Replace(replayCallItem, `"name":"look"`, `"name":"other","name":"look"`, 1)
				bad = strings.TrimSuffix(bad, "}") + extension + "}"
				assertResponsesUnexecutable(t, request, replayDone(0, bad), replayDone(1, call2), replayCompleted(terminal))
			}
		}
	}
}

func TestPromptCacheResponsesOptionalCallIdentifiers(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
	const delta = `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{}"}`
	withoutIndex := strings.Replace(replayDone(0, replayCallItem), `"output_index":0,`, "", 1)
	withoutID := strings.Replace(replayCallItem, `"id":"fc_1",`, "", 1)
	for _, tc := range []struct {
		name   string
		events []string
	}{
		{"done omits index and full terminal output omits item ID", []string{delta, withoutIndex, replayCompleted(`,"output":[` + withoutID + `]`)}},
		{"done omits index with prior alias", []string{delta, withoutIndex, replayCompleted("")}},
		{"done omits index with one possible position", []string{withoutIndex, replayCompleted("")}},
		{"done omits item ID", []string{delta, replayDone(0, withoutID), replayCompleted("")}},
		{"ignores unknown provider fields", []string{replayDone(0, replayCallItem), replayCompleted(`,"output":[` + replayCallItem + `],"extra":{"status":"failed","status":"completed"}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			emitted := 0
			resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
				if c.ToolCall != nil {
					emitted++
				}
			}, tc.events...)
			if err != nil || resp == nil || len(resp.ToolCalls) != 1 || emitted != 1 || resp.ResponsesReplay == nil {
				t.Fatalf("expected one validated, replayable call: %+v, %v, emitted %d", resp, err, emitted)
			}
		})
	}
}

func TestPromptCacheResponsesReviewedIdentity(t *testing.T) {
	withoutID := strings.Replace(replayCallItem, `"id":"fc_1",`, "", 1)
	reassignedText := strings.Replace(replayTextItem, `"id":"msg_1"`, `"id":"fc_1"`, 1)
	withoutReasoningID := strings.Replace(replayThinkItem, `"id":"rs_1",`, "", 1)
	const orphan = `{"type":"response.output_item.added","item":{"type":"function_call","id":"unrelated","name":"look"}}`
	added := strings.Replace(orphan, "unrelated", "fc_1", 1)
	for _, mode := range []string{"legacy", "strict"} {
		_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: mode == "strict", scope: "scope"})
		t.Run(mode+"/terminal reassigns item ID across kinds", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, replayDone(0, replayCallItem), replayCompleted(`,"output":[`+withoutID+`,`+reassignedText+`]`))
		})
		t.Run(mode+"/observed items reuse an ID at different indexes", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, replayDone(0, replayCallItem), replayDone(1, reassignedText), replayCompleted(`,"output":[`+withoutID+`,`+reassignedText+`]`))
		})
		t.Run(mode+"/terminal moves an ID within the same kind", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, replayDone(0, replayThinkItem), replayCompleted(`,"output":[`+withoutReasoningID+`,`+replayThinkItem+`]`))
		})
		for _, output := range []string{"", `,"output":[` + replayCallItem + `]`} {
			name := mode + "/no terminal array"
			if output != "" {
				name = mode + "/full terminal array"
			}
			t.Run(name+"/orphan added item ID", func(t *testing.T) {
				assertResponsesUnexecutable(t, request, orphan, replayDone(0, replayCallItem), replayCompleted(output))
			})
			t.Run(name+"/added item ID matched without call ID", func(t *testing.T) {
				resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
					if c.ToolCallNamed != nil && c.ToolCallNamed.ID == "" {
						t.Error("a preview cannot identify its call without a call ID")
					}
				}, added, replayDone(0, replayCallItem), replayCompleted(output))
				if err != nil || resp == nil || len(resp.ToolCalls) != 1 {
					t.Fatalf("named item with an unambiguous ID not reconciled: %+v, %v", resp, err)
				}
			})
		}
	}
}

func TestPromptCacheResponsesLegacyIndexReservations(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{})
	call := replayDone(0, replayCallItem)
	unindexedCall := strings.Replace(call, `"output_index":0,`, "", 1)
	terminal := replayCompleted(`,"output":[` + replayCallItem + `]`)
	for _, tc := range []struct {
		name, reasoning string
	}{
		{"done item", replayDone(0, replayThinkItem)},
		{"added item", strings.Replace(replayDone(0, replayThinkItem), "item.done", "item.added", 1)},
		{"delta without item ID", `{"type":"response.reasoning_summary_text.delta","output_index":0,"delta":"B"}`},
	} {
		t.Run(tc.name+"/reasoning then call, no output", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, tc.reasoning, call, replayCompleted(""))
		})
		t.Run(tc.name+"/call then reasoning, no output", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, call, tc.reasoning, replayCompleted(""))
		})
		t.Run(tc.name+"/reasoning then call, full output", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, tc.reasoning, call, terminal)
		})
		t.Run(tc.name+"/call then reasoning, full output", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, call, tc.reasoning, terminal)
		})
		t.Run(tc.name+"/terminal assigns conflicting index", func(t *testing.T) {
			assertResponsesUnexecutable(t, request, tc.reasoning, unindexedCall, terminal)
		})
	}
	const prose = `{"type":"response.output_text.delta","item_id":"msg_1","output_index":1,"delta":"Checking"}`
	for _, ending := range []string{replayCompleted(""), terminal} {
		resp, err := replayFixtureStream(t, request, prose, call, ending)
		if err != nil || resp == nil || resp.Content != "Checking" || len(resp.ToolCalls) != 1 {
			t.Errorf("legacy terminal need not repeat non-conflicting prose: %+v, %v", resp, err)
		}
	}
	resp, err := replayFixtureStream(t, request, prose, replayCompleted(`,"output":[]`))
	if err != nil || resp == nil || resp.Content != "Checking" {
		t.Errorf("legacy prose-only terminal need not repeat prose: %+v, %v", resp, err)
	}
}

func TestPromptCacheResponsesReviewedLegacyDoneEvidence(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{})
	const cut = `{"type":"function_call","id":"fc_cut","call_id":"call_cut","name":"look","arguments":"{","status":"incomplete"}`
	terminal := `{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[` + replayCallItem + `,` + cut + `]}}`
	assertResponsesUnexecutable(t, request, replayDone(1, cut), terminal)
	if resp, err := replayFixtureStream(t, request, replayDone(0, replayCallItem), replayDone(1, cut), terminal); err != nil || resp == nil || len(resp.ToolCalls) != 1 || resp.CutToolCall == nil {
		t.Fatalf("legacy stream lost a call supported by done evidence: %+v, %v", resp, err)
	}
}

func TestPromptCacheResponsesReviewedCallProgress(t *testing.T) {
	for _, mode := range []string{"legacy", "strict"} {
		t.Run(mode, func(t *testing.T) {
			_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: mode == "strict", scope: "scope"})
			call1 := strings.Replace(replayCallItem, `"id":"fc_1",`, "", 1)
			call2 := strings.NewReplacer("call_1", "call_2", "look", "inspect", `"{}"`, `"[]"`).Replace(call1)
			call3 := strings.NewReplacer("call_1", "call_3", "fc_1", "fc_3").Replace(replayCallItem)
			added := func(index int, item string) string {
				return strings.Replace(replayDone(index, item), "item.done", "item.added", 1)
			}
			var names, deltas []ToolCall
			resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
				if c.ToolCallNamed != nil {
					names = append(names, *c.ToolCallNamed)
				}
				if c.ToolCallDelta != nil {
					deltas = append(deltas, *c.ToolCallDelta)
				}
			}, added(0, call1), added(1, call2), added(2, call3),
				`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{}"}`,
				`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"[]"}`,
				`{"type":"response.function_call_arguments.delta","item_id":"fc_3","delta":"{}"}`,
				replayDone(0, call1), replayDone(1, call2), replayDone(2, call3), replayCompleted(""))
			if err != nil || resp == nil || len(resp.ToolCalls) != 3 || len(names) != 3 {
				t.Fatalf("lost legitimate named or completed calls: %+v, %v, named %+v", resp, err, names)
			}
			var normal bool
			for _, delta := range deltas {
				if delta.ID == "call_3" && delta.InputJSON == "{}" {
					normal = true
				}
				if delta.ID == "call_1" && delta.InputJSON != "{}" || delta.ID == "call_2" && delta.InputJSON != "[]" {
					t.Errorf("delta preview attached to the wrong call: %+v", delta)
				}
			}
			if !normal {
				t.Errorf("normal delta preview was lost: %+v", deltas)
			}
		})
	}
}

func TestPromptCacheResponsesTerminalRecoveryControls(t *testing.T) {
	_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{losslessReplay: true, scope: "scope"})
	large := oversizedReplayReasoning()
	terminal := `,"output":[` + replayThinkItem + `,` + replayCallItem + `]`
	largeText := strings.Replace(replayTextItem, `"custom_part":1`, `"custom_part":"`+strings.Repeat("a", maxResponsesReplayBytes)+`"`, 1)
	for _, tc := range []struct {
		name, reasoning, call, terminal, wantReasoning string
		bad, replay, indexOnly                         bool
	}{
		{name: "small indexed fallback retains replay", reasoning: replayThinkItem, call: replayCallItem, replay: true},
		{name: "large with terminal output", reasoning: large, call: replayCallItem, terminal: `,"output":[` + large + `,` + replayCallItem + `]`},
		{name: "oversized reasoning with forbidden role", reasoning: strings.Replace(large, `"summary"`, `"role":"assistant","summary"`, 1), call: replayCallItem, bad: true},
		{name: "slimmed call with ambiguous field", reasoning: large, call: strings.Replace(replayCallItem, `"name":"look"`, `"name":"other","Name":"look"`, 1), bad: true},
		{name: "slimmed call contradicts argument delta", reasoning: large, call: strings.Replace(replayCallItem, `"{}"`, `"{\"x\":1}"`, 1), bad: true},
		{name: "matching index-only arguments", reasoning: large, call: replayCallItem, indexOnly: true},
		{name: "conflicting index-only arguments", reasoning: large, call: strings.Replace(replayCallItem, `"{}"`, `"{\"x\":1}"`, 1), indexOnly: true, bad: true},
		{name: "malformed oversized done plus valid terminal", reasoning: strings.Replace(large, `"summary":[]`, `"summary":false`, 1), call: replayCallItem, terminal: terminal, bad: true},
		{name: "null summary text plus valid terminal", reasoning: strings.Replace(large, `"summary":[]`, `"summary":[{"type":"summary_text","text":null}]`, 1), call: replayCallItem, terminal: terminal, bad: true},
		{name: "missing summary text plus valid terminal", reasoning: strings.Replace(large, `"summary":[]`, `"summary":[{"type":"summary_text"}]`, 1), call: replayCallItem, terminal: terminal, bad: true},
		{name: "non-string summary text plus valid terminal", reasoning: strings.Replace(large, `"summary":[]`, `"summary":[{"type":"summary_text","text":false}]`, 1), call: replayCallItem, terminal: terminal, bad: true},
		{name: "missing refusal plus valid terminal", reasoning: strings.Replace(largeText, `"type":"output_text","text":"Checking"`, `"type":"refusal"`, 1), call: replayCallItem, terminal: `,"output":[` + replayTextItem + `,` + replayCallItem + `]`, bad: true},
		{name: "ambiguous oversized done plus valid terminal", reasoning: strings.Replace(large, `"summary"`, `"role":"assistant","summary"`, 1), call: replayCallItem, terminal: terminal, bad: true},
		{name: "ambiguous summary plus valid terminal", reasoning: strings.Replace(large, `"summary":[]`, `"summary":[{"type":"summary_text","text":"A","t\u0065xt":"B"}]`, 1), call: replayCallItem, terminal: terminal, bad: true},
		{name: "ambiguous summary without terminal output", reasoning: strings.Replace(large, `"summary":[]`, `"summary":[{"type":"summary_text","text":"A","Text":"B"}]`, 1), call: replayCallItem, bad: true},
		{name: "ambiguous message content plus valid terminal", reasoning: strings.Replace(replayTextItem, `"text":"Checking"`, `"text":"Checking","Text":"Other","extension":"`+strings.Repeat("a", maxResponsesReplayBytes)+`"`, 1), call: replayCallItem, terminal: `,"output":[` + replayTextItem + `,` + replayCallItem + `]`, bad: true},
		{name: "terminal replaces unseen non-executable summary", reasoning: strings.Replace(large, `"summary":[]`, `"summary":[{"type":"summary_text","text":"A","extension":{"text":1,"Text":2}}]`, 1), call: replayCallItem, terminal: strings.Replace(terminal, `"summary":[]`, `"summary":[{"type":"summary_text","text":"B"}]`, 1), wantReasoning: "B", replay: true},
		{name: "terminal cannot replace provisional arguments", reasoning: large, call: strings.Replace(replayCallItem, `"{}"`, `"{\"x\":1}"`, 1), terminal: terminal, bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			delta := `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":1,"delta":"{}"}`
			if tc.indexOnly {
				delta = strings.Replace(delta, `"item_id":"fc_1",`, "", 1)
			}
			var calls []ToolCall
			resp, err := replayFixtureChunks(t, request, func(c StreamChunk) {
				if c.ToolCall != nil {
					calls = append(calls, *c.ToolCall)
				}
			}, replayDone(0, tc.reasoning), delta, replayDone(1, tc.call), replayCompleted(tc.terminal))
			if tc.bad {
				if !IsResponsesProtocolError(err) || len(calls) != 0 || resp != nil && (len(resp.ToolCalls) != 0 || resp.ResponsesReplay != nil) {
					t.Fatalf("contradictory output became executable: %+v, %v, emitted %+v", resp, err, calls)
				}
				return
			}
			if err != nil || resp == nil || resp.Reasoning != tc.wantReasoning || len(resp.ToolCalls) != 1 || len(calls) != 1 || calls[0] != resp.ToolCalls[0] || (resp.ResponsesReplay != nil) != tc.replay {
				t.Fatalf("unexpected result: %+v, %v, emitted %+v", resp, err, calls)
			}
		})
	}
}

func TestPromptCacheResponsesTerminalRecoveryCanonicalBudget(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		ok         bool
	}{
		{"valid terminal replaces dropped done items", replayCallItem, true},
		{"budget exhaustion does not hide ambiguous call", strings.Replace(replayCallItem, `"name":"look"`, `"name":"look","name":"look"`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Simulate prior consumption of the canonical buffer without writing
			// a multi-megabyte fixture for every accumulated done item.
			captured := responsesReplayStream{fallbackOverBudget: true, canonicalDoneBytes: maxResponsesCanonicalBytes}
			for _, raw := range []string{replayDone(0, replayThinkItem), replayDone(1, tc.call), replayCompleted(`,"output":[` + replayThinkItem + `,` + replayCallItem + `]`)} {
				var ev responses.ResponseStreamEventUnion
				if err := json.Unmarshal([]byte(raw), &ev); err != nil {
					t.Fatal(err)
				}
				captured.observe(ev, true)
			}
			if out, _, ok := captured.reconcile("", "", ""); ok != tc.ok || ok && len(out.calls) != 1 {
				t.Fatalf("want successful reconciliation=%t, got %+v (%t)", tc.ok, out, ok)
			}
		})
	}
}

func TestPromptCacheResponsesTerminalRecoveryLegacyTransformations(t *testing.T) {
	legacy := &codexProvider{model: "fixture"}
	const scope = "scope"
	for _, stop := range []string{"completed", "incomplete"} {
		for _, tc := range []struct {
			name, fields string
			wantOpaque   bool
		}{
			{"absent", "", true},
			{"empty", `,"input_transformations":[]`, true},
			{"transformed", `,"input_transformations":[{"type":"reasoning"}]`, false},
		} {
			t.Run(stop+"/"+tc.name, func(t *testing.T) {
				var sse strings.Builder
				terminal := replayCompleted(tc.fields)
				if stop == "incomplete" {
					terminal = `{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}` + tc.fields + `}}`
				}
				for _, event := range []string{replaySummaryDelta(0, "A"), replayDone(0, replayThinkItem), terminal} {
					sse.WriteString("data: " + event + "\n\n")
				}
				stream := ssestream.NewStream[responses.ResponseStreamEventUnion](ssestream.NewDecoder(&http.Response{Body: io.NopCloser(strings.NewReader(sse.String()))}), nil)
				t.Cleanup(func() {
					if err := stream.Close(); err != nil {
						t.Error(err)
					}
				})
				resp, err := consumeResponsesStream(t.Context(), stream, nil, "fixture", func(items []json.RawMessage) string {
					return legacy.encodeReasoningItems(items, scope)
				})
				if err != nil || resp == nil || resp.Reasoning != "A" || resp.ResponsesReplay != nil {
					t.Fatalf("legacy reasoning not delivered: %+v, %v", resp, err)
				}
				if (resp.ReasoningSignature != "") != tc.wantOpaque {
					t.Errorf("legacy carrier present=%t, want %t", resp.ReasoningSignature != "", tc.wantOpaque)
				}
				for _, nextScope := range []string{scope, "different scope"} {
					params := buildResponsesParams(legacy.model, "", func(signature string) []json.RawMessage {
						return legacy.decodeReasoningItems(signature, nextScope)
					}, []Message{{Role: RoleAssistant, Content: "answer", ReasoningSignature: resp.ReasoningSignature}}, nil)
					if got, want := strings.Contains(replayWireBody(t, params), `"encrypted_content":"fixture-opaque"`), tc.wantOpaque && nextScope == scope; got != want {
						t.Errorf("scope=%q: reused legacy opaque item=%t, want %t", nextScope, got, want)
					}
				}
			})
		}
	}
}

func TestPromptCacheResponsesTerminalRecoverySummaryBoundaries(t *testing.T) {
	for _, strict := range []bool{false, true} {
		_, request := buildResponsesRequest("fixture", "", nil, nil, nil, responsesWireOptions{validateTerminal: strict})
		var summary strings.Builder
		think := strings.Replace(replayThinkItem, `"summary":[]`, `"summary":[{"type":"summary_text","text":"A"},{"type":"summary_text","text":""},{"type":"summary_text","text":"BC"},{"type":"summary_text","text":""}]`, 1)
		resp, err := replayFixtureChunks(t, request, func(c StreamChunk) { summary.WriteString(c.ReasoningDelta) },
			replaySummaryPart(0), replaySummaryDelta(0, "A"), replaySummaryPart(1), replaySummaryDelta(1, ""),
			replaySummaryPart(2), replaySummaryDelta(2, "B"), replaySummaryDelta(2, "C"), replaySummaryPart(3),
			replayDone(0, think), replayCompleted(""))
		if want := "A\n\nBC"; err != nil || resp == nil || resp.Reasoning != want || summary.String() != want {
			t.Errorf("strict=%t: want %q; response=%+v, streamed=%q, err=%v", strict, want, resp, summary.String(), err)
		}
	}
}

func TestPromptCacheResponsesTerminalRecoveryInputTransformations(t *testing.T) {
	for _, mode := range []string{"blocking", "SSE"} {
		for _, tc := range []struct {
			name, transformations string
			wantReplay            bool
		}{
			{"absent", "", true},
			{"empty", `,"input_transformations":[]`, true},
			{"transformed", `,"input_transformations":[{"type":"reasoning"}]`, false},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				var input []string
				transport := replayRoundTripper(func(req *http.Request) (*http.Response, error) {
					var body map[string]json.RawMessage
					if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
						return nil, err
					}
					input = append(input, string(body["input"]))
					fields := `,"output":[` + replayTextItem + `,` + replayCallItem + `]` + tc.transformations
					contentType, result := "application/json", `{"status":"completed"`+fields+`}`
					if string(body["stream"]) == "true" {
						contentType, result = "text/event-stream", "data: "+replayTextDelta+"\n\ndata: "+replayCompleted(fields)+"\n\n"
					}
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(result))}, nil
				})
				p := &apiResponsesProvider{
					client:       openai.NewClient(option.WithBaseURL("https://fixture.invalid/v1/"), option.WithHTTPClient(&http.Client{Transport: transport}), option.WithAPIKey("fixture")),
					input:        ProviderInput{Model: "fixture"},
					capabilities: responsesCapabilities{losslessReplay: true, dynamicInstructions: true},
					scope:        "fixture",
				}
				messages := []Message{{Role: RoleUser, Content: "question"}}
				var resp *Response
				var err error
				if mode == "SSE" {
					var text strings.Builder
					var calls []ToolCall
					resp, err = p.Stream(t.Context(), messages, nil, func(c StreamChunk) {
						text.WriteString(c.TextDelta)
						if c.ToolCall != nil {
							calls = append(calls, *c.ToolCall)
						}
					})
					if text.String() != "Checking" || len(calls) != 1 || calls[0].ID != "call_1" {
						t.Errorf("expected displayed prose and one committed call: text=%q calls=%+v", text.String(), calls)
					}
				} else {
					resp, err = p.Complete(t.Context(), messages, nil)
				}
				if err != nil || resp == nil || resp.Content != "Checking" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "call_1" || resp.ResponsesProjection.Valid() {
					t.Fatalf("fixture did not produce visible output and a validated call without a projection: %+v, %v", resp, err)
				}
				if (resp.ResponsesReplay != nil) != tc.wantReplay {
					t.Errorf("replay captured = %t, want %t", resp.ResponsesReplay != nil, tc.wantReplay)
				}
				messages = append(messages, Message{Role: RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls, ResponsesReplay: resp.ResponsesReplay}, Message{Role: RoleTool, ToolCallID: "call_1", Content: "result"})
				if _, err := p.Complete(t.Context(), messages, nil); err != nil {
					t.Fatal(err)
				}
				if len(input) != 2 || strings.Contains(input[1], `"phase":"commentary"`) != tc.wantReplay || strings.Count(input[1], `"type":"function_call"`) != 1 || !strings.Contains(input[1], `"text":"Checking"`) {
					t.Fatalf("unexpected follow-up input (want replay=%t): %v", tc.wantReplay, input)
				}
			})
		}
	}
}
