package skills

import (
	"slices"
	"strings"
	"testing"
)

func TestFilterAllowedPreservesCatalogPrecedence(t *testing.T) {
	catalog := []*Skill{{FilePath: "first/check/SKILL.md"}, nil, {FilePath: "hidden.md"}, {FilePath: "second/check.md"}, {FilePath: "lint.md"}}
	want := []*Skill{catalog[0], catalog[3], catalog[4]}
	for _, names := range []string{"lint check", "a b c d e f g h i j k l m n o p lint check"} {
		if got := (Policy{}).Narrow(strings.Fields(names), nil).Filter(catalog); !slices.Equal(got, want) {
			t.Errorf("filter %q: got %v, want %v", names, got, want)
		}
	}
}

func TestPolicyOnlyNarrows(t *testing.T) {
	root := Policy{}
	parent := root.Narrow(nil, []string{"private"})
	child := parent.Narrow(nil, []string{"blocked"})
	names := []string{"check", "private", "blocked", "deploy"}
	selected := child.Narrow(names, []string{"deploy"})
	names[0] = "changed"
	if !selected.allows("check") || selected.allows("other") || selected.allows("private") || selected.allows("blocked") || selected.allows("deploy") {
		t.Fatal("a selection must respect all inherited denials and its own")
	}
	if parent.allows(" private ") || selected.allows("check ") {
		t.Fatal("whitespace must neither bypass a denial nor expand a grant")
	}
	if !root.allows("private") || !parent.allows("blocked") || !child.allows("deploy") {
		t.Fatal("narrowing modified a parent policy")
	}
	for _, p := range []Policy{root.Narrow([]string{}, nil), selected.Narrow([]string{"private"}, nil), selected.Narrow(nil, []string{"check"})} {
		if !p.Empty() || !p.Narrow([]string{"check"}, nil).Empty() {
			t.Fatal("an empty intersection must stay closed")
		}
	}
}
