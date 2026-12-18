package models

import "testing"

const officialCodexEndpoint = "https://chatgpt.com/backend-api/codex"

func TestResponsesCapabilitiesCatalogModels(t *testing.T) {
	for _, group := range []struct {
		dynamic, replay bool
		ids             []string
	}{
		{false, false, []string{"gpt-5.6", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna"}},
		{false, true, []string{
			"gpt-6-astra", "gpt-6-astra-healthcare", "gpt-6-sol", "gpt-6-luna", "gpt-6-luna-healthcare",
			"gpt-6.1-sol", "gpt-6.1-sol-healthcare", "gpt-6.1-terra", "gpt-6.1-terra-healthcare",
		}},
		{true, true, []string{
			"gpt-6.2-sol", "gpt-6.2-sol-healthcare", "gpt-6.2-astra", "gpt-6.2-astra-healthcare",
			"gpt-6.3-astra", "gpt-6.3-astra-healthcare",
		}},
	} {
		for _, id := range group.ids {
			t.Run(id, func(t *testing.T) {
				if _, ok := Lookup(id); !ok {
					t.Errorf("catalog model %q is missing its limits", id)
				}
				if _, ok := LookupPrice(id); !ok {
					t.Errorf("catalog model %q is missing its price", id)
				}
				checkResponsesCapabilities(t, "codex", officialCodexEndpoint, id, group.dynamic, group.replay)
			})
		}
	}
}

func TestResponsesCapabilitiesGeneration(t *testing.T) {
	for _, tc := range []struct {
		model           string
		dynamic, replay bool
	}{
		{"gpt-4o", false, false},
		{"gpt-5.5", false, false},
		{"gpt-5.10-law", false, false},
		{"gpt-6", false, true},
		{"gpt-6.0-astra", false, true},
		{"gpt-6.1", false, true},
		{"gpt-6.1-terra-law", false, true},
		{"gpt-6.2", true, true},
		{"gpt-6.2-astra-law", true, true},
		{"gpt-6.2-terra", true, true},
		{"gpt-6.3-astra-preview", true, true},
		{"gpt-6.10-sol-2027-01-02", true, true},
		{"gpt-7", true, true},
		{"gpt-10.12-new-specialization", true, true},
		{"", false, false},
		{"fixture-model", false, false},
		{"gpt-latest", false, false},
		{"openai/gpt-6.2-sol", false, false},
		{"custom-gpt-6.2-sol", false, false},
		{"GPT-6.2-sol", false, false},
		{"gpt-6beta", false, false},
		{"gpt-6.2beta-sol", false, false},
		{"gpt-6.", false, false},
		{"gpt-6.-sol", false, false},
		{"gpt-6..2", false, false},
		{"gpt-6.2.1-sol", false, false},
		{"gpt-6.+2-sol", false, false},
		{"gpt-06.2-sol", false, false},
		{"gpt-6.02-sol", false, false},
		{"gpt-6.2-", false, false},
		{"gpt-6.2--sol", false, false},
		{"gpt-6.2-sol/other", false, false},
		{"gpt-6.2-sol ", false, false},
		{"gpt-6.2-sol\n", false, false},
		{"gpt-18446744073709551616-sol", false, false},
		{"gpt-6.18446744073709551616-sol", false, false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			checkResponsesCapabilities(t, "codex", officialCodexEndpoint, tc.model, tc.dynamic, tc.replay)
		})
	}
}

func TestResponsesCapabilitiesEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name, provider, endpoint string
		enabled                  bool
	}{
		{"official", "codex", officialCodexEndpoint, true},
		{"trailing slash", "codex", officialCodexEndpoint + "/", true},
		{"other provider type", "openai", officialCodexEndpoint, false},
		{"no effective endpoint", "codex", "", false},
		{"custom server", "codex", "https://proxy.example/backend-api/codex", false},
		{"other path", "codex", officialCodexEndpoint + "/other", false},
		{"unsecured server", "codex", "http://chatgpt.com/backend-api/codex", false},
		{"query", "codex", officialCodexEndpoint + "?proxy=true", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkResponsesCapabilities(t, tc.provider, tc.endpoint, "gpt-6.2-sol", tc.enabled, tc.enabled)
		})
	}
}

func checkResponsesCapabilities(t *testing.T, provider, endpoint, model string, wantDynamic, wantReplay bool) {
	t.Helper()
	dynamic, replay := DefaultResponsesCapabilities(provider, endpoint, model)
	if dynamic != wantDynamic || replay != wantReplay {
		t.Errorf("dynamic instructions, lossless replay = %t, %t; want %t, %t", dynamic, replay, wantDynamic, wantReplay)
	}
}
