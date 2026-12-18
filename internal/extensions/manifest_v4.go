package extensions

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
)

type APIMethodManifest struct {
	Name string   `json:"name"`
	Uses []string `json:"uses,omitempty"`
}

type HookManifest struct {
	Event          string `json:"event"`
	Matcher        string `json:"matcher,omitempty"`
	Handler        string `json:"handler"`
	FailClosed     bool   `json:"fail_closed,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type ExecutorManifest struct {
	ID        string   `json:"id"`
	Tools     []string `json:"tools"`
	Handler   string   `json:"handler"`
	TimeoutMS int      `json:"timeout_ms,omitempty"`
}

var handlerName = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)

func validateV4(m Manifest) error {
	c := m.Contributes
	has := func(scope string) bool { return slices.Contains(m.Permissions, scope) }
	if len(c.APIMethods) > 0 || has("api.publish") {
		if m.API != 4 || m.Backend.Entry == "" || !has("api.publish") || len(c.APIMethods) == 0 || len(c.APIMethods) > 64 {
			return fmt.Errorf("%w: publishing methods requires api 4, a backend, api.publish and 1-64 methods", ErrInvalid)
		}
		seen := map[string]bool{}
		for _, method := range c.APIMethods {
			if !handlerName.MatchString(method.Name) || seen[method.Name] {
				return fmt.Errorf("%w: invalid or duplicate API method %q", ErrInvalid, method.Name)
			}
			seen[method.Name] = true
			for _, scope := range method.Uses {
				if !has(scope) {
					return fmt.Errorf("%w: API method %q uses undeclared permission %q", ErrInvalid, method.Name, scope)
				}
			}
		}
	}
	if m.API < 4 {
		if len(c.Hooks)+len(c.ToolExecutors) > 0 || has("hooks.run") || has("tools.execute") || has("permissions.decide") || has("context.submit") || has("context.manage") {
			return fmt.Errorf("%w: hooks, executors and submission context require api 4", ErrInvalid)
		}
		return nil
	}
	if len(c.Hooks) > 64 || len(c.ToolExecutors) > 16 {
		return fmt.Errorf("%w: too many hooks or executors", ErrInvalid)
	}
	for _, h := range c.Hooks {
		if !has("hooks.run") || m.Backend.Entry == "" || !hooks.KnownEvent(h.Event) || !handlerName.MatchString(h.Handler) || len(h.Matcher) > 256 || h.TimeoutSeconds < 0 || h.TimeoutSeconds > 300 {
			return fmt.Errorf("%w: invalid hook %q (requires a backend and hooks.run)", ErrInvalid, h.Event)
		}
		if (h.Event == hooks.EventPrePermissionDecision || h.Event == hooks.EventPostPermissionDecision) && !has("permissions.decide") {
			return fmt.Errorf("%w: %s requires permissions.decide", ErrInvalid, h.Event)
		}
		if h.Event == hooks.EventToolExecute && !has("tools.execute") {
			return fmt.Errorf("%w: ToolExecute requires tools.execute", ErrInvalid)
		}
	}
	ids := map[string]bool{}
	for _, ex := range c.ToolExecutors {
		if !has("tools.execute") || !contributionIDPattern.MatchString(ex.ID) || ids[ex.ID] || len(ex.Tools) == 0 || len(ex.Tools) > 64 || ex.TimeoutMS < 0 || ex.TimeoutMS > 300000 || !handlerName.MatchString(ex.Handler) {
			return fmt.Errorf("%w: invalid tool executor %q (requires tools.execute)", ErrInvalid, ex.ID)
		}
		ids[ex.ID] = true
		if ex.Handler == "editor" && m.UI.Entry == "" || ex.Handler != "editor" && m.Backend.Entry == "" {
			return fmt.Errorf("%w: missing executor entry point", ErrInvalid)
		}
		for _, tool := range ex.Tools {
			if !contributionNamePattern.MatchString(tool) || ex.Handler == "editor" && !slices.Contains([]string{"write", "edit", "apply_patch", "read"}, tool) {
				return fmt.Errorf("%w: unsupported executor tool %q", ErrInvalid, tool)
			}
		}
	}
	return nil
}
