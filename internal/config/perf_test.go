package config

import "testing"

func BenchmarkProviderLiteralKey(b *testing.B) {
	p := ProviderConfig{Name: "work", Type: "openai", APIKey: "synthetic-key"}
	for b.Loop() {
		_ = p.EffectiveAPIKey()
	}
}
