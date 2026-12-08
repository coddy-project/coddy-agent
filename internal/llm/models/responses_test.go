package models

import "testing"

func TestVerifiedResponsesCapabilities(t *testing.T) {
	const official = "https://chatgpt.com/backend-api/codex"
	const verifiedModel = "gpt-6.2-sol"
	for _, tc := range []struct {
		name, provider, url, model string
		want                       bool
	}{
		{"verified", "codex", official, verifiedModel, true},
		{"base with trailing slash", "codex", official + "/", verifiedModel, true},
		{"other provider type", "openai", official, verifiedModel, false},
		{"no effective endpoint", "codex", "", verifiedModel, false},
		{"custom server", "codex", "https://proxy.example/backend-api/codex", verifiedModel, false},
		{"other path", "codex", official + "/other", verifiedModel, false},
		{"other model", "codex", official, "gpt-6.2-terra", false},
		{"model alias", "codex", official, "gpt-6.2-sol-latest", false},
		{"unsecured server", "codex", "http://chatgpt.com/backend-api/codex", verifiedModel, false},
		{"query", "codex", official + "?proxy=true", verifiedModel, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dynamic, replay := VerifiedResponsesCapabilities(tc.provider, tc.url, tc.model)
			if dynamic != tc.want || replay != tc.want {
				t.Errorf("dynamic instructions, lossless replay = %t, %t; want %t, %t", dynamic, replay, tc.want, tc.want)
			}
		})
	}
}
