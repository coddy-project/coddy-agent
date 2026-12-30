package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"
)

func BenchmarkResponsesStreamDeltas(b *testing.B) {
	const count = 4096
	const delta = `data: {"type":"response.output_text.delta","output_index":0,"delta":"abcdefgh"}` + "\n\n"
	body := strings.Repeat(delta, count) + "data: " + replayCompleted("") + "\n\n"
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		decoder := ssestream.NewDecoder(&http.Response{Body: io.NopCloser(strings.NewReader(body))})
		stream := ssestream.NewStream[responses.ResponseStreamEventUnion](decoder, nil)
		resp, err := consumeResponsesStream(b.Context(), stream, nil, "fixture", nil)
		if closeErr := stream.Close(); closeErr != nil {
			b.Fatal(closeErr)
		}
		if err != nil || resp == nil || len(resp.Content) != count*8 {
			b.Fatalf("incomplete stream: %v", err)
		}
	}
}

func BenchmarkACPRouterUpdate(b *testing.B) {
	const line = routedUpdate + "\n"
	const batch = 32
	p, sink := routerProcess()
	for _, name := range []string{"core", "cursor"} {
		b.Run(name, func(b *testing.B) {
			p.spec.cursor = name == "cursor"
			input := strings.Repeat(line, batch)
			var source strings.Reader
			source.Reset(input)
			router := acpRouter{r: &source, p: p}
			buf := make([]byte, len(input))
			b.ReportAllocs()
			b.SetBytes(int64(len(input)))
			for b.Loop() {
				source.Reset(input)
				if _, err := io.ReadFull(&router, buf); err != nil {
					b.Fatal(err)
				}
				if events := sink.drain(); len(events) != batch {
					b.Fatalf("routed %d events, want %d", len(events), batch)
				}
			}
			b.ReportMetric(batch, "updates/op")
		})
	}
}

func BenchmarkResponsesHistory(b *testing.B) {
	for _, turns := range []int{16, 128} {
		opts := responsesWireOptions{losslessReplay: true, scope: "benchmark"}
		var history []Message
		raw := []json.RawMessage{json.RawMessage(replayTextItem), json.RawMessage(strings.Replace(replayThinkItem, "fixture-opaque", strings.Repeat("a", 2048), 1))}
		var stored int
		for range turns {
			history = append(history, Message{Role: RoleUser, Content: "next"})
			_, request := buildResponsesRequest("fixture", "low", nil, history, nil, opts)
			replay := request.seal(raw, &Response{Content: "Checking"})
			data, err := json.Marshal(replay)
			if err != nil || replay == nil {
				b.Fatal("seal replay", err)
			}
			stored += len(data)
			history = append(history, Message{Role: RoleAssistant, Content: "Checking", ResponsesReplay: replay})
		}
		for _, enabled := range []bool{false, true} {
			b.Run(fmt.Sprintf("turns=%d/replay=%t", turns, enabled), func(b *testing.B) {
				opts.losslessReplay = enabled
				b.ReportAllocs()
				for b.Loop() {
					params, _ := buildResponsesRequest("fixture", "low", nil, history, nil, opts)
					if enabled && len(params.Input.OfInputItemList) != 3*turns {
						b.Fatal("missing replay items")
					}
					if _, err := json.Marshal(params); err != nil {
						b.Fatal(err)
					}
				}
				if enabled {
					b.ReportMetric(float64(stored), "replay-bytes/session")
				}
			})
		}
	}
}

func benchmarkReplayOutput() []json.RawMessage {
	return []json.RawMessage{json.RawMessage(replayTextItem), json.RawMessage(strings.Replace(replayThinkItem, "fixture-opaque", strings.Repeat("a", 2048), 1))}
}

func benchmarkReplayColdLoad(b *testing.B, request responsesReplayRequest) {
	b.Helper()
	replay := request.seal(benchmarkReplayOutput(), &Response{Content: "Checking"})
	if replay == nil {
		b.Fatal("missing sealed record")
	}
	wire, err := json.Marshal(replay)
	if err != nil {
		b.Fatal(err)
	}
	row := Message{Role: RoleAssistant, Content: "Checking"}
	b.SetBytes(int64(len(wire)))
	b.ReportAllocs()
	for b.Loop() {
		var loaded ResponsesReplay
		if err := json.Unmarshal(wire, &loaded); err != nil || !loaded.MatchesMessage(row) {
			b.Fatalf("cold record did not load: %v", err)
		}
	}
}

