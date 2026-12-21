package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	toolfs "github.com/EvilFreelancer/coddy-agent/internal/tools/fs"
)

// The ordinary hook runner owns ordering, rewrites, policy and post-call events.
// Extensions run after file hooks and get one isolated WASM instance per call.
func (a *Agent) extensionHookSources(mode string) []*hooks.Source {
	home := a.extensionHome()
	if home == "" {
		return nil
	}
	entries, _ := extensions.NewStore(home).List()
	var sources []*hooks.Source
	for _, entry := range entries {
		if entry.API < 4 || !entry.Enabled || !entry.HasBackend() {
			continue
		}
		events := map[string][]hooks.Group{}
		add := func(h extensions.HookManifest, timeoutMS int) {
			if a.subagent != nil && h.Event == hooks.EventToolExecute {
				return
			}
			handler := hooks.Handler{FailClosed: h.FailClosed || h.Event == hooks.EventToolExecute, TimeoutSeconds: h.TimeoutSeconds}
			handler.CanApprove = slices.Contains(entry.Permissions, "permissions.decide")
			handler.Invoke = a.wasmHook(mode, entry, h, timeoutMS)
			events[h.Event] = append(events[h.Event], hooks.Group{Matcher: h.Matcher, Handlers: []hooks.Handler{handler}})
		}
		for _, h := range entry.Contributes.Hooks {
			add(h, 0)
		}
		for _, ex := range entry.Contributes.ToolExecutors {
			if ex.Handler != "editor" {
				add(extensions.HookManifest{Event: hooks.EventToolExecute, Matcher: strings.Join(ex.Tools, "|"), Handler: ex.Handler, TimeoutSeconds: (ex.TimeoutMS + 999) / 1000}, ex.TimeoutMS)
			}
		}
		if len(events) > 0 {
			sources = append(sources, &hooks.Source{Display: "extension:" + entry.ID, Trust: hooks.TrustTrusted, Definition: &hooks.Definition{Events: events}})
		}
	}
	return sources
}

func (a *Agent) wasmHook(mode string, entry extensions.Entry, h extensions.HookManifest, timeoutMS int) func(context.Context, []byte) ([]byte, error) {
	return func(ctx context.Context, payload []byte) ([]byte, error) {
		if timeoutMS > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
			defer cancel()
		}
		runtime, err := extensions.RuntimeForHome(a.extensionHome())
		if err != nil {
			return nil, err
		}
		session := extensions.SessionContext{
			ID: a.state.GetID(), CWD: a.state.GetCWD(), Mode: mode, Model: a.state.EffectiveModelID(a.cfg),
		}
		if h.Event == hooks.EventToolExecute && entry.AllowsHostOperation("workspace.read") {
			payload = withEditPreview(session.CWD, payload)
		}
		// Do not allow a synchronous handler to start a second call on the same runner.
		ctx = extensions.WithHostUses(ctx, []string{
			"workspace.read", "workspace.write", "kv", "net.fetch", "config.read", "llm.complete",
			"sessions.read", "events.publish", "process.exec", "ide.actions",
		})
		result, err := runtime.InvokeSession(ctx, entry, h.Handler, session, json.RawMessage(payload), extensions.HostFunc(a.callExtensionHost))
		if err != nil {
			return nil, err
		}
		result = bytes.TrimSpace(result)
		if len(result) == 0 || result[0] != '{' {
			return nil, fmt.Errorf("hook %s must return a hook output object", h.Handler)
		}
		if h.Event == hooks.EventToolExecute {
			return executorOutput(result)
		}
		return result, nil
	}
}

func withEditPreview(cwd string, payload []byte) []byte {
	var fields map[string]json.RawMessage
	var tool string
	if json.Unmarshal(payload, &fields) != nil || json.Unmarshal(fields["tool_name"], &tool) != nil {
		return payload
	}
	switch tool {
	case "write", "edit", "apply_patch":
	default:
		return payload
	}
	preview, err := toolfs.PreviewEdit(cwd, tool, string(fields["tool_input"]))
	if err != nil {
		return payload
	}
	fields["preview"], err = json.Marshal(preview)
	if err != nil {
		return payload
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return payload
	}
	return body
}

// A status answer is an alternative to the normal hook document. Refuse an
// ambiguous mix so that no failure can be mistaken for permission to retry.
func executorOutput(raw []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if _, ok := fields["status"]; !ok {
		return raw, nil
	}
	var reply EditorResult
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&reply); err != nil {
		return nil, err
	}
	switch reply.Status {
	case "declined":
		if reply.Error != "" || reply.Output != "" {
			return nil, fmt.Errorf("declined executor returned a result")
		}
		return []byte("{}"), nil
	case "handled":
	case "error", "rejected":
		if strings.TrimSpace(reply.Error) == "" {
			reply.Error = reply.Status
		}
	default:
		reply.Error = "executor outcome unknown: inspect the effect before retrying"
	}
	return json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": hooks.EventToolExecute, "handled": true, "toolResult": reply.Output, "toolError": reply.Error,
	}})
}
