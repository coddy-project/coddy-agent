package llm

import (
	"io"
	"strings"
	"testing"
)

func BenchmarkACPRouterUpdate(b *testing.B) {
	const line = routedUpdate + "\n"
	const batch = 32
	p, sink := routerProcess()
	for _, name := range []string{"core", "extension"} {
		b.Run(name, func(b *testing.B) {
			p.extensions = nil
			if name == "extension" {
				p.extensions = []ACPClientExtension{routerTestExtension{}}
			}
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
