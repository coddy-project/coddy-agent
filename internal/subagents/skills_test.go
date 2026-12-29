package subagents

import (
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseReadsSkills(t *testing.T) {
	cases := []struct {
		name    string
		header  string
		wantNil bool
		want    []string
	}{
		{"absent", "description: d", true, nil},
		{"null", "description: d\nskills: null", false, []string{}},
		{"empty value", "description: d\nskills:", false, []string{}},
		{"empty list", "description: d\nskills: []", false, []string{}},
		{"list", "description: d\nskills: [ui-review, a11y]", false, []string{"ui-review", "a11y"}},
		{"duplicates keep order", "description: d\nskills: [b, a, b]", false, []string{"b", "a"}},
		{"dots and colons", "description: d\nskills: [code.review, team:lint]", false, []string{"code.review", "team:lint"}},
		{"block list", "description: d\nskills:\n  - api-contract\n  - sql-review", false, []string{"api-contract", "sql-review"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "---\n" + tc.header + "\n---\nrole\n"
			def, err := Parse("/w/.coddy/agents/skills.md", []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantNil {
				if def.Skills != nil {
					t.Fatalf("Skills = %#v, want nil for an absent key", def.Skills)
				}
				return
			}
			if def.Skills == nil {
				t.Fatalf("Skills = nil, want a non-nil list %v", tc.want)
			}
			if !slices.Equal(def.Skills, tc.want) {
				t.Fatalf("Skills = %v, want %v", def.Skills, tc.want)
			}
		})
	}
}

func TestParseRejectsMalformedSkills(t *testing.T) {
	cases := map[string]string{
		"invalid denial":          "description: d\ndisallowed_skills: [review, false]",
		"invalid denied path":     "description: d\ndisallowed_skills: [/review]",
		"string instead of list":  "description: d\nskills: ui-review",
		"quoted null is a string": "description: d\nskills: \"null\"",
		"number":                  "description: d\nskills: 3",
		"mixed list":              "description: d\nskills: [ui-review, 7]",
		"null in list":            "description: d\nskills: [ui-review, null]",
		"csv string":              "description: d\nskills: ui-review, a11y",
		"empty name":              "description: d\nskills: [ui-review, \"\"]",
		"whitespace name":         "description: d\nskills: [ui-review, \"   \"]",
		"dot name":                "description: d\nskills: [\".\"]",
		"dotdot name":             "description: d\nskills: [\"..\"]",
		"mask":                    "description: d\nskills: [ui-*]",
		"path":                    "description: d\nskills: [skills/ui-review]",
		"windows path":            "description: d\nskills: [skills\\ui-review]",
		"leading slash":           "description: d\nskills: [/ui-review]",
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

func TestFrontmatterSkillsNodeKeepsAbsentAndNullApart(t *testing.T) {
	var absent frontmatter
	if err := yaml.Unmarshal([]byte("description: d\n"), &absent); err != nil {
		t.Fatal(err)
	}
	if absent.Skills.Kind != 0 {
		t.Fatalf("absent skills node Kind = %v, want 0", absent.Skills.Kind)
	}
	var null frontmatter
	if err := yaml.Unmarshal([]byte("description: d\nskills: null\n"), &null); err != nil {
		t.Fatal(err)
	}
	if null.Skills.Kind != yaml.ScalarNode || null.Skills.Tag != "!!null" {
		t.Fatalf("null skills node = Kind %v Tag %q, want a !!null scalar", null.Skills.Kind, null.Skills.Tag)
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

func TestParseDisallowedSkills(t *testing.T) {
	def, err := Parse("reviewer.md", []byte("---\ndescription: review\nskills: [audit, deploy]\ndisallowed_skills: [deploy, deploy]\n---\nReview."))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(def.DisallowedSkills, []string{"deploy"}) || !slices.Equal(def.Skills, []string{"audit", "deploy"}) {
		t.Fatalf("declared bounds: %v / %v", def.Skills, def.DisallowedSkills)
	}
}
