//go:build cli

package tui

import (
	"strings"
	"testing"
)

func TestMarkdownBareURLsAreClickable(t *testing.T) {
	const url = "https://example.com/docs"
	md := NewMarkdown("See ("+url+"), and `https://example.com/code`.", 0, 0, MarkdownTheme{
		Hyperlink: func(text, target string) string {
			return "\x1b]8;;" + target + "\x07" + text + "\x1b]8;;\x07"
		},
	})

	got := strings.Join(md.Render(120), "\n")
	if !strings.Contains(got, "\x1b]8;;"+url+"\x07") {
		t.Fatalf("bare URL was not emitted as an OSC 8 hyperlink: %q", got)
	}
	if !strings.Contains(got, "\x1b]8;;\x07), and ") {
		t.Fatalf("punctuation around the URL was not kept outside the link: %q", got)
	}
	if strings.Contains(got, "\x1b]8;;https://example.com/code") {
		t.Fatalf("URL inside inline code became a hyperlink: %q", got)
	}
}
