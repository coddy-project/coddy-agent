package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
)

func TestPromptCacheResponsesReplayEnvelope(t *testing.T) {
	runtime, ok := runtimeUpdate(nil, ResponsesRuntimeState{}).wire()
	if !ok {
		t.Fatal("could not encode fixture runtime state")
	}
	row := Message{Role: RoleAssistant, Content: "Checking"}
	record := responsesReplayRecord{Version: responsesReplayRuntimeVersion, Scope: "scope", Prefix: "prefix", Row: responsesReplayRow(row.Content, "", nil), Items: "[" + replayTextItem + "]", RuntimeBefore: runtime}
	v3, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	record.Version, record.RuntimeBefore = responsesReplayVersion, ""
	v2, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, replay string
		want         bool
	}{
		{"v3", string(v3), true},
		{"v3 unknown key", `{"private-extra":"fixture",` + string(v3[1:]), false},
		{"v3 duplicate scope", `{"scope":"old",` + string(v3[1:]), false},
		{"v3 duplicate version", `{"version":2,` + string(v3[1:]), false},
		{"v3 duplicate escaped key", `{"sc\u006fpe":"old",` + string(v3[1:]), false},
		{"v3 case alias", strings.Replace(string(v3), `"runtime_before"`, `"Runtime_before"`, 1), false},
		{"v3 edited item", strings.Replace(string(v3), "Checking", "Other", 1), false},
		{"v3 noncompact items", strings.Replace(string(v3), `"items":"[`, `"items":"[ `, 1), false},
		{"v3 disguised as v2", `{"Version":3,` + string(v2[1:]), false},
		{"v2 permissive keys", `{"private-extra":{"nested":true},"VERSION":2,"Scope":"old",` + string(v2[1:]), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var loaded struct {
				Text   string          `json:"text"`
				Replay ResponsesReplay `json:"responses_replay"`
			}
			wire := `{"text":"Checking","responses_replay":` + tc.replay + `}`
			if err := json.Unmarshal([]byte(wire), &loaded); err != nil || loaded.Text != row.Content {
				t.Fatalf("private metadata damaged the containing row: %v", err)
			}
			if loaded.Replay.MatchesMessage(row) != tc.want || !tc.want && !reflect.DeepEqual(loaded.Replay, ResponsesReplay{}) {
				t.Fatalf("private record usability: got %v, want %v", loaded.Replay.MatchesMessage(row), tc.want)
			}
			if tc.want && len(loaded.Replay.parts) != 1 {
				t.Fatal("accepted record did not prepare its output")
			}
		})
	}
}

func TestPromptCacheResponsesAuxiliaryTerminalTransformations(t *testing.T) {
	for _, tc := range []struct {
		name            string
		stream, dynamic bool
		kind            ResponsesAuxiliaryKind
		transformations string
		reject          bool
	}{
		{"blocking fold transformed", false, false, ResponsesAuxiliaryFold, `[{"id":"private-opaque"}]`, true},
		{"SSE fold transformed", true, false, ResponsesAuxiliaryFold, `[{"id":"private-opaque"}]`, true},
		{"blocking suggestion transformed", false, false, ResponsesAuxiliarySuggestion, `[{"id":"private-opaque"}]`, true},
		{"SSE suggestion transformed", true, false, ResponsesAuxiliarySuggestion, `[{"id":"private-opaque"}]`, true},
		{"blocking fold empty", false, false, ResponsesAuxiliaryFold, `[]`, false},
		{"SSE suggestion absent", true, false, ResponsesAuxiliarySuggestion, ``, false},
		{"unguarded legacy blocking", false, false, 0, `[{"id":"private-opaque"}]`, false},
		{"unguarded dynamic SSE", true, true, 0, `[{"id":"private-opaque"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			transport := replayRoundTripper(func(req *http.Request) (*http.Response, error) {
				requests++
				var body map[string]json.RawMessage
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				fields := `,"output":[` + replayTextItem + `]`
				if (tc.kind == 0 || requests == 2) && tc.transformations != "" {
					fields += `,"input_transformations":` + tc.transformations
				}
				contentType, result := "application/json", `{"status":"completed"`+fields+`}`
				if string(body["stream"]) == "true" {
					contentType = "text/event-stream"
					result = "data: " + replayTextDelta + "\n\ndata: " + replayCompleted(fields) + "\n\n"
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(result))}, nil
			})
			p := &apiResponsesProvider{
				client:       openai.NewClient(option.WithBaseURL("https://fixture.invalid/v1/"), option.WithHTTPClient(&http.Client{Transport: transport}), option.WithAPIKey("fixture")),
				input:        ProviderInput{Model: "fixture"},
				capabilities: responsesCapabilities{losslessReplay: tc.kind != 0, dynamicInstructions: tc.dynamic},
				scope:        "fixture",
			}
			ctx := t.Context()
			messages := []Message{{Role: RoleUser, Content: "question"}}
			wantRequests := 1
			if tc.kind != 0 {
				main, err := p.Complete(ctx, messages, nil)
				if err != nil || main == nil || !main.ResponsesProjection.CanReuse() || main.ResponsesReplay == nil {
					t.Fatalf("main request did not produce accepted proof and replay: %v", err)
				}
				ctx = WithResponsesAuxiliary(ctx, main.ResponsesProjection, tc.kind)
				if tc.kind == ResponsesAuxiliarySuggestion {
					messages = append(messages, Message{Role: RoleAssistant, Content: main.Content, ResponsesReplay: main.ResponsesReplay})
				}
				messages = append(messages, Message{Role: RoleUser, Content: "auxiliary instruction", Ephemeral: true})
				wantRequests++
			}
			call := p.Complete
			if tc.stream {
				call = func(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
					return p.Stream(ctx, messages, tools, nil)
				}
			}
			got, err := call(ctx, messages, nil)
			if requests != wantRequests {
				t.Fatalf("requests: got %d, want %d", requests, wantRequests)
			}
			if tc.reject {
				if got != nil || !errors.Is(err, ErrResponsesAuxiliaryIncompatible) || strings.Contains(err.Error(), "private-opaque") {
					t.Fatalf("transformed terminal was not privately rejected: response=%v err=%v", got != nil, err)
				}
			} else if err != nil || got == nil || got.Content != "Checking" || got.ResponsesProjection.Valid() || got.ResponsesReplay != nil {
				t.Fatalf("untransformed or unguarded terminal was not accepted: response=%v err=%v", got != nil, err)
			}
		})
	}
}
