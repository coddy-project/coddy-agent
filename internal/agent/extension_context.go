package agent

import (
	"context"
	"encoding/json"
	"html"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func (a *Agent) extensionPromptContext(ctx context.Context, mode string) []string {
	home := a.extensionHome()
	if home == "" {
		return nil
	}
	entries, err := extensions.NewStore(home).List()
	if err != nil {
		return nil
	}
	var sections []string
	for _, entry := range entries {
		declaration := entry.Contributes.PromptContext
		if !entry.Enabled || entry.API != 2 || declaration == nil || entry.Backend.Type == "" {
			continue
		}
		matches := len(declaration.Modes) == 0
		for _, candidate := range declaration.Modes {
			matches = matches || candidate == "*" || candidate == mode
		}
		if !matches {
			continue
		}
		runtime, err := extensions.RuntimeForHome(home)
		if err != nil {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		response, err := runtime.InvokeSession(callCtx, entry, "prompt.context", extensions.SessionContext{
			ID: a.state.GetID(), CWD: a.state.GetCWD(), Mode: mode, Model: a.state.EffectiveModelID(a.cfg),
		}, map[string]any{"mode": mode}, extensions.HostFunc(a.callExtensionHost))
		cancel()
		if err != nil {
			if a.log != nil {
				a.log.Warn("extension prompt context failed", "extension", entry.ID, "error", err)
			}
			continue
		}
		var result struct {
			Context string `json:"context"`
		}
		if json.Unmarshal(response, &result) != nil || len(result.Context) > 16<<10 || strings.TrimSpace(result.Context) == "" {
			continue
		}
		sections = append(sections, `<coddy_ext_context ext="`+html.EscapeString(entry.ID)+`">`+"\n"+result.Context+"\n</coddy_ext_context>")
	}
	return sections
}
