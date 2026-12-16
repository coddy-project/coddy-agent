package decisioncatalog

import "testing"

func TestLookup(t *testing.T) {
	for _, tc := range []struct {
		provider, base, model, api string
		only                       bool
	}{
		{"openai", "", "gpt-6-luna", "decisions", false},
		{"openai", "https://api.openai.com/v1/", "gpt-6-luna", "decisions", false},
		{"openai", "https://api.openai.com.evil.example/v1", "gpt-6-luna", "", false},
		{"openai", "https://api.openai.com/private/v1", "gpt-6-luna", "", false},
		{"openai", "https://api.openai.com/v1?foo=bar", "gpt-6-luna", "", false},
		{"openai", "http://api.openai.com/v1", "gpt-6-luna", "", false},
		{"openai", "https://openrouter.ai/api/v1", "cloudflare/clef-flash", "systemone", true},
		{"openai", "https://openrouter.ai/api/v1", "gpt-6-luna", "", false},
		{"openai", "https://api.melious.ai/v1", "clef-flash", "systemone", true},
		{"openai", "https://api.neuraldeep.tech/v1", "clef-flash", "systemone", true},
		{"neuraldeep", "", "frida-decisions", "systemone", true},
		{"neuraldeep", "", "clef-flash", "systemone", true},
		{"openai", "", "clef-flash", "", false},
		{"opencode", "", "jev-1.14", "systemone", true},
		{"opencode", "", "jev-1.13-free", "", false},
		{"opencode", "https://opencode.ai/inference/v1", "jev-1.13-free", "systemone", true},
		{"opencode", "https://opencode.ai/zen/v1", "jev-1.13-free", "systemone", true},
		{"anthropic", "https://openrouter.ai/api/v1", "cloudflare/clef-flash", "", false},
	} {
		if api, only := Lookup(tc.provider, tc.base, tc.model); api != tc.api || only != tc.only {
			t.Errorf("Lookup(%q, %q, %q) = %q, %v; want %q, %v", tc.provider, tc.base, tc.model, api, only, tc.api, tc.only)
		}
	}
}
