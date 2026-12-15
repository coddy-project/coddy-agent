package agent

import (
	"fmt"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	toolweb "github.com/EvilFreelancer/coddy-agent/internal/tools/web"
)

func (a *Agent) checkReadOnlyHTTP(mode string, tc llm.ToolCall, env *tools.Env) error {
	if tc.Name != toolweb.ToolHTTPRequest {
		return nil
	}
	base := extensions.BaseMode(a.extensionHome(), mode)
	explore := a.subagent != nil && a.subagent.Builtin && a.subagent.Name == "explore"
	if base != "ask" && base != "plan" && !explore {
		return nil
	}
	req, err := toolweb.ParseHTTPRequestInEnv(tc.InputJSON, env)
	if err != nil {
		return fmt.Errorf("http_request: %w", err)
	}
	if !req.ReadOnly() {
		if explore {
			return fmt.Errorf("http_request for the explore subagent is read-only: only bodyless GET and HEAD without output_file are allowed")
		}
		return fmt.Errorf("http_request in %s mode is read-only: only bodyless GET and HEAD without output_file are allowed", mode)
	}
	return nil
}
