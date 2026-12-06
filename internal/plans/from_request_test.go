package plans

import (
	"slices"
	"strings"
	"testing"
)

func TestSlugFromName(t *testing.T) {
	if got := SlugFromName("Refactor Tabs!", ""); got != "refactor-tabs" {
		t.Fatalf("got %q", got)
	}
	if got := SlugFromName("", ""); got != "plan" {
		t.Fatalf("empty → %q", got)
	}
	if got := SlugFromName("!!!", "agent-plan"); got != "agent-plan" {
		t.Fatalf("fallback → %q", got)
	}
	if got := SlugFromName("!!!", "Not Valid!"); got != "plan" {
		t.Fatalf("bad fallback → %q", got)
	}
}

func TestFormatMarkdown(t *testing.T) {
	md := FormatMarkdown("Ship", "Do things", "Body here", []TodoItem{
		{Content: "One", Status: "pending"},
		{Content: "  ", Status: "pending"},
	})
	for _, want := range []string{"name: Ship", "overview: Do things", "content: One", "Body here"} {
		if !strings.Contains(md, want) {
			t.Fatalf("missing %q in:\n%s", want, md)
		}
	}
	if strings.Contains(md, "content:   ") {
		t.Fatalf("blank todo leaked:\n%s", md)
	}
}

// What an agent names its plan and its steps is free text: the file reads
// back as that text, whatever YAML would make of it bare (a number, a
// boolean, a list item, a mapping, a comment).
func TestFormatMarkdownReadsBackWhatTheAgentWrote(t *testing.T) {
	md := FormatMarkdown("true", "why: because #1", "", []TodoItem{
		{Content: "123"},
		{Content: "- remove the flag", Status: "completed"},
		{Content: "true"},
		{Content: "key: value # note", Status: " in_progress "},
		{Content: "  "},
	})
	doc, err := Parse("plan", md)
	if err != nil {
		t.Fatalf("the plan does not parse: %v\n%s", err, md)
	}
	if doc.Name != "true" || doc.Overview != "why: because #1" || doc.Body != "true" {
		t.Fatalf("name %q, overview %q, body %q\n%s", doc.Name, doc.Overview, doc.Body, md)
	}
	want := []TodoItem{
		{Content: "123", Status: "pending"},
		{Content: "- remove the flag", Status: "completed"},
		{Content: "true", Status: "pending"},
		{Content: "key: value # note", Status: "in_progress"},
	}
	if !slices.Equal(doc.Todos, want) {
		t.Fatalf("todos = %+v, want %+v\n%s", doc.Todos, want, md)
	}
}

// A plan with no name and no text still is a plan file: the default name,
// which is its body too, and no todos key.
func TestFormatMarkdownFillsWhatTheAgentLeftOut(t *testing.T) {
	md := FormatMarkdown("  ", "", "", nil)
	doc, err := Parse("plan", md)
	if err != nil {
		t.Fatalf("the plan does not parse: %v\n%s", err, md)
	}
	if doc.Name != "Plan" || doc.Body != "Plan" || len(doc.Todos) != 0 || strings.Contains(md, "todos") {
		t.Fatalf("doc = %+v\n%s", doc, md)
	}
}
