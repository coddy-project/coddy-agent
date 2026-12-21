package session

import (
	"strings"
	"testing"
)

func TestPromptPreviewNestedInternals(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"nested same tag", `before <coddy_attachment>outer <coddy_attachment>inner</coddy_attachment> secret</coddy_attachment> after`, "before   after"},
		{"nested incomplete", `before <coddy_attachment>outer <coddy_attachment>inner</coddy_attachment> secret`, "before"},
		{"nested other tag", `before <coddy_attachment><coddy_ext_context>inner</coddy_ext_context> secret</coddy_attachment> after`, "before   after"},
		{"cdata", `hello <coddy_attachment path="/secret"><![CDATA[</coddy_attachment> secret]]></coddy_attachment> world`, "hello   world"},
		{"unicode limit", strings.Repeat("😀", 161), strings.Repeat("😀", 159) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := promptPreviewText(tt.input); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
