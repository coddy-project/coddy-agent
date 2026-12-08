package models

import "strings"

// VerifiedResponsesCapabilities returns curated defaults for an exact deployment.
// Callers must pass the effective endpoint and only consult this catalog after
// selecting the Responses wire. Unknown deployments get neither capability.
func VerifiedResponsesCapabilities(providerType, endpoint, model string) (dynamicInstructions, losslessReplay bool) {
	if providerType != "codex" || strings.TrimRight(endpoint, "/") != "https://chatgpt.com/backend-api/codex" {
		return false, false
	}
	// Sol and Astra were tested live. The specialized variants follow the documented GPT-6.2 behavior.
	switch model {
	case "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.2-sol-healthcare", "gpt-6.2-astra-healthcare", "gpt-6.2-astra-law":
		return true, true
	default:
		return false, false
	}
}
