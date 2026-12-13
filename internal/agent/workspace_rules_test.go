package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceInstructionsIgnoreACPAdditionalDirectories(t *testing.T) {
	s := &pcFeatureState{}
	t.Cleanup(s.close)
	if err := s.sessionWithAgentsMD("LEGACY_MAIN"); err != nil {
		t.Fatal(err)
	}
	extra := t.TempDir()
	path := filepath.Join(extra, "src", "a.txt")
	if err := writeRuleDoc(path, nil, "SOURCE"); err != nil {
		t.Fatal(err)
	}
	if err := writeRuleDoc(filepath.Join(extra, "src", "AGENTS.md"), nil, "ACP_NEVER_AUTO_LOADS"); err != nil {
		t.Fatal(err)
	}
	s.st.SetAdditionalDirectoriesWithoutPersist([]string{extra})
	standing := s.ag.standingParts().Docs
	if !strings.Contains(standing, "### AGENTS.md\n\nLEGACY_MAIN") || strings.Contains(standing, "Workspace group") {
		t.Fatalf("legacy preamble changed: %q", standing)
	}
	if got := s.ag.toolCallRules("agent", pcReadCall("extra", path), s.cwd); got != "" {
		t.Fatalf("ACP directory activated instructions without a group: %s", got)
	}
}

func TestWorkspaceInstructionsLoadEnabledRuleFoldersInAdditionalRoots(t *testing.T) {
	s := &pcFeatureState{}
	t.Cleanup(s.close)
	if err := s.session(); err != nil {
		t.Fatal(err)
	}
	extra := t.TempDir()
	path := filepath.Join(extra, "src", "a.txt")
	if err := writeRuleDoc(path, nil, "SOURCE"); err != nil {
		t.Fatal(err)
	}
	if err := writeRuleDoc(filepath.Join(extra, "src", ".coddy", "rules", "hidden.mdc"), []string{"alwaysApply: true"}, "EXTRA_FOLDER_RULE"); err != nil {
		t.Fatal(err)
	}
	if err := writeRuleDoc(filepath.Join(extra, "src", "AGENTS.md"), nil, "EXTRA_AGENTS"); err != nil {
		t.Fatal(err)
	}
	state := &groupRulesTestState{s.st, workspace.Group{Folders: []workspace.Folder{
		{Name: "app", Path: extra, Instructions: "on_demand", Access: "workspace"},
	}}}
	s.ag.state = state
	if got := s.ag.toolCallRules("agent", pcReadCall("extra", path), s.cwd); !strings.Contains(got, "EXTRA_AGENTS") || !strings.Contains(got, "EXTRA_FOLDER_RULE") {
		t.Fatalf("expected both the preamble and nested rule from the additional root: %q", got)
	}
	for _, settings := range []struct {
		name    string
		prepare func()
	}{
		{"systems excludes the provider", func() { s.cfg.Rules.Systems = []string{"cursor"} }},
		{"autodiscovery disabled", func() { disabled := false; s.cfg.Rules.AutoDiscover = &disabled }},
	} {
		t.Run(settings.name, func(t *testing.T) {
			saved := s.cfg.Rules
			defer func() { s.cfg.Rules = saved }()
			settings.prepare()
			if got := s.ag.toolCallRules("agent", pcReadCall("extra", path), s.cwd); !strings.Contains(got, "EXTRA_AGENTS") || strings.Contains(got, "EXTRA_FOLDER_RULE") {
				t.Fatalf("expected only the preamble when rule discovery is disabled: %q", got)
			}
		})
	}
	state.group.Folders[0].Instructions = "off"
	if got := s.ag.toolCallRules("agent", pcReadCall("extra", path), s.cwd); got != "" {
		t.Fatalf("off project still activated instructions: %q", got)
	}
}

func TestWorkspaceInstructionsHonorTemplateWithoutRules(t *testing.T) {
	s := &pcFeatureState{}
	t.Cleanup(s.close)
	if err := s.session(); err != nil {
		t.Fatal(err)
	}
	extra := t.TempDir()
	mustWrite(t, filepath.Join(extra, "AGENTS.md"), "TEMPLATE_TEST_DOC")
	writeAlwaysRule(t, extra, "root", "TEMPLATE_TEST_ALWAYS_RULE")
	writeAlwaysRule(t, filepath.Join(extra, "src"), "nested", "TEMPLATE_TEST_NESTED_RULE")
	s.ag.state = &groupRulesTestState{s.st, workspace.Group{Folders: []workspace.Folder{
		{Name: "app", Path: extra, Instructions: "startup", Access: "workspace"},
	}}}
	s.cfg.Prompts.Dir = t.TempDir()
	mustWrite(t, filepath.Join(s.cfg.Prompts.Dir, "agent.md"), "Agent. {{.Instructions}}")
	if got := s.ag.buildSystemPrompt("agent", nil, nil); !strings.Contains(got, "TEMPLATE_TEST_DOC") || strings.Contains(got, "TEMPLATE_TEST_ALWAYS_RULE") {
		t.Fatalf("template received the wrong standing instructions: %q", got)
	}
	if got := s.ag.toolCallRules("agent", pcReadCall("extra", filepath.Join(extra, "src", "a.txt")), s.cwd); got != "" {
		t.Fatalf("template received a rule with the tool attachment: %q", got)
	}
}

func TestPromptCacheWorkspaceGroupIsAStandingInput(t *testing.T) {
	s := &pcFeatureState{}
	t.Cleanup(s.close)
	if err := s.session(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	file := filepath.Join(root, "AGENTS.md")
	if err := writeRuleDoc(file, nil, "FIRST_RULE_TEXT"); err != nil {
		t.Fatal(err)
	}
	state := &groupRulesTestState{s.st, workspace.Group{Folders: []workspace.Folder{
		{Name: "app", Path: root, Instructions: "startup", Access: "workspace"},
	}}}
	s.ag.state = state
	first := s.ag.standingParts()
	if !strings.Contains(first.Docs, "FIRST_RULE_TEXT") {
		t.Fatalf("initial standing prompt did not carry startup instructions: %q", first.Docs)
	}
	if !strings.Contains(first.Docs, "set its `project` parameter to delegate to a named project with `workspace` access") {
		t.Fatalf("workspace map did not explain how to choose a project for delegation: %q", first.Docs)
	}
	if err := writeRuleDoc(file, nil, "CHANGED_RULE_TEXT"); err != nil {
		t.Fatal(err)
	}
	if cached := s.ag.standingParts(); cached != first {
		t.Fatal("an on-disk edit changed the standing prompt within its generation")
	}
	state.group.Folders[0].Instructions = "off"
	if updated := s.ag.standingParts(); updated == first || strings.Contains(updated.Docs, "FIRST_RULE_TEXT") || strings.Contains(updated.Docs, "CHANGED_RULE_TEXT") {
		t.Fatalf("group settings did not invalidate the cached standing instructions: %q", updated.Docs)
	}
}