func BenchmarkResponsesReplayColdV2(b *testing.B) {
	opts := responsesWireOptions{losslessReplay: true, scope: "benchmark"}
	_, request := buildResponsesRequest("fixture", "low", nil, nil, nil, opts)
	benchmarkReplayColdLoad(b, request)
}

func BenchmarkResponsesReplayColdV3(b *testing.B) {
	opts := responsesWireOptions{losslessReplay: true, scope: "benchmark", project: true}
	_, request := buildResponsesRequest("fixture", "low", nil, []Message{appendRuntimeTail(ResponsesRuntimeState{}, "")}, nil, opts)
	if request.runtimeBefore == "" {
		b.Fatal("missing runtime update")
	}
	benchmarkReplayColdLoad(b, request)
}

func BenchmarkResponsesRuntimeHistory(b *testing.B) {
	for _, turns := range []int{16, 128} {
		b.Run(fmt.Sprintf("turns=%d", turns), func(b *testing.B) {
			opts := responsesWireOptions{losslessReplay: true, scope: "benchmark", project: true}
			raw := benchmarkReplayOutput()
			var state ResponsesRuntimeState
			var history []Message
			for turn := range turns {
				state.Todo = ResponsesRuntimeTodo{Revision: fmt.Sprint(turn), Pending: 1}
				history = append(history, Message{Role: RoleUser, Content: "next"}, appendRuntimeTail(state, ""))
				_, request := buildResponsesRequest("fixture", "low", nil, history, nil, opts)
				replay := request.seal(raw, &Response{Content: "Checking"})
				if replay == nil || request.runtimeBefore == "" {
					b.Fatal("missing sealed runtime update")
				}
				history[len(history)-1] = Message{Role: RoleAssistant, Content: "Checking", ResponsesReplay: replay}
			}
			history = append(history, appendRuntimeTail(state, ""))
			b.ReportAllocs()
			for b.Loop() {
				params, request := buildResponsesRequest("fixture", "low", nil, history, nil, opts)
				if len(params.Input.OfInputItemList) != 4*turns || request.runtimeBefore != "" || len(request.projection.data.checkpoints) != 4*turns+1 {
					b.Fatal("missing runtime replay items or checkpoints")
				}
				if _, err := json.Marshal(params); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCodexUltraEffort(b *testing.B) {
	p := &codexProvider{reasoningEffort: "ultra", ultraEffort: "xhigh"}
	tools := []ToolDefinition{{Name: "spawn_agent"}}
	b.ReportAllocs()
	for b.Loop() {
		p.requestEffort(tools)
	}
}

func BenchmarkCodexPersistentHistory(b *testing.B) {
	for _, effort := range []string{"high", "persistent"} {
		b.Run(effort, func(b *testing.B) {
			p := &codexProvider{model: "fixture", reasoningEffort: effort}
			now := time.Unix(0, 0)
			history := make([]Message, 128)
			for i := range history {
				history[i] = Message{Role: RoleUser, Content: "next"}
				if effort == "persistent" {
					history[i].CodexTime = &CodexTime{Now: now.Add(time.Duration(i) * time.Minute), Deadline: now.Add(24 * time.Hour)}
				}
			}
			b.ReportAllocs()
			var size int
			for b.Loop() {
				params, _ := p.buildRequest(b.Context(), history, nil, "benchmark")
				data, err := json.Marshal(params)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size), "wire-bytes/request")
		})
	}
}
func BenchmarkProviderDispatch(b *testing.B) {
	req, err := http.NewRequestWithContext(b.Context(), http.MethodGet, "https://example.org/v1/models", nil)
	if err != nil {
		b.Fatal(err)
	}
	reply := &http.Response{StatusCode: 200, Body: http.NoBody}
	tr := httpTraceTransport{inner: diagnosticRoundTripFunc(func(*http.Request) (*http.Response, error) { return reply, nil })}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := tr.RoundTrip(req); err != nil {
			b.Fatal(err)
		}
	}
}
