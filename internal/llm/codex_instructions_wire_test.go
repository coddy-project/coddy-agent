package llm

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/openai/openai-go/responses"
)

func TestPromptCacheCodexInstructionsPlacement(t *testing.T) {
	const scope = "test-scope"
	tier := "priority"
	p := &codexProvider{baseURL: codexDefaultBaseURL, model: "fixture", reasoningEffort: "high", serviceTier: &tier}
	const first = " \tKeep <this> exactly.\r\n"
	const second = "\n雪 and \"quotes\".  "
	const joined = first + "\n\n" + second
	tools := []ToolDefinition{
		{Name: "inspect", Description: "Inspect the fixture", InputSchema: map[string]any{"type": "object"}},
		{Name: "check", InputSchema: map[string]any{"type": "object"}},
	}
	user := Message{Role: RoleUser, Content: "inspect it", ImageParts: []ImagePart{{DataURL: "data:image/png;base64,AAAA"}}}
	reasoning := json.RawMessage(`{"type":"reasoning","id":"rs_fixture","summary":[],"encrypted_content":"fixture"}`)
	for _, tc := range []struct {
		name         string
		messages     []Message
		instructions string
	}{
		{"no messages", nil, ""},
		{"empty system", []Message{{Role: RoleSystem}, {Role: RoleSystem, Content: " \t\n"}}, ""},
		{"no system", []Message{user}, ""},
		{"only system", []Message{{Role: RoleSystem, Content: first}}, first},
		{"history and tools", []Message{
			{Role: RoleSystem, Content: first}, user,
			{Role: RoleAssistant, Content: "I will inspect it.", ReasoningSignature: p.encodeReasoningItems([]json.RawMessage{reasoning}, scope), ToolCalls: []ToolCall{
				{ID: "call_inspect", Name: "inspect", InputJSON: `{"key":"value"}`}, {ID: "call_check", Name: "check"},
			}},
			{Role: RoleTool, ToolCallID: "call_inspect", Content: "the result"},
			{Role: RoleTool, ToolCallID: "call_check", Content: ""},
			{Role: RoleSystem, Content: "\n"}, {Role: RoleSystem, Content: second},
			{Role: RoleUser, Content: "continue"},
		}, joined},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := buildResponsesParams(p.model, p.reasoningEffort, func(s string) []json.RawMessage { return p.decodeReasoningItems(s, scope) }, tc.messages, tools)
			control.SetExtraFields(map[string]any{"service_tier": tier})
			want := codexInstructionsJSON(t, control)
			params, _ := p.buildRequest(t.Context(), tc.messages, tools, scope)
			got := codexInstructionsJSON(t, params)
			instruction, hasTopLevel := got["instructions"]
			if tc.instructions == "" {
				if hasTopLevel != (tc.instructions != "") || (hasTopLevel && instruction != tc.instructions) {
					t.Fatalf("unexpected blank instructions: %q, present %t", instruction, hasTopLevel)
				}
			} else {
				if hasTopLevel {
					t.Fatal("request still sends top-level instructions")
				}
				items, _ := got["input"].([]any)
				developer := map[string]any{"type": "message", "role": "developer", "content": []any{
					map[string]any{"type": "input_text", "text": tc.instructions},
				}}
				if len(items) == 0 || !reflect.DeepEqual(items[0], developer) {
					t.Fatal("request must lead with exactly one developer message containing the exact instructions")
				}
				if _, present := want["input"]; !present && len(items) == 1 {
					delete(got, "input")
				} else {
					got["input"] = items[1:]
				}
				got["instructions"] = tc.instructions
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected body difference after restoring instruction placement:\ngot  %#v\nwant %#v", got, want)
			}
		})
	}
}

func codexInstructionsJSON(t *testing.T, params responses.ResponseNewParams) map[string]any {
	t.Helper()
	body, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestPromptCacheSharedResponsesInstructionsStayTopLevel(t *testing.T) {
	body := codexInstructionsJSON(t, buildResponsesParams("fixture", "", nil, []Message{{Role: RoleSystem, Content: "shared instructions"}}, nil))
	if body["instructions"] != "shared instructions" {
		t.Fatal("Codex framing changed the shared Responses converter")
	}
}

// Observe the SDK's real request without sending it to the official endpoint.
func TestPromptCacheCodexOfficialInstructionsStreamWire(t *testing.T) {
	var body map[string]any
	p := newCodexTestProvider(t, codexDefaultBaseURL+"/")
	p.httpClient = &http.Client{Transport: codexTestRoundTripper(func(req *http.Request) (*http.Response, error) {
		defer func() { _ = req.Body.Close() }()
		if req.URL.String() != codexDefaultBaseURL+"/responses" {
			t.Errorf("unexpected SDK URL %s", req.URL)
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		var stream strings.Builder
		sseCompleted(&stream)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream.String())), Request: req}, nil
	})}

	msgs := []Message{{Role: RoleSystem, Content: "Inspect the fixture."}, {Role: RoleUser, Content: "Go ahead."}}
	if _, err := p.Stream(t.Context(), msgs, nil, func(StreamChunk) {}); err != nil {
		t.Fatal(err)
	}
	if _, present := body["instructions"]; present {
		t.Fatal("unexpected top-level instructions on official Codex")
	}
	input, ok := body["input"].([]any)
	if !ok || len(input) != 2 {
		t.Fatalf("wrong input list: %#v", body["input"])
	}
	want := map[string]any{"type": "message", "role": "developer", "content": []any{
		map[string]any{"type": "input_text", "text": msgs[0].Content},
	}}
	if !reflect.DeepEqual(input[0], want) {
		t.Fatalf("wrong first input item: %#v", input[0])
	}
}

func TestPromptCacheCodexCustomGatewayInstructionsStayTopLevel(t *testing.T) {
	p := &codexProvider{model: "gpt-fixture", baseURL: "https://codex.example.test/backend-api/codex"}
	messages := []Message{{Role: RoleSystem, Content: "system"}, {Role: RoleUser, Content: "user"}}
	params, _ := p.buildRequest(t.Context(), messages, nil, "")
	if params.Instructions.Value != "system" {
		t.Fatalf("instructions = %#v, want the system prompt to stay top level", params.Instructions)
	}
	for _, item := range params.Input.OfInputItemList {
		if item.OfInputMessage != nil && item.OfInputMessage.Role == "developer" {
			t.Fatal("custom gateway received a developer instruction item")
		}
	}
	want := buildResponsesParams(p.model, p.reasoningEffort, nil, messages, nil).Input.OfInputItemList
	if !reflect.DeepEqual(params.Input.OfInputItemList, want) {
		t.Fatalf("custom gateway input changed:\n got: %#v\nwant: %#v", params.Input.OfInputItemList, want)
	}
}

type codexTestRoundTripper func(*http.Request) (*http.Response, error)

func (f codexTestRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
