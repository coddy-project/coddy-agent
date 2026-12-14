package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// runtimeAuthority binds host-side authorization that can change without
// changing tool schemas or standing instructions. Empty means the current
// authority is not known well enough to use append-only replay.
func (a *Agent) runtimeAuthority(mode string, workspace turnGitWorkspace, defs []llm.ToolDefinition, hookPolicy string) string {
	st := sessionStatePtr(a.state)
	if st == nil || a.cfg == nil {
		return ""
	}
	type toolPolicy struct {
		Name, Source                 string
		RequiresPermission, ReadOnly bool
	}
	type serverPolicy struct{ Name, Declared, PoolKey string }
	p := struct {
		Mode, Permission, Workspace, Home                                           string
		CommandAllow, HTTPAllow, CommandGrants, WriteGrants, HTTPGrants, ExtraRoots []string
		HTTPHeaders                                                                 map[string]string
		AllowedTools                                                                []string
		AskAlways, Confine, ToolFence                                               bool
		Tools                                                                       []toolPolicy
		MCP                                                                         []serverPolicy
		Rules                                                                       []runtimeRulePolicy
		NestedRules                                                                 bool
		RuleSystems                                                                 []string
		Hooks                                                                       string `json:",omitempty"`
	}{
		Mode: mode, Permission: effectivePermMode(a.state, a.cfg),
		Home:         session.CanonicalWorkspacePath(a.cfg.Paths.Home),
		CommandAllow: runtimePolicySet(a.cfg.Tools.CommandAllowlist),
		HTTPAllow:    runtimePolicySet(a.cfg.Tools.HTTPRequest.Allowlist),
		HTTPHeaders:  a.cfg.Tools.HTTPRequest.DefaultHeaders,
		NestedRules:  a.cfg.Rules.AutoDiscoverEnabled(),
		RuleSystems:  runtimePolicySet(a.cfg.Rules.Systems),
		Hooks:        hookPolicy,
	}
	// A verified linked checkout lends only the same logical folder of its
	// main checkout. Never give an unverified gitdir the parent's identity.
	cwd := st.GetCWD()
	if workspace.linked {
		main, ok := gitws.MainCheckoutFolder(cwd)
		if !ok {
			return ""
		}
		p.Workspace = session.CanonicalWorkspacePath(main)
	} else {
		p.Workspace = session.CanonicalWorkspacePath(cwd)
	}
	if r := st.GetTurnRestriction(); r != nil {
		p.AskAlways, p.Confine, p.ToolFence = r.AskAlways, r.ConfineToWorkspace, r.AllowedTools != nil
		p.AllowedTools = runtimePolicySet(r.AllowedTools)
	}
	for _, dir := range st.GetAdditionalDirectories() {
		p.ExtraRoots = append(p.ExtraRoots, session.CanonicalWorkspacePath(dir))
	}
	p.ExtraRoots = runtimePolicySet(p.ExtraRoots)
	if !p.AskAlways {
		p.CommandGrants = runtimePolicySet(st.GetPermissionCommandGrants())
		p.WriteGrants = runtimePolicySet(st.GetPermissionWriteGrants())
		p.HTTPGrants = runtimePolicySet(st.GetPermissionHTTPGrants())
	}
	canonicalCWD := session.CanonicalWorkspacePath(cwd)
	for _, r := range st.GetRulesCatalog() {
		if r != nil {
			p.Rules = append(p.Rules, runtimeRuleKey(canonicalCWD, r))
		}
	}
	for _, d := range defs {
		if tool, ok := a.registry.Get(d.Name); ok {
			if strings.HasPrefix(tool.Source, "extension:") {
				return ""
			}
			p.Tools = append(p.Tools, toolPolicy{d.Name, tool.Source, tool.RequiresPermission, tool.ReadOnly})
		}
	}
	allowed := a.state.GetMCPToolFilter()
	seenServers := make(map[string]bool)
	for _, client := range a.state.GetMCPClients() {
		if seenServers[client.Name()] {
			continue
		}
		seenServers[client.Name()] = true
		offered := false
		for _, tool := range client.Tools() {
			if allowed(client.Name(), tool.Name) && offersTool(defs, tool.ToLLMToolDefinition(client.Name()).Name) {
				offered = true
				break
			}
		}
		if offered {
			if !client.Alive() || (client.Declared() == "" && client.PoolKey() == "") {
				return ""
			}
			p.MCP = append(p.MCP, serverPolicy{client.Name(), client.Declared(), client.PoolKey()})
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type runtimeRulePolicy struct {
	Name, Path, Root, Scope, Description string
	Source                               rules.Source
	Format                               rules.Format
	Mode                                 rules.ApplyMode
	Always                               bool
	Globs                                []string
	Body                                 [sha256.Size]byte
}

func runtimeRuleKey(cwd string, r *rules.Rule) runtimeRulePolicy {
	pathKey := func(path string) string {
		if path == "" {
			return ""
		}
		path = session.CanonicalWorkspacePath(path)
		if rel, err := filepath.Rel(cwd, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "workspace:" + filepath.ToSlash(rel)
		}
		return path
	}
	return runtimeRulePolicy{
		Name: r.CanonicalName(), Path: pathKey(r.FilePath), Root: pathKey(r.Root), Scope: pathKey(r.ScopeDir), Description: r.Description,
		Source: r.Source, Format: r.Format, Mode: r.ApplyMode, Always: r.AlwaysApply, Globs: runtimePolicySet(r.Globs), Body: sha256.Sum256([]byte(r.Content)),
	}
}

func runtimePolicySet(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := slices.Clone(values)
	slices.Sort(out)
	return slices.Compact(out)
}
