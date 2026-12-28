package subagents

import (
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseReadsAllowSkills(t *testing.T) {
	cases := []struct {
		name    string
		header  string
		wantNil bool
		want    []string
	}{
		{"absent", "description: d", true, nil},
		{"null", "description: d\nallowskills: null", false, []string{}},
		{"empty value", "description: d\nallowskills:", false, []string{}},
		{"empty list", "description: d\nallowskills: []", false, []string{}},
		{"list", "description: d\nallowskills: [ui-review, a11y]", false, []string{"ui-review", "a11y"}},
		{"duplicates keep order", "description: d\nallowskills: [b, a, b]", false, []string{"b", "a"}},
		{"dots and colons", "description: d\nallowskills: [code.review, team:lint]", false, []string{"code.review", "team:lint"}},
		{"block list", "description: d\nallowskills:\n  - api-contract\n  - sql-review", false, []string{"api-contract", "sql-review"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "---\n" + tc.header + "\n---\nrole\n"
			def, err := Parse("/w/.coddy/agents/skills.md", []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantNil {
				if def.AllowSkills != nil {
					t.Fatalf("Allowskills = %#v, want nil for an absent key", def.AllowSkills)
				}
				return
			}
			if def.AllowSkills == nil {
				t.Fatalf("Allowskills = nil, want a non-nil list %v", tc.want)
			}
			if !slices.Equal(def.AllowSkills, tc.want) {
				t.Fatalf("Allowskills = %v, want %v", def.AllowSkills, tc.want)
			}
		})
	}
}

func TestParseRejectsMalformedAllowSkills(t *testing.T) {
	cases := map[string]string{
		"string instead of list":  "description: d\nallowskills: ui-review",
		"quoted null is a string": "description: d\nallowskills: \"null\"",
		"number":                  "description: d\nallowskills: 3",
		"mixed list":              "description: d\nallowskills: [ui-review, 7]",
		"null in list":            "description: d\nallowskills: [ui-review, null]",
		"csv string":              "description: d\nallowskills: ui-review, a11y",
		"empty name":              "description: d\nallowskills: [ui-review, \"\"]",
		"whitespace name":         "description: d\nallowskills: [ui-review, \"   \"]",
		"dot name":                "description: d\nallowskills: [\".\"]",
		"dotdot name":             "description: d\nallowskills: [\"..\"]",
		"mask":                    "description: d\nallowskills: [ui-*]",
		"path":                    "description: d\nallowskills: [skills/ui-review]",
		"windows path":            "description: d\nallowskills: [skills\\ui-review]",
		"leading slash":           "description: d\nallowskills: [/ui-review]",
	}
	for label, header := range cases {
		t.Run(label, func(t *testing.T) {
			src := "---\n" + header + "\n---\nrole\n"
			if _, err := Parse("/w/.coddy/agents/skills.md", []byte(src)); err == nil {
				t.Fatalf("%s: expected an error, not a parsed definition", label)
			}
		})
	}
}

func TestFrontmatterAllowSkillsNodeKeepsAbsentAndNullApart(t *testing.T) {
	var absent frontmatter
	if err := yaml.Unmarshal([]byte("description: d\n"), &absent); err != nil {
		t.Fatal(err)
	}
	if absent.AllowSkills.Kind != 0 {
		t.Fatalf("absent allowskills node Kind = %v, want 0", absent.AllowSkills.Kind)
	}
	var null frontmatter
	if err := yaml.Unmarshal([]byte("description: d\nallowskills: null\n"), &null); err != nil {
		t.Fatal(err)
	}
	if null.AllowSkills.Kind != yaml.ScalarNode || null.AllowSkills.Tag != "!!null" {
		t.Fatalf("null allowskills node = Kind %v Tag %q, want a !!null scalar", null.AllowSkills.Kind, null.AllowSkills.Tag)
	}
}

func TestNormalizeSkillNamesTrimsAndKeepsOrder(t *testing.T) {
	got, err := NormalizeSkillNames([]string{" ui-review ", "a11y", "ui-review", "api-contract", "code.review", "team:lint"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ui-review", "a11y", "api-contract", "code.review", "team:lint"}
	if !slices.Equal(got, want) {
		t.Fatalf("NormalizeSkillNames = %v, want %v", got, want)
	}
	if got, err := NormalizeSkillNames(nil); err != nil || got != nil {
		t.Fatalf("nil list = %v, %v; want nil, nil", got, err)
	}
	if got, err := NormalizeSkillNames([]string{}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty list = %#v, %v; want a non-nil empty slice", got, err)
	}
}

func TestEffectiveSkillsPrefersRequestedAndKeepsNilVsEmpty(t *testing.T) {
	cases := []struct {
		name      string
		defined   []string
		requested []string
		want      []string
	}{
		{"both unset", nil, nil, nil},
		{"definition list only", []string{"ui-review", "a11y"}, nil, []string{"ui-review", "a11y"}},
		{"request replaces definition", []string{"ui-review", "a11y"}, []string{"api-contract"}, []string{"api-contract"}},
		{"empty request overrides definition", []string{"ui-review"}, []string{}, []string{}},
		{"definition none only", []string{}, nil, []string{}},
		{"request overrides definition none", []string{}, []string{"infra-review"}, []string{"infra-review"}},
		{"empty request overrides definition none", []string{}, []string{}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EffectiveSkills(tc.defined, tc.requested)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("EffectiveSkills = %#v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("EffectiveSkills = nil, want a non-nil list %v", tc.want)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("EffectiveSkills = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEffectiveSkillsReturnsACopy(t *testing.T) {
	defined := []string{"ui-review"}
	requested := []string{"api-contract"}
	got := EffectiveSkills(defined, requested)
	got[0] = "changed"
	if requested[0] != "api-contract" {
		t.Fatalf("requested was mutated: %v", requested)
	}
	got = EffectiveSkills(defined, nil)
	got[0] = "changed"
	if defined[0] != "ui-review" {
		t.Fatalf("definition was mutated: %v", defined)
	}
}
