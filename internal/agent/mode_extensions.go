package agent

import (
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

type resolvedModePolicy struct {
	tools      ToolSet
	restricted bool
	mcp        bool
	refusal    string
}

func (a *Agent) extensionHome() string {
	if a == nil || a.cfg == nil {
		return ""
	}
	return a.cfg.Paths.Home
}

func (a *Agent) modePolicy(mode string) resolvedModePolicy {
	if builtIn, ok := modePolicies[mode]; ok {
		policy := resolvedModePolicy{tools: builtIn.tools, restricted: true, mcp: builtIn.mcp, refusal: builtIn.refusal}
		policy.tools = a.withExtensionTools(mode, policy.tools)
		return policy
	}
	if mode == "agent" {
		return resolvedModePolicy{mcp: true}
	}
	custom, ok := extensions.FindMode(a.extensionHome(), mode)
	if !ok {
		if strings.Contains(mode, "/") {
			return resolvedModePolicy{tools: ToolSetForMode("ask"), restricted: true, refusal: "error: tool %q is not available because the extension mode is disabled"}
		}
		return resolvedModePolicy{mcp: true}
	}
	policy := resolvedModePolicy{refusal: "error: tool %q is not available in " + mode + " mode"}
	switch custom.Base {
	case "agent":
		policy.mcp = true
	case "plan", "ask":
		policy.restricted = true
		policy.mcp = modeOffersMCP(custom.Base)
		policy.tools = ToolSetForMode(custom.Base)
	case "empty":
		policy.restricted = true
		policy.tools = ToolSet{}
	}
	policy.tools = append(policy.tools, custom.Tools...)
	policy.tools = a.withExtensionTools(mode, policy.tools)
	return policy
}

func (a *Agent) withExtensionTools(mode string, names ToolSet) ToolSet {
	if a == nil || a.registry == nil {
		return names
	}
	for _, definition := range a.registry.AllToolDefinitions() {
		tool, ok := a.registry.Get(definition.Name)
		if !ok || tool.Source == "" {
			continue
		}
		for _, allowed := range tool.Modes {
			if allowed == mode && !toolNameListed(names, tool.Definition.Name) {
				names = append(names, tool.Definition.Name)
			}
		}
	}
	return names
}

func (a *Agent) modeToolDefinitions(mode string, available []llm.ToolDefinition) []llm.ToolDefinition {
	policy := a.modePolicy(mode)
	if !policy.restricted {
		return available
	}
	if len(policy.tools) == 0 {
		return nil
	}
	return FilterToolDefinitions(available, policy.tools)
}

func (a *Agent) modeAllowsMCP(mode string) bool {
	return a.modePolicy(mode).mcp
}

func (a *Agent) modeAdmitsCall(mode, name string) bool {
	policy := a.modePolicy(mode)
	if !policy.restricted {
		return true
	}
	return toolNameListed(policy.tools, name) || (policy.mcp && isMCPToolName(name))
}

func (a *Agent) refuseByMode(mode, name string) (string, bool) {
	if a.modeAdmitsCall(mode, name) {
		return "", false
	}
	policy := a.modePolicy(mode)
	if policy.refusal != "" {
		return fmt.Sprintf(policy.refusal, name), true
	}
	return fmt.Sprintf("error: tool %q is not available in %s mode", name, mode), true
}

func toolNameListed(names []string, name string) bool {
	for _, candidate := range names {
		if candidate == name {
			return true
		}
	}
	return false
}

func (a *Agent) narrowNamesToMode(mode string, names []string) []string {
	policy := a.modePolicy(mode)
	if !policy.restricted {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if toolNameListed(policy.tools, name) || policy.mcp && isMCPToolName(name) {
			out = append(out, name)
		}
	}
	return out
}
