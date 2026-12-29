package agent

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func (a *Agent) workspaceGroup() workspace.Group {
	if state, ok := a.state.(interface{ WorkspaceGroup() workspace.Group }); ok {
		return state.WorkspaceGroup()
	}
	return workspace.Group{}
}

func (a *Agent) renderWorkspaceGroup(cwd string, group workspace.Group) string {
	primary, group := rules.WorkspaceDisplayGroup(cwd, group)
	var b strings.Builder
	b.WriteString("## Workspace group\n")
	if group.Name != "" {
		fmt.Fprintf(&b, "\nName: %q\n", group.Name)
	}
	if group.Description != "" {
		fmt.Fprintf(&b, "Description: %q\n", group.Description)
	}
	b.WriteString("\nProject instructions apply only to the project and directory named in their label. Use the effective paths below for file tools.\n\n")
	readOnly := slices.ContainsFunc(group.Folders, func(f workspace.Folder) bool { return f.Access == "read_only" })
	if readOnly {
		b.WriteString("A `read_only` root limits this entire chat to file read tools and disables delegation, even for projects with `workspace` access.\n\n")
	} else {
		b.WriteString("If `spawn_agent` is available, set its `project` parameter to delegate to a named project with `workspace` access. Omit `project` for the primary project.\n\n")
	}
	b.WriteString("Access: `instructions` adds instructions only; `read_only` permits file reads; `workspace` permits project work when the chat and its permissions allow it.\n\n")
	writeProject := func(name, path, access, instructions, description string, dependsOn []string) {
		fmt.Fprintf(&b, "- %q: path %q, access %s, instructions %s", name, filepath.ToSlash(path), access, instructions)
		if description != "" {
			fmt.Fprintf(&b, ", description %q", description)
		}
		if len(dependsOn) > 0 {
			b.WriteString(", depends on ")
			for i, dep := range dependsOn {
				if i > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "%q", dep)
			}
		}
		b.WriteByte('\n')
	}
	writeProject(primary, cwd, "workspace", "startup", "primary project", group.DependsOn)
	for _, folder := range group.Folders {
		writeProject(folder.Name, folder.Path, folder.Access, folder.Instructions, folder.Description, folder.DependsOn)
		if !readOnly && folder.Access == "workspace" {
			a.writeProjectCatalog(&b, folder)
		}
	}
	return strings.TrimSpace(b.String())
}

func (a *Agent) projectSkills(folder workspace.Folder) map[string]*skills.Skill {
	allowlist := a.subagent.SkillAllowlist()
	if allowlist != nil && len(allowlist) == 0 {
		return nil
	}
	catalog := skills.ProjectSkills(a.cfg.Skills.SearchDirs(), folder.Path, a.cfg.Paths.Home, a.managedSkillsDir())
	if allowlist == nil || len(catalog) == 0 {
		return catalog
	}
	visible := make(map[string]*skills.Skill, min(len(allowlist), len(catalog)))
	for _, name := range allowlist {
		if sk := catalog[name]; sk != nil {
			visible[name] = sk
		}
	}
	return visible
}

func (a *Agent) loadProjectSkill(project, name string) (string, error) {
	group := a.workspaceGroup()
	cwd := a.state.GetCWD()
	selected, err := subagentProjectCWD(cwd, group, project)
	if err != nil || selected == filepath.Clean(cwd) {
		return "", fmt.Errorf("load_skill: no accessible skill %q in project %q; omit project for the primary project", name, project)
	}
	for _, f := range group.Folders {
		if filepath.Clean(f.Path) != selected {
			continue
		}
		if sk := a.projectSkills(f)[name]; sk != nil {
			return fmt.Sprintf("Project %q only (%s):\n%s", project, f.Path, skillBodyForModel(sk, "")), nil
		}
		break
	}
	return "", fmt.Errorf("load_skill: no accessible skill %q in project %q", name, project)
}

func (a *Agent) advertiseProjectSkills() bool {
	return a.cfg.Skills.AutoDiscoveryEnabled() && (a.subagent == nil ||
		(slices.Contains(a.subagent.Tools, loadSkillToolName) && !a.toolsetHidesTool(loadSkillToolName)))
}

func (a *Agent) writeProjectCatalog(b *strings.Builder, folder workspace.Folder) {
	if a.advertiseProjectSkills() {
		catalog := a.projectSkills(folder)
		for _, name := range slices.Sorted(maps.Keys(catalog)) {
			fmt.Fprintf(b, "  - load_skill: project=%q skill=%q (pass as name): %.256q\n", folder.Name, name, catalog[name].Description)
		}
	}
	if !a.cfg.Subagents.ResolvedEnabled() {
		return
	}
	defs := a.subagentDefinitionsAt(folder.Path)
	entries := subagents.BuildCatalog(defs, a.cfg.Subagents.ResolvedProjectTrust(), subagents.CanonicalWorkspace(folder.Path), subagents.NewTrustStore(a.cfg.Paths.Home))
	for _, entry := range entries {
		if entry.Scope != subagents.ScopeProject || entry.Hidden {
			continue
		}
		fmt.Fprintf(b, "  - spawn_agent: project=%q agent=%q, trust=%s", folder.Name, entry.Name, entry.Trust)
		if entry.Trusted {
			fmt.Fprintf(b, ": %.256q", entry.Description)
		}
		b.WriteByte('\n')
	}
}
