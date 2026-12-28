package subagents

import (
	"encoding/json"
	"testing"
)

func TestCatalogDefaultSkills(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scope  Scope
		skills []string
		want   string
	}{
		{"all", ScopeUser, nil, ""},
		{"none", ScopeUser, []string{}, "[]"},
		{"only", ScopeUser, []string{"api-contract", "sql-review"}, `["api-contract","sql-review"]`},
		{"unapproved", ScopeProject, []string{"private-skill"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Definition{Name: "reviewer", Scope: tc.scope}
			catalog := func() []CatalogEntry { return BuildCatalog([]*Definition{d}, "ask", "", nil) }
			before := PromptBlock(catalog())
			d.AllowSkills = tc.skills
			rows := catalog()
			if PromptBlock(rows) != before {
				t.Fatal("skill defaults changed the parent prompt")
			}
			if len(d.AllowSkills) > 0 {
				d.AllowSkills[0] = "changed"
			}
			data, err := json.Marshal(rows[0])
			if err != nil {
				t.Fatal(err)
			}
			var entry map[string]json.RawMessage
			if err := json.Unmarshal(data, &entry); err != nil {
				t.Fatal(err)
			}
			if got := string(entry["allowskills"]); got != tc.want {
				t.Errorf("allowskills = %q, want %q", got, tc.want)
			}
		})
	}
}
