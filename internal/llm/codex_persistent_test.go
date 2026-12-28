package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestCodexPersistentWire(t *testing.T) {
	const call = `{"type":"function_call","namespace":"clock","name":"curr_time","id":"fc_test","call_id":"call_test","arguments":"{}","status":"completed"}`
	requests := make(chan string, 2)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		requests <- string(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":%s}\n\n", strings.Replace(call, "completed", "in_progress", 1))
		_, _ = fmt.Fprint(w, "data: "+`{"type":"response.function_call_arguments.done","output_index":0,"item_id":"fc_test","name":"curr_time","arguments":"{}"}`+"\n\n")
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":%s}\n\n", call)
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[%s]}}\n\n", call)
	}))
	defer backend.Close()
	p := newCodexTestProvider(t, backend.URL)
	p.reasoningEffort = "persistent"
	tier := "priority"
	p.serviceTier = &tier
	tools := []ToolDefinition{{Name: "read"}, {Name: "clock.curr_time", InputSchema: map[string]any{"type": "object"}}, {Name: "clock.sleep"}}
	messages := []Message{{Role: RoleUser, Content: "What time is it?"}}
	var named string
	reply, err := p.Stream(WithImageGeneration(t.Context()), messages, tools, func(chunk StreamChunk) {
		if chunk.ToolCallNamed != nil {
			named = chunk.ToolCallNamed.Name
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	body := gjson.Parse(<-requests)
	for key, want := range map[string]string{
		"reasoning.effort": "disabled", "reasoning.context": "all_turns", "include.0": "reasoning.encrypted_content",
		"stream": "true", "store": "false", "parallel_tool_calls": "false", "tool_choice": "auto", "service_tier": tier,
		"tools.2.type": "image_generation", "tools.0.name": "read", "tools.1.type": "namespace", "tools.1.name": "clock", "tools.1.tools.0.name": "curr_time", "tools.1.tools.1.name": "sleep",
	} {
		if got := body.Get(key).String(); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{"background", "previous_response_id", "temperature", "max_output_tokens", "max_tokens"} {
		if body.Get(key).Exists() {
			t.Errorf("unexpected %s", key)
		}
	}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Name != "clock.curr_time" || named != "clock.curr_time" {
		t.Fatalf("calls=%+v progress=%q", reply.ToolCalls, named)
	}
	messages = append(messages, Message{Role: RoleAssistant, ToolCalls: reply.ToolCalls}, Message{Role: RoleTool, ToolCallID: "call_test", Content: "UTC"})
	if _, err := p.Complete(t.Context(), messages, tools); err != nil {
		t.Fatal(err)
	}
	input := gjson.Get(<-requests, "input")
	if c := input.Get(`#(type=="function_call")`); c.Get("namespace").Str != "clock" || c.Get("name").Str != "curr_time" || c.Get("call_id").Str != "call_test" {
		t.Errorf("replayed call = %s", c)
	}
}

func TestCodexPersistentEndTurn(t *testing.T) {
	for _, tc := range []struct{ effort, flag, want string }{
		{"persistent", `,"end_turn":false`, "continue"},
		{"persistent", `,"end_turn":true`, "end_turn"},
		{"persistent", "", "end_turn"},
		{"high", `,"end_turn":false`, "end_turn"},
		{"high", `,"end_turn":"custom"`, "end_turn"},
		{"persistent", `,"end_turn":null`, "end_turn"},
	} {
		t.Run(tc.effort+tc.flag, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"%s}}\n\n", tc.flag)
			}))
			defer backend.Close()
			p := newCodexTestProvider(t, backend.URL)
			p.reasoningEffort = tc.effort
			result, err := p.Complete(t.Context(), []Message{{Role: RoleUser, Content: "hello"}}, nil)
			if err != nil || result.StopReason != tc.want {
				t.Fatalf("result=%+v err=%v, want %s", result, err, tc.want)
			}
		})
	}
}

func TestCodexPersistentDeadlineFollowsHistory(t *testing.T) {
	now := time.Unix(0, 0)
	var messages []Message
	for i, hours := range []int{1, 1, 2} {
		messages = append(messages, Message{Role: RoleUser, Content: "next", CodexTime: &CodexTime{
			Now: now.Add(time.Duration(i) * time.Minute), Deadline: now.Add(time.Duration(hours) * time.Hour),
		}})
	}
	p := &codexProvider{model: "fixture", reasoningEffort: "persistent"}
	for _, history := range [][]Message{messages, messages[1:]} {
		params, _ := p.buildRequest(t.Context(), history, nil, "fixture")
		wire, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		input := gjson.GetBytes(wire, "input").Raw
		if strings.Count(input, "The task deadline") != 2 || strings.Count(input, "It is ") != len(history) {
			t.Fatalf("expected the initial and renewed deadline plus every time reading: %s", input)
		}
	}
}

func TestCodexPersistentCatalog(t *testing.T) {
	row := codexModelCacheEntry{
		Slug:                     "fixture",
		SupportedReasoningLevels: json.RawMessage(`[{"effort":"persistent"},{"effort":"disabled"}]`),
		DefaultReasoningLevel:    json.RawMessage(`"persistent"`),
	}
	model := normalizeCodexModels([]codexModelCacheEntry{row})[0]
	if model.ReasoningLevels == nil || strings.Join(*model.ReasoningLevels, ",") != "persistent" || model.ReasoningDefault != "persistent" {
		t.Fatalf("catalog exposed the wrong levels: %+v", model)
	}
}

