package models

import "strings"

// VerifiedResponsesCapabilities returns curated defaults for an exact deployment.
// Callers must pass the effective endpoint and only consult this catalog after
// selecting the Responses wire. Unknown deployments get neither capability.
func VerifiedResponsesCapabilities(providerType, endpoint, model string) (dynamicInstructions, losslessReplay bool) {
	if providerType == "codex" &&
		strings.TrimRight(endpoint, "/") == "https://chatgpt.com/backend-api/codex" &&
		model == "gpt-6.2-sol" {
		return true, true
	}
	return false, false
}
