package llm

import (
	"net/http"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestEffectiveResponsesCapabilitiesOverrides(t *testing.T) {
	const official = "https://chatgpt.com/backend-api/codex"
	const custom = "https://proxy.example/backend-api/codex"
	on, off := true, false
	for _, tc := range []struct {
		name, model, endpoint string
		dynamic, replay       *bool
		want                  responsesCapabilities
	}{
		{"disable dynamic instructions", "gpt-6.2-astra", official, &off, nil, responsesCapabilities{losslessReplay: true}},
		{"disable lossless replay", "gpt-6.2-astra", official, nil, &off, responsesCapabilities{dynamicInstructions: true}},
		{"disable both on future model", "gpt-10.12-law", official, &off, &off, responsesCapabilities{}},
		{"disable static replay on specialized variant", "gpt-6.1-terra-healthcare", official, nil, &off, responsesCapabilities{}},
		{"override static instructions on specialized variant", "gpt-6.1-terra-healthcare", official, &on, nil, responsesCapabilities{dynamicInstructions: true, losslessReplay: true}},
		{"enable dynamic instructions", "fixture-model", official, &on, nil, responsesCapabilities{dynamicInstructions: true}},
		{"enable lossless replay", "fixture-model", official, nil, &on, responsesCapabilities{losslessReplay: true}},
		{"enable replay on legacy model", "gpt-5.6-sol", official, nil, &on, responsesCapabilities{losslessReplay: true}},
		{"custom server without overrides", "gpt-6.2-astra", custom, nil, nil, responsesCapabilities{}},
		{"custom server with replay override", "gpt-6.2-astra", custom, nil, &on, responsesCapabilities{losslessReplay: true}},
		{"custom server with instructions override", "gpt-6.2-astra", custom, &on, &off, responsesCapabilities{dynamicInstructions: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := ProviderInput{Type: "codex", Model: tc.model, Responses: config.ResponsesModelOptions{
				DynamicInstructions: tc.dynamic,
				LosslessReplay:      tc.replay,
			}}
			if got := effectiveResponsesCapabilities(in, tc.endpoint); got != tc.want {
				t.Errorf("effective capabilities = %+v; want %+v", got, tc.want)
			}
		})
	}
}

func TestResponsesGuardClosesIdleConnections(t *testing.T) {
	inner := &diagnosticIdleTransport{}
	responsesGuardRedirect(&http.Client{Transport: inner}, true).CloseIdleConnections()
	if !inner.closed {
		t.Fatal("redirect guard hid idle connection cleanup")
	}
}
