//go:build cli

package cli

import (
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func TestCompletionProviderMatchesSlashSubstring(t *testing.T) {
	a := newManagedTestApp(t)
	a.refreshServerCommands([]acp.AvailableCommand{
		{Name: "/rpa-init"}, {Name: "init-db"}, {Name: "init"},
		{Name: "other", Description: "Initialize"}, {Name: "gin"},
	})
	p := newCompletionProvider(a.slashCatalog, nil, true)
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"/ini", []string{"init-db", "init", "rpa-init"}},
		{"/INIT", []string{"init", "init-db", "rpa-init"}},
		{"/gin", []string{"gin", "login"}},
	} {
		var names []string
		for _, item := range p.Suggestions([]string{tc.query}, 0, len(tc.query), false) {
			names = append(names, item.Value)
		}
		if !slices.Equal(names, tc.want) {
			t.Errorf("%q: %v, want %v", tc.query, names, tc.want)
		}
	}
	if got := p.Suggestions([]string{"", "/ini"}, 1, 4, false); len(got) != 0 {
		t.Errorf("second line: %v", got)
	}
}
