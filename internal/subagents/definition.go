// Package subagents loads subagent definitions - markdown files with YAML
// frontmatter whose body is the role a child agent plays - decides how far a
// definition may be trusted, bounds how many children run at once, and renders
// the catalog the parent model and the operator read.
//
// The package knows nothing about sessions or the ReAct loop: it produces
// immutable Definition values and pure decisions (trust state, effective tool
// set, permission narrowing, timeout) that internal/agent applies.
package subagents

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Scope tells where a definition came from, which decides how it is trusted.
type Scope string

const (
	// ScopeBuiltin is a definition embedded in the binary.
	ScopeBuiltin Scope = "builtin"
	// ScopeUser is a file outside the workspace, typically ${CODDY_HOME}/agents:
	// the operator's own.
	ScopeUser Scope = "user"
	// ScopeProject is a file inside the workspace: it arrived with the checkout
	// and follows subagents.project_trust.
	ScopeProject Scope = "project"
)

// Permission mode values a definition may request. They mirror
// config.PermMode* without importing config, so this package stays below it.
const (
	PermissionAsk         = "ask"
	PermissionAcceptEdits = "accept_edits"
	PermissionBypass      = "bypass"
)

// Bounds keep a definition tree from flooding the prompt or the loader.
const (
	// MaxDefinitionsPerDir is how many files one directory may contribute.
	MaxDefinitionsPerDir = 200
	// MaxFileBytes is the largest definition file the loader reads.
	MaxFileBytes = 256 * 1024
	// MaxRoleBytes is how much of the body becomes the child's role.
	MaxRoleBytes = 64 * 1024
	// MaxDescriptionRunes bounds the one-liner shown in the catalog.
	MaxDescriptionRunes = 200
	// MaxPromptBytes bounds the task text a spawn_agent call may carry.
	MaxPromptBytes = 32 * 1024
)

// roleTruncatedMarker ends a role body the loader had to cut.
const roleTruncatedMarker = "\n\n[role truncated: the definition body exceeded 64 KiB]"

// DirectoryFileName is the file a per-agent directory holds
// (<dir>/<name>/AGENT.md); the directory name is the agent name.
const DirectoryFileName = "AGENT.md"

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ValidName reports whether name could be a definition name: what a file
// stem, a spawn_agent call or a scheduler job's agent field may carry.
func ValidName(name string) bool {
	return namePattern.MatchString(name)
}

// Definition is one loaded subagent. It is immutable once returned by the
// loader: trust, tool set and role decisions all read the same value the file
// was parsed into, never the file again.
type Definition struct {
	Name        string
	Description string
	// Model is a models[].model id, or empty to inherit the parent's model.
	Model string
	// Reasoning is the child's reasoning level (a level its model offers,
	// "off" or "default"), or empty for the model's default. Checked at spawn.
	Reasoning string
	// Mode is "agent", "plan", or empty to inherit the parent's mode.
	Mode string
	// Tools is an allowlist of tool names or prefix* patterns; empty means
	// everything the parent has.
	Tools []string
	// AllowSkills is the skill set a child gets when the spawn call passes no
	// skills: nil means every skill the child's workspace offers, a non-nil
	// empty slice means no skills at all, and a list means only those names,
	// in order. A non-nil requested list replaces it completely.
	AllowSkills []string
	// DisallowedTools is a denylist applied after Tools.
	DisallowedTools []string
	// PermissionMode is the requested mode (ask, accept_edits, bypass) or
	// empty to inherit; it can only narrow the parent's mode.
	PermissionMode string
	// MaxTurns caps the child's ReAct rounds; 0 uses the configured default.
	MaxTurns int
	// TimeoutSeconds is the definition's own run limit; 0 defers to the call
	// and the configured default.
	TimeoutSeconds int
	// Background forces detached runs.
	Background bool
	// Isolation is IsolationWorktree for a child that works in a git
	// worktree of its own, or empty for one that works in the parent's folder.
	Isolation string
	// Hidden keeps the definition out of the model-facing catalog.
	Hidden bool
	// Spawns is an allowlist of subagent names (same pattern syntax as
	// Tools) this definition may delegate to. Non-empty does two things: it
	// restricts the child to spawning only matching names at any depth, and
	// it lets a child sitting at subagents.max_depth still spawn those names
	// - exactly one generation past the cap, since the spawned children at
	// the deeper depth never get spawn_agent. Honored only for builtin and
	// user scope: a project file cannot widen the depth guard.
	Spawns []string
	// Role is the body of the file: the child's role block.
	Role string

	Scope   Scope
	Builtin bool
	// Path is the source file (empty for built-ins).
	Path string
	// Digest is the SHA-256 of the file bytes; trust receipts bind to it.
	Digest string
}

