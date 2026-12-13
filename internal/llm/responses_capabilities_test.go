package llm

import (
	"net/http"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestEffectiveResponsesCapabilitiesOverrides(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		name, model     string
		dynamic, replay *bool
		want            responsesCapabilities
	}{
		{"disable dynamic instructions", "gpt-6.2-astra", &off, nil, responsesCapabilities{losslessReplay: true}},
		{"disable lossless replay", "gpt-6.2-astra", nil, &off, responsesCapabilities{dynamicInstructions: true}},
		{"enable dynamic instructions", "fixture-model", &on, nil, responsesCapabilities{dynamicInstructions: true}},
		{"enable lossless replay", "fixture-model", nil, &on, responsesCapabilities{losslessReplay: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := ProviderInput{Type: "codex", Model: tc.model, Responses: config.ResponsesModelOptions{
				DynamicInstructions: tc.dynamic,
				LosslessReplay:      tc.replay,
			}}
			if got := effectiveResponsesCapabilities(in, "https://chatgpt.com/backend-api/codex"); got != tc.want {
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
