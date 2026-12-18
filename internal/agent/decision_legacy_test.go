package agent

import (
	"net/http"
	"strings"
	"testing"
)

func TestDecisionLegacyAmbiguousAnswerFailsClosedInBypass(t *testing.T) {
	for _, body := range []string{
		`{"answers":{"safety":"unsafe","safety":"safe"}}`,
		`{"answers":{"safety":{"choice":"safe","probabilities":{"unsafe":null}}}}`,
		`{"state_truncated":true,"state_truncated":false,"answers":{"safety":"safe"}}`,
		`{"answers":{"safety":{"type":"refusal","choice":"safe"}}}`,
	} {
		t.Run(body, func(t *testing.T) {
			stand := newDecisionsStand(t, decisionResponse{status: http.StatusOK, body: body})
			ag, st, dir := newDecisionsAgent(t, true)
			res := runCommandToolCall(t, ag, st, dir, "echo legacy-bypass-marker", false)
			if !strings.HasPrefix(res, commandNotExecutedPrefix) || strings.Contains(res, "legacy-bypass-marker") {
				t.Fatalf("command was not blocked: %q", res)
			}
			if stand.calls.Load() != 1 {
				t.Fatalf("calls=%d", stand.calls.Load())
			}
		})
	}
}