// frontmatter is the YAML header of a definition file. Aliases used by other
// agents (Claude Code camelCase) are accepted so their files load unchanged.
type frontmatter struct {
	Name            string      `yaml:"name"`
	Description     string      `yaml:"description"`
	Model           string      `yaml:"model"`
	Reasoning       string      `yaml:"reasoning"`
	Effort          string      `yaml:"effort"`
	Mode            string      `yaml:"mode"`
	Tools           interface{} `yaml:"tools"`
	AllowSkills     yaml.Node   `yaml:"allowskills"`
	DisallowedTools interface{} `yaml:"disallowed_tools"`
	DisallowedAlias interface{} `yaml:"disallowedTools"`
	PermissionMode  string      `yaml:"permission_mode"`
	PermissionAlias string      `yaml:"permissionMode"`
	MaxTurns        int         `yaml:"max_turns"`
	MaxTurnsAlias   int         `yaml:"maxTurns"`
	TimeoutSeconds  int         `yaml:"timeout_seconds"`
	Background      bool        `yaml:"background"`
	Isolation       string      `yaml:"isolation"`
	Hidden          bool        `yaml:"hidden"`
	Spawns          interface{} `yaml:"spawns"`
}

// IsolationWorktree runs a child in a git worktree of its own: a new branch
// at the commit the parent's checkout is on, under the main checkout's
// .coddy/worktrees, removed when the run leaves nothing in it.
const IsolationWorktree = "worktree"

// ParseIsolation reads an isolation value of a definition or a spawn_agent
// call: IsolationWorktree, or "none" and empty for none.
func ParseIsolation(raw string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "", "none":
		return "", nil
	case IsolationWorktree:
		return v, nil
	default:
		return "", fmt.Errorf("isolation must be worktree or none, got %q", raw)
	}
}

// Parse turns a definition file into a Definition. path decides the default
// name: the file stem, or the directory name for <dir>/AGENT.md. The digest
// covers the exact bytes given, so an edited file never matches an old receipt.
func Parse(path string, data []byte) (*Definition, error) {
	body, fm, ok := splitFrontmatter(data)
	if !ok {
		return nil, fmt.Errorf("%s: missing YAML frontmatter", path)
	}
	var meta frontmatter
	if err := yaml.Unmarshal([]byte(fm), &meta); err != nil {
		return nil, fmt.Errorf("%s: frontmatter: %w", path, err)
	}
	allowSkills, err := allowSkillsFromNode(&meta.AllowSkills)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = defaultName(path)
	}
	if !namePattern.MatchString(name) {
		return nil, fmt.Errorf("%s: invalid subagent name %q (use lowercase letters, digits, hyphen, underscore)", path, name)
	}
	// The description is one line by contract: it is rendered into the parent's
	// system prompt, and a multi-line value could otherwise smuggle whole
	// instruction blocks in under a project file's name.
	description := strings.Join(strings.Fields(meta.Description), " ")
	if description == "" {
		return nil, fmt.Errorf("%s: description is required", path)
	}
	if r := []rune(description); len(r) > MaxDescriptionRunes {
		description = string(r[:MaxDescriptionRunes-1]) + "…"
	}

	mode := strings.ToLower(strings.TrimSpace(meta.Mode))
	switch mode {
	case "", "agent", "plan":
	default:
		return nil, fmt.Errorf("%s: mode must be agent or plan, got %q", path, meta.Mode)
	}

	isolation, err := ParseIsolation(meta.Isolation)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	permRaw := strings.TrimSpace(meta.PermissionMode)
	if permRaw == "" {
		permRaw = strings.TrimSpace(meta.PermissionAlias)
	}
	perm := ""
	if permRaw != "" {
		normalized, known := NormalizePermissionMode(permRaw)
		if !known {
			return nil, fmt.Errorf("%s: unknown permission_mode %q", path, permRaw)
		}
		perm = normalized
	}

	maxTurns := meta.MaxTurns
	if maxTurns <= 0 {
		maxTurns = meta.MaxTurnsAlias
	}
	if maxTurns < 0 {
		maxTurns = 0
	}
	timeout := meta.TimeoutSeconds
	if timeout < 0 {
		timeout = 0
	}

	denied := stringList(meta.DisallowedTools)
	if len(denied) == 0 {
		denied = stringList(meta.DisallowedAlias)
	}

	role := strings.TrimSpace(body)
	if len(role) > MaxRoleBytes {
		role = strings.TrimSpace(role[:MaxRoleBytes]) + roleTruncatedMarker
	}

	sum := sha256.Sum256(data)
	return &Definition{
		Name:            name,
		Description:     description,
		Model:           strings.TrimSpace(meta.Model),
		Reasoning:       firstNonEmpty(strings.ToLower(strings.TrimSpace(meta.Reasoning)), strings.ToLower(strings.TrimSpace(meta.Effort))),
		Mode:            mode,
		Tools:           stringList(meta.Tools),
		AllowSkills:     allowSkills,
		DisallowedTools: denied,
		PermissionMode:  perm,
		MaxTurns:        maxTurns,
		TimeoutSeconds:  timeout,
		Background:      meta.Background,
		Isolation:       isolation,
		Hidden:          meta.Hidden,
		Spawns:          stringList(meta.Spawns),
		Role:            role,
		Path:            path,
		Digest:          hex.EncodeToString(sum[:]),
	}, nil
}