func TestCodexPersistentTurnBudget(t *testing.T) {
	for _, tc := range []struct {
		input             string
		duration, refresh time.Duration
	}{
		{`{"budget_seconds":100,"refresh_interval_seconds":50,"instructions":"arbitrary remote text"}`, 100 * time.Second, 50 * time.Second},
		{`{"budget_seconds":123}`, 123 * time.Second, 0},
		{`{"budget_seconds":120,"refresh_interval_seconds":0}`, 120 * time.Second, 0},
		{`{"budget_seconds":-1}`, 0, 0},
		{`{"budget_seconds":"broken"}`, 0, 0},
		{`null`, 0, 0},
	} {
		var row codexModelCacheEntry
		if err := json.Unmarshal([]byte(`{"slug":"fixture","model_messages":{"persistent_turn_budget":`+tc.input+`}}`), &row); err != nil {
			t.Fatal(err)
		}
		entries := normalizeCodexModels([]codexModelCacheEntry{row})
		if len(entries) != 1 {
			t.Fatalf("missing model for %s", tc.input)
		}
		got := entries[0].PersistentBudget
		if got.Duration != tc.duration || got.Refresh != tc.refresh {
			t.Errorf("%s -> %+v", tc.input, got)
		}
	}
}

func TestCodexOrdinaryStreamRejectsUndeclaredNamespace(t *testing.T) {
	const call = `{"type":"function_call","namespace":"other","name":"read","id":"fc_test","call_id":"call_test","arguments":"{}","status":"completed"}`
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: "+`{"type":"response.output_item.done","item":%s,"output_index":0}`+"\n\n", call)
		_, _ = fmt.Fprintf(w, "data: "+`{"type":"response.completed","response":{"status":"completed","output":[%s]}}`+"\n\n", call)
	}))
	defer backend.Close()
	p := newCodexTestProvider(t, backend.URL)
	reply, err := p.Complete(t.Context(), []Message{{Role: RoleUser, Content: "hello"}}, []ToolDefinition{{Name: "read"}})
	if err == nil || reply != nil && len(reply.ToolCalls) != 0 {
		t.Fatalf("undeclared namespace resolved to a local call: %+v, %v", reply, err)
	}
}

func TestCodexPersistentRejectsAmbiguousStream(t *testing.T) {
	const call = `{"type":"function_call","namespace":"clock","name":"curr_time","id":"fc_test","call_id":"call_test","arguments":"{}","status":"completed"}`
	for _, tc := range []struct{ name, event, output, flag string }{
		{"unknown namespace", "", strings.Replace(call, "clock", "other", 1), ""},
		{"duplicate namespace", "", strings.Replace(call, `"namespace"`, `"namespace":"other","namespace"`, 1), ""},
		{"flat clock", "", strings.Replace(call, `"namespace":"clock","name":"curr_time"`, `"name":"clock.curr_time"`, 1), ""},
		{"unknown clock tool", "", strings.Replace(call, "curr_time", "read", 1), ""},
		{"missing namespace", call, strings.Replace(call, `"namespace":"clock",`, "", 1), ""},
		{"swapped name", call, strings.Replace(call, "curr_time", "sleep", 1), ""},
		{"invalid flag", call, call, `,"end_turn":"false"`},
		{"duplicate flag", call, call, `,"end_turn":true,"end_turn":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.event != "" {
					_, _ = fmt.Fprintf(w, "data: "+`{"type":"response.output_item.done","item":%s,"output_index":0}`+"\n\n", tc.event)
				}
				_, _ = fmt.Fprintf(w, "data: "+`{"type":"response.completed","response":{"status":"completed","output":[%s]%s}}`+"\n\n", tc.output, tc.flag)
			}))
			defer backend.Close()
			p := newCodexTestProvider(t, backend.URL)
			p.reasoningEffort = "persistent"
			reply, err := p.Complete(t.Context(), []Message{{Role: RoleUser, Content: "hello"}}, nil)
			if err == nil || reply != nil && len(reply.ToolCalls) != 0 {
				t.Fatalf("ambiguous response reached the caller: %+v, %v", reply, err)
			}
		})
	}
}

func TestCodexUltraInstructionPrefix(t *testing.T) {
	p := &codexProvider{reasoningEffort: "ultra", ultraEffort: "xhigh"}
	tools := []ToolDefinition{{Name: "spawn_agent"}}
	history := []Message{{Role: RoleSystem, Content: "original policy"}, {Role: RoleUser, Content: "work"}}
	params, _ := p.buildRequest(t.Context(), history, tools, "")
	if got := params.Instructions.Value; !strings.HasPrefix(got, "<multi_agent_mode>") || !strings.HasSuffix(got, "\n\noriginal policy") {
		t.Fatalf("unexpected instruction order: %s", got)
	}
	if n := testing.AllocsPerRun(30, func() { p.requestEffort(tools) }); n != 0 {
		t.Fatalf("adding the Ultra policy allocated %v times", n)
	}
}
