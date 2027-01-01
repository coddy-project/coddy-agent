package tooling

import (
	"strings"
	"unicode"
)

// TaskDescriptionSchema describes the optional display title for a tool launch.
func TaskDescriptionSchema(before string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": "Short task title in the user's language (3-5 words), before " + before + ".",
	}
}

// TaskDescription turns a display title into plain single-line text.
// An empty result lets the caller keep its existing fallback.
func TaskDescription(description string) string {
	return strings.Join(strings.FieldsFunc(description, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}), " ")
}
