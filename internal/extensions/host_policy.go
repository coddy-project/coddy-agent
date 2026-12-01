package extensions

import (
	"context"
	"strings"
)

type hostUsesKey struct{}

func WithHostUses(ctx context.Context, uses []string) context.Context {
	return context.WithValue(ctx, hostUsesKey{}, append([]string{}, uses...))
}

func hostUses(ctx context.Context) ([]string, bool) {
	uses, ok := ctx.Value(hostUsesKey{}).([]string)
	return uses, ok
}

func operationInUses(operation string, uses []string) bool {
	scope := hostOperationScopes[operation]
	for _, candidate := range uses {
		if candidate == scope {
			return true
		}
	}
	return false
}

var hostOperationScopes = map[string]string{
	"kv.get":                "kv",
	"kv.put":                "kv",
	"kv.delete":             "kv",
	"workspace.read":        "workspace.read",
	"workspace.write":       "workspace.write",
	"workspace.switch":      "workspace.switch",
	"process.exec":          "process.exec",
	"net.fetch":             "net.fetch",
	"sessions.read":         "sessions.read",
	"sessions.prompt":       "sessions.prompt",
	"sessions.title":        "sessions.title",
	"sessions.assets.read":  "sessions.read",
	"sessions.assets.write": "sessions.assets.write",
	"events.publish":        "events.publish",
	"llm.complete":          "llm.complete",
	"llm.models":            "llm.complete",
	"ide.action":            "ide.actions",
	"config.read":           "config.read",
}

func (e Entry) AllowsHostOperation(operation string) bool {
	scope, ok := hostOperationScopes[operation]
	if !ok {
		return false
	}
	for _, granted := range e.Permissions {
		if granted == scope {
			return true
		}
	}
	return false
}

func (e Entry) AllowsProgram(program string) bool {
	for _, allowed := range e.Grants.ProcessExec.Programs {
		if strings.TrimSpace(program) == allowed {
			return true
		}
	}
	return false
}
