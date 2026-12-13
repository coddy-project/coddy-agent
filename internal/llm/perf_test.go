package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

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
