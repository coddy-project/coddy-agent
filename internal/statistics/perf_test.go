package statistics

import "testing"

func BenchmarkCatalogPrice(b *testing.B) {
	for _, model := range []string{"gpt-5", "claude-haiku-5-5"} {
		b.Run(model, func(b *testing.B) {
			e := Event{Provider: "account", Model: model, Input: Int(150000), Cached: Int(140000), Output: Int(2000)}
			for b.Loop() {
				e.CostUSD = nil
				ApplyPrice(&e, nil)
			}
		})
	}
}