// defaultName derives the agent name from its path: the directory for an
// AGENT.md, otherwise the file stem.
func defaultName(path string) string {
	base := filepath.Base(path)
	if strings.EqualFold(base, DirectoryFileName) {
		return strings.ToLower(filepath.Base(filepath.Dir(path)))
	}
	return strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
}

// splitFrontmatter separates the --- delimited YAML header from the body.
func splitFrontmatter(data []byte) (body, fm string, ok bool) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), MaxFileBytes+1)
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return "", "", false
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return "", "", false
	}
	return strings.Join(lines[end+1:], "\n"), strings.Join(lines[1:end], "\n"), true
}

// NormalizeSkillNames validates a list of canonical skill names, trimming
// each entry, rejecting empty names, CSV commas, masks, paths and a leading
// slash, and dropping duplicates while keeping the order of first occurrence.
// Dots and colons stay valid, as CanonicalCommandName keeps them. A nil list
// stays nil and a non-nil empty list stays a non-nil empty list, so "unset"
// and "no skills" remain distinct.
func NormalizeSkillNames(names []string) ([]string, error) {
	if names == nil {
		return nil, nil
	}
	out := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, raw := range names {
		name, err := normalizeSkillName(raw)
		if err != nil {
			return nil, err
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

// normalizeSkillName trims one skill name and refuses what is not a single
// name: an empty or dot-only entry, a path (either separator, a leading slash
// included), a CSV spelling and a glob mask. Canonical command names come from
// a skill's folder or file stem and may carry dots and colons, so those pass.
func normalizeSkillName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("skill name is empty")
	}
	if name == "." || name == ".." {
		return "", fmt.Errorf("invalid skill name %q", raw)
	}
	if strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("skill name must be a single name, not a path (got %q)", raw)
	}
	if strings.Contains(name, ",") {
		return "", fmt.Errorf("skill name must be a single name, not a comma-separated list (got %q)", raw)
	}
	if strings.Contains(name, "*") {
		return "", fmt.Errorf("skill name must be a single name, not a pattern (got %q)", raw)
	}
	return name, nil
}

// allowSkillsFromNode reads the allowskills node copied by the YAML decoder:
// an absent key leaves the node zero (Kind 0) and means no filter, a null
// scalar (including the empty value) and an empty list mean no skills, and a
// list must hold strings only and keeps its order.
func allowSkillsFromNode(node *yaml.Node) ([]string, error) {
	if node == nil || node.Kind == 0 {
		return nil, nil
	}
	node = resolveYAMLAlias(node)
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			return []string{}, nil
		}
		return nil, fmt.Errorf("allowskills must be a list of skill names, got %s", node.ShortTag())
	case yaml.SequenceNode:
		names := make([]string, 0, len(node.Content))
		for _, item := range node.Content {
			item = resolveYAMLAlias(item)
			if item == nil || item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
				return nil, fmt.Errorf("allowskills must be a list of skill names, got a non-string entry")
			}
			names = append(names, item.Value)
		}
		return NormalizeSkillNames(names)
	default:
		return nil, fmt.Errorf("allowskills must be a list of skill names, got %s", node.ShortTag())
	}
}

