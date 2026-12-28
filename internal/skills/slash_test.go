package skills_test

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/skills"
)

func TestCanonicalCommandName_rootAndSubdir(t *testing.T) {
	a := &skills.Skill{FilePath: filepath.Join("d", "alpha.md")}
	if g := skills.CanonicalCommandName(a); g != "alpha" {
		t.Fatalf("root md: got %q", g)
	}
	b := &skills.Skill{FilePath: filepath.Join("d", "my-skill", "SKILL.md")}
	if g := skills.CanonicalCommandName(b); g != "my-skill" {
		t.Fatalf("subdir SKILL: got %q", g)
	}
}

func TestListSkills_dedupAndSort(t *testing.T) {
	sk := []*skills.Skill{
		{Name: "x", FilePath: filepath.Join("/a", "b-skill.md"), Content: "# B\n\nsecond wins should not"},
		{Name: "SKILL", FilePath: filepath.Join("/first", "dup", "SKILL.md"), Content: "Body A", Description: "dA"},
		{Name: "SKILL", FilePath: filepath.Join("/second", "dup", "SKILL.md"), Content: "Body B"},
	}
	got := skills.ListSkills(sk)
	if len(got) != 2 {
		t.Fatalf("len=%d %#v", len(got), got)
	}
	if got[0].Name != "b-skill" || got[1].Name != "dup" {
		t.Fatalf("order: %#v", got)
	}
	if got[1].Description != "dA" {
		t.Fatalf("first dup should win: %#v", got[1])
	}
}

func TestParseInvokedCommandNames_fencesAndQuotes(t *testing.T) {
	text := "/one\n```\n/two\n```\n> /three\n/FOUR_bar\n"
	got := skills.ParseInvokedCommandNames(text)
	if len(got) != 2 || got[0] != "one" || got[1] != "FOUR_bar" {
		t.Fatalf("got %#v", got)
	}
}

func TestParseInvokedCommandNames_whitespaceSlashMidLine(t *testing.T) {
	if g := skills.ParseInvokedCommandNames("see /foo"); len(g) != 1 || g[0] != "foo" {
		t.Fatalf("got %#v", g)
	}
}

func TestParseInvokedCommandNames_coddySkillPickLink(t *testing.T) {
	g := skills.ParseInvokedCommandNames("[/demo](coddy-skill:demo) extra.")
	if len(g) != 1 || g[0] != "demo" {
		t.Fatalf("got %#v", g)
	}
}

func TestParseInvokedCommandNames_pickLinkDedupSlash(t *testing.T) {
	g := skills.ParseInvokedCommandNames("[/demo](coddy-skill:demo) /demo trailing")
	if len(g) != 1 || g[0] != "demo" {
		t.Fatalf("got %#v want single demo", g)
	}
}

func TestParseInvokedCommandNames_rejectsUnequalCoddyHref(t *testing.T) {
	if g := skills.ParseInvokedCommandNames("[/demo](coddy-skill:other)"); len(g) != 0 {
		t.Fatalf("got %#v", g)
	}
}

func TestFilterSummariesByPrefix(t *testing.T) {
	sums := []skills.SkillSummary{{Name: "alpha"}, {Name: "Beta"}, {Name: "alphabet"}}
	got := skills.FilterSummariesByPrefix(sums, "AL")
	if len(got) != 2 || got[0].Name != "alpha" || got[1].Name != "alphabet" {
		t.Fatalf("got %#v", got)
	}
}

func TestFilterSummariesBySubstring(t *testing.T) {
	rows := []skills.SkillSummary{{Name: "rpa-init"}, {Name: "init-z"}, {Name: "Init"}, {Name: "app-init"}, {Name: "init-a"}, {Name: "other", Description: "Initialize"}}
	name := func(row skills.SkillSummary) string { return row.Name }
	want := []skills.SkillSummary{rows[2], rows[1], rows[4], rows[0], rows[3]}
	for _, q := range []string{"init", "INIT", " /Init "} {
		if got := skills.SearchSlashCommands(rows, q, name); !slices.Equal(got, want) {
			t.Errorf("%q: %v", q, got)
		}
	}
	if got := skills.SearchSlashCommands(rows, " / ", name); !slices.Equal(got, rows) {
		t.Errorf("empty search: %v", got)
	}
	if got := skills.SearchSlashCommands(rows, "//init", name); len(got) != 0 {
		t.Errorf("ignored more than one slash: %v", got)
	}
}

func TestPaginateSkillSummaries(t *testing.T) {
	sums := []skills.SkillSummary{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	p1, total, more := skills.PaginateSkillSummaries(sums, 1, 2)
	if total != 3 || !more || len(p1) != 2 || p1[0].Name != "a" || p1[1].Name != "b" {
		t.Fatalf("page1: %#v total=%d more=%v", p1, total, more)
	}
	p2, total2, more2 := skills.PaginateSkillSummaries(sums, 2, 2)
	if total2 != 3 || more2 || len(p2) != 1 || p2[0].Name != "c" {
		t.Fatalf("page2: %#v", p2)
	}
}

func TestPaginateSkillSummariesHugePage(t *testing.T) {
	rows, total, more := skills.PaginateSkillSummaries([]skills.SkillSummary{{Name: "init"}}, math.MaxInt, 2)
	if len(rows) != 0 || total != 1 || more {
		t.Fatalf("got %v total=%d more=%v", rows, total, more)
	}
}

func TestBuildSlashCatalogMarkdown(t *testing.T) {
	md := skills.BuildSlashCatalogMarkdown([]skills.SkillSummary{{Name: "x", Description: "d"}})
	if !strings.Contains(md, "`/x`") || !strings.Contains(md, "d") {
		t.Fatalf("got %q", md)
	}
}

func TestBuildInvokedSkillsSection(t *testing.T) {
	loaded := []*skills.Skill{{
		Name: "SKILL", FilePath: filepath.Join("p", "foo", "SKILL.md"), Content: "full text",
	}}
	sec := skills.BuildInvokedSkillsSection(loaded, []string{"foo", "missing"})
	if !strings.Contains(sec, "### /foo") || !strings.Contains(sec, "full text") {
		t.Fatalf("got %q", sec)
	}
}

func TestBuiltinCommands(t *testing.T) {
	names := func(s []skills.SkillSummary) []string {
		out := make([]string, 0, len(s))
		for _, x := range s {
			out = append(out, x.Name)
		}
		return out
	}
	withCompact := skills.BuiltinCommands(true)
	if got := names(withCompact); len(got) != 5 || got[0] != "compact" || got[1] != "goal" || got[2] != "export" || got[3] != "plugin" || got[4] != "worktree" {
		t.Fatalf("with compaction: got %v, want [compact goal export plugin worktree]", got)
	}
	for _, c := range withCompact {
		if strings.TrimSpace(c.Description) == "" {
			t.Fatalf("builtin command %q must have a description", c.Name)
		}
	}
	if got := names(skills.BuiltinCommands(false)); len(got) != 4 || got[0] != "goal" || got[1] != "export" || got[2] != "plugin" || got[3] != "worktree" {
		t.Fatalf("without compaction: got %v, want [goal export plugin worktree]", got)
	}
}
