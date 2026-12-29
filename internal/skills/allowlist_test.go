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
		if got := FilterAllowed(catalog, strings.Fields(names)); !slices.Equal(got, want) {
			t.Errorf("filter %q: got %v, want %v", names, got, want)
		}
	}
}