// resolveYAMLAlias follows alias nodes to the value they point at.
func resolveYAMLAlias(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// stringList accepts a YAML list or a comma-separated string (Claude Code
// writes `tools: Read, Grep`) and returns trimmed, non-empty entries.
func stringList(v interface{}) []string {
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		for _, part := range strings.Split(t, ",") {
			add(part)
		}
	case []interface{}:
		for _, item := range t {
			if s, ok := item.(string); ok {
				add(s)
			} else if item != nil {
				add(fmt.Sprint(item))
			}
		}
	default:
		add(fmt.Sprint(t))
	}
	return out
}

// Allows reports whether the definition's own allowlist and denylist admit a
// tool name. It does not know the parent's set; EffectiveTools intersects
// both.
func (d *Definition) Allows(tool string) bool {
	if d == nil {
		return true
	}
	return AllowsTool(d.Tools, d.DisallowedTools, tool)
}

// AllowsTool is the one rule every tool allowlist and denylist in Coddy
// follows: a name matching any denylist pattern is out; otherwise an empty
// allowlist admits everything and a non-empty one admits only what it
// matches. Patterns are the MatchTool syntax - an exact name, a bare *, or a
// prefix ending in * (context7__*). A subagent definition's tools and
// disallowed_tools and a toolsets[] preset's both read through it, so the two
// cannot drift apart.
func AllowsTool(allow, deny []string, tool string) bool {
	for _, p := range deny {
		if MatchTool(p, tool) {
			return false
		}
	}
	if len(allow) == 0 {
		return true
	}
	for _, p := range allow {
		// A server grant such as alpha__* must not grant resource RPCs on
		// alpha_. Keep deny patterns conservative even for ambiguous names.
		if server, ok := strings.CutSuffix(strings.TrimSpace(p), "__*"); ok &&
			(tool == server+"___resources/read" || tool == server+"___resources/list") {
			continue
		}
		if MatchTool(p, tool) {
			return true
		}
	}
	return false
}

// MayAdmitServer reports whether the definition can admit some tool of the
// MCP server named server, whose tools are named server__tool, before the
// server is dialed and its tool names are known: an allowlist entry naming
// one of its tools, a pattern reaching into it or covering it, and no
// denylist pattern covering the whole server. Allows still decides about
// every name the server then reports, so the answer only says whether the
// server is worth starting.
func (d *Definition) MayAdmitServer(server string) bool {
	if d == nil {
		return true
	}
	prefix := strings.TrimSpace(server) + "__"
	for _, p := range d.DisallowedTools {
		p = strings.TrimSpace(p)
		if p == "*" || (strings.HasSuffix(p, "*") && strings.HasPrefix(prefix, strings.TrimSuffix(p, "*"))) {
			return false
		}
	}
	if len(d.Tools) == 0 {
		return true
	}
	for _, p := range d.Tools {
		p = strings.TrimSpace(p)
		if p == "*" {
			return true
		}
		if stem, ok := strings.CutSuffix(p, "*"); ok {
			if strings.HasPrefix(prefix, stem) || strings.HasPrefix(stem, prefix) {
				return true
			}
			continue
		}
		if len(p) > len(prefix) && strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// EffectiveSpawns is the spawn allowlist the runtime honours: a definition
// may narrow what it delegates to at any scope, but only builtin and user
// scope widen the depth guard - a project file must not defeat
// subagents.max_depth after a single trust receipt.
func (d *Definition) EffectiveSpawns() []string {
	if d == nil || d.Scope == ScopeProject {
		return nil
	}
	return d.Spawns
}

// MatchSpawns reports whether a spawn allowlist admits a subagent name. The
// pattern syntax is the tool one: an exact name, a bare *, or a prefix
// ending in *.
func MatchSpawns(spawns []string, name string) bool {
	for _, p := range spawns {
		if MatchTool(p, name) {
			return true
		}
	}
	return false
}

// DefinitionsMatching filters defs to the names a spawn allowlist admits.
// An empty allowlist admits everything.
func DefinitionsMatching(defs []*Definition, spawns []string) []*Definition {
	if len(spawns) == 0 {
		return defs
	}
	out := make([]*Definition, 0, len(defs))
	for _, d := range defs {
		if d != nil && MatchSpawns(spawns, d.Name) {
			out = append(out, d)
		}
	}
	return out
}

// MatchTool matches a tool name against a pattern: an exact name, a bare *,
// or a prefix ending in * (context7__* admits every tool of that MCP server).
func MatchTool(pattern, name string) bool {
	pattern = strings.TrimSpace(pattern)
	name = strings.TrimSpace(name)
	if pattern == "" || name == "" {
		return false
	}
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(name, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == name
}

// firstNonEmpty returns the first of values that is not empty.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
