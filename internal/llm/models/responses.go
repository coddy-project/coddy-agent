package models

import (
	"regexp"
	"strconv"
	"strings"
)

var gptGeneration = regexp.MustCompile(`^gpt-([1-9][0-9]*)(?:\.(0|[1-9][0-9]*))?(?:-[a-z0-9]+)*$`)

// DefaultResponsesCapabilities selects defaults by GPT generation on the
// official Codex backend. Callers must pass the effective endpoint and select
// the Responses wire first. These defaults do not verify model support.
func DefaultResponsesCapabilities(providerType, endpoint, model string) (dynamicInstructions, losslessReplay bool) {
	if providerType != "codex" || strings.TrimRight(endpoint, "/") != "https://chatgpt.com/backend-api/codex" {
		return false, false
	}
	generation := gptGeneration.FindStringSubmatch(model)
	if generation == nil {
		return false, false
	}
	major, err := strconv.ParseUint(generation[1], 10, 64)
	if err != nil {
		return false, false
	}
	var minor uint64
	if generation[2] != "" {
		minor, err = strconv.ParseUint(generation[2], 10, 64)
		if err != nil {
			return false, false
		}
	}
	// OpenAI documents that top-level instructions follow input starting at GPT-6.2.
	return major > 6 || (major == 6 && minor >= 2), major >= 6
}
