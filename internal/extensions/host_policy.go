package extensions

import (
	"context"
	"os"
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

// v3HostOperations need an API 3 package: they are the capabilities that
// version added, whatever scope they map to.
var v3HostOperations = map[string]bool{
	"time.now":         true,
	"time.sleep":       true,
	"blob.create":      true,
	"blob.write":       true,
	"blob.read":        true,
	"blob.stat":        true,
	"blob.release":     true,
	"blob.publish":     true,
	"channel.deliver":  true,
	"channel.answer":   true,
	"channel.stop":     true,
	"channel.command":  true,
	"channel.health":   true,
	"channel.admins":   true,
	"channel.admitted": true,
	"crypto.hmac":      true,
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
	"sessions.stop":         "sessions.stop",
	"sessions.append":       "sessions.append",
	"tools.call":            "tools.call",
	"questions.ask":         "questions.ask",
	"questions.answer":      "questions.answer",
	"permissions.answer":    "permissions.answer",
	"sessions.title":        "sessions.title",
	"sessions.assets.read":  "sessions.read",
	"sessions.assets.write": "sessions.assets.write",
	"events.publish":        "events.publish",
	"llm.complete":          "llm.complete",
	"llm.models":            "llm.complete",
	"ide.action":            "ide.actions",
	"config.read":           "config.read",
	"time.now":              "channels.serve",
	"time.sleep":            "channels.serve",
	"blob.create":           "blobs",
	"blob.write":            "blobs",
	"blob.read":             "blobs",
	"blob.stat":             "blobs",
	"blob.release":          "blobs",
	"blob.publish":          "blobs",
	"channel.deliver":       "channels.deliver",
	"channel.answer":        "channels.deliver",
	"channel.stop":          "channels.deliver",
	"channel.command":       "channels.commands",
	"channel.health":        "channels.serve",
	"channel.admins":        "channels.serve",
	"channel.admitted":      "channels.serve",
	"crypto.hmac":           "crypto.hmac",
}

func (e Entry) AllowsHostOperation(operation string) bool {
	scope, ok := hostOperationScopes[operation]
	if !ok || v3HostOperations[operation] && e.API < 3 {
		return false
	}
	for _, granted := range e.Permissions {
		if granted == scope {
			return true
		}
	}
	return false
}

func FindEnabledEntry(home, id string) (Entry, bool) {
	// A submission can name several owners. Verify each record without
	// decoding every other installed archive for every owner.
	store := NewStore(home)
	root, err := os.OpenRoot(store.dir)
	if err != nil {
		return Entry{}, false
	}
	defer func() { _ = root.Close() }()
	b, err := store.read(root, id)
	if err != nil || !b.entry.Enabled {
		return Entry{}, false
	}
	return b.entry, true
}

func (e Entry) AllowsTool(name string) bool {
	for _, allowed := range e.Grants.Tools.Allow {
		if allowed == "*" || allowed == name {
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
