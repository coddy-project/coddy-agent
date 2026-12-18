//go:build http

package httpserver

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type extensionPolicy struct {
	ID        string   `json:"id"`
	SHA       string   `json:"sha256"`
	AllowOnly []string `json:"allowOnly,omitempty"`
	agent.ContextPolicy
}

var policyToolName = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,256}$`)

func validPolicyNames(names []string) bool {
	return len(names) <= 256 && !slices.ContainsFunc(names, func(s string) bool { return !policyToolName.MatchString(s) })
}

// Multiple owners can narrow the same turn. Reject ambiguous presentation
// changes rather than choosing an owner by activation order.
func (s *Server) extensionPolicy(t *extensionTurn) (*agent.ContextPolicy, *session.TurnRestriction, error) {
	if t == nil || len(t.Policies) == 0 {
		return nil, nil, nil
	}
	if len(t.Policies) > 16 {
		return nil, nil, errInvalidExtensionTurn
	}
	encoded, _ := json.Marshal(t.Policies)
	if len(encoded) > 65536 {
		return nil, nil, errInvalidExtensionTurn
	}
	merged := &agent.ContextPolicy{Descriptions: make(map[string]agent.ToolPresentation)}
	var fence *session.TurnRestriction
	seen := map[string]bool{}
	for _, p := range t.Policies {
		e, ok := extensions.FindEnabledEntry(s.activeCfg().Paths.Home, p.ID)
		if !ok || seen[p.ID] || e.API != 4 || e.SHA256 != p.SHA || !slices.Contains(e.Permissions, "context.manage") || !validPolicyNames(p.AllowOnly) {
			return nil, nil, errInvalidExtensionTurn
		}
		seen[p.ID] = true
		if p.AllowOnly != nil {
			allowed := make([]string, 0, len(p.AllowOnly))
			for _, name := range p.AllowOnly {
				if fence.Allows(name) {
					allowed = append(allowed, name)
				}
			}
			fence = &session.TurnRestriction{AllowedTools: allowed, Note: "Tool disabled for this submission."}
		}
		if c := p.Catalog; c != nil {
			if merged.Catalog != nil || c.Strategy != "lazy" && c.Strategy != "eager" || c.DiscoveryTool != "" && c.DiscoveryTool != "tool_search" || !validPolicyNames(c.AlwaysInclude) {
				return nil, nil, errInvalidExtensionTurn
			}
			merged.Catalog = c
		}
		if profile := p.Profile; profile != nil {
			if merged.Profile != nil || !policyToolName.MatchString(profile.ID) || strings.TrimSpace(profile.System) == "" || len(profile.System) > 8192 {
				return nil, nil, errInvalidExtensionTurn
			}
			merged.Profile = profile
		}
		for name, d := range p.Descriptions {
			if _, exists := merged.Descriptions[name]; exists || !policyToolName.MatchString(name) || len(d.Description) > 1024 || len(merged.Descriptions) >= 256 {
				return nil, nil, errInvalidExtensionTurn
			}
			merged.Descriptions[name] = d
		}
	}
	return merged, fence, nil
}
