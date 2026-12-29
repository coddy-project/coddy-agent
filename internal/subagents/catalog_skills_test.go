package subagents

import (
	"encoding/json"
	"testing"
)

func TestCatalogSkillLimits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scope  Scope
		skills []string
		want   string
	}{
		{"all", ScopeUser, nil, ""},
		{"none", ScopeUser, []string{}, "[]"},
		{"only", ScopeUser, []string{"api-contract", "sql-review"}, `["api-contract","sql-review"]`},
		{"unapproved", ScopeProject, []string{"private-skill"}, `["private-skill"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Definition{Name: "reviewer", Scope: tc.scope}
			catalog := func() []CatalogEntry { return BuildCatalog([]*Definition{d}, "ask", "", nil) }
			before := PromptBlock(catalog())
			d.Skills = tc.skills
			d.DisallowedSkills = []string{"blocked"}
			rows := catalog()
			d.DisallowedSkills[0] = "changed"
			if PromptBlock(rows) != before {
				t.Fatal("skill limits changed the parent prompt")
			}
			if len(d.Skills) > 0 {
				d.Skills[0] = "changed"
			}
			data, err := json.Marshal(rows[0])
			if err != nil {
				t.Fatal(err)
			}
			var entry map[string]json.RawMessage
			if err := json.Unmarshal(data, &entry); err != nil {
				t.Fatal(err)
			}
			if got := string(entry["disallowed_skills"]); got != `["blocked"]` {
				t.Errorf("disallowed_skills = %s", got)
			}
			if got := string(entry["skills"]); got != tc.want {
				t.Errorf("skills = %q, want %q", got, tc.want)
			}
		})
	}
}
