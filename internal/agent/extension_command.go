package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

type extensionCommandStackKey struct{}

const maxExtensionCommandDepth = 8

// extensionCommandTimeout is a variable so tests can exercise the timeout
// without waiting for the production budget.
var extensionCommandTimeout = 2 * time.Minute

func extensionCommandStack(ctx context.Context, name string) (context.Context, error) {
	stack, _ := ctx.Value(extensionCommandStackKey{}).([]string)
	if len(stack) >= maxExtensionCommandDepth {
		return nil, fmt.Errorf("extension command depth exceeds %d", maxExtensionCommandDepth)
	}
	for _, active := range stack {
		if active == name {
			return nil, fmt.Errorf("extension command %q cannot invoke itself recursively", name)
		}
	}
	stack = append(append([]string(nil), stack...), name)
	return context.WithValue(ctx, extensionCommandStackKey{}, stack), nil
}

func (a *Agent) runExtensionCommand(ctx context.Context, typed, rawCommand string) (bool, string, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(typed), "/")
	if !ok {
		return false, "", nil
	}
	first, _ := utf8.DecodeRuneInString(rest)
	if rest == "" || unicode.IsSpace(first) {
		return false, "", nil
	}
	name := rest
	args := ""
	if cut := strings.IndexFunc(rest, unicode.IsSpace); cut >= 0 {
		name = rest[:cut]
		args = strings.TrimSpace(rest[cut:])
	}
	entry, ok := extensions.FindCommand(a.extensionHome(), name)
	if !ok {
		return false, "", nil
	}
	ctx, err := extensionCommandStack(ctx, name)
	if err != nil {
		return true, string(acp.StopReasonEndTurn), err
	}
	a.addUserCommandMessage(rawCommand)
	runtime, err := extensions.RuntimeForHome(a.extensionHome())
	if err != nil {
		return true, string(acp.StopReasonEndTurn), err
	}
	callCtx, cancel := context.WithTimeout(ctx, extensionCommandTimeout)
	response, err := runtime.InvokeSession(callCtx, entry, "command.run", extensions.SessionContext{
		ID: a.state.GetID(), CWD: a.state.GetCWD(), Mode: a.state.GetMode(), Model: a.state.EffectiveModelID(a.cfg),
	}, map[string]any{"command": name, "args": args}, extensions.HostFunc(a.callExtensionHost))
	cancel()
	text := ""
	if err != nil {
		text = err.Error()
	} else {
		var result struct {
			Message string `json:"message,omitempty"`
			Prompt  string `json:"prompt,omitempty"`
			Mode    string `json:"mode,omitempty"`
		}
		if err := json.Unmarshal(response, &result); err != nil {
			text = err.Error()
		} else {
			text = result.Message
			if result.Mode != "" {
				switch result.Mode {
				case "agent", "plan", "ask":
					a.state.SetMode(result.Mode)
				default:
					if _, found := extensions.FindMode(a.extensionHome(), result.Mode); !found {
						text = fmt.Sprintf("extension command %q selected unknown or disabled mode %q", name, result.Mode)
					} else {
						a.state.SetMode(result.Mode)
					}
				}
			}
			if result.Prompt != "" {
				stop, err := a.Run(ctx, []acp.ContentBlock{{Type: acp.ContentTypeText, Text: result.Prompt}})
				return true, stop, err
			}
		}
	}
	if a.server != nil && text != "" {
		_ = a.server.SendSessionUpdate(a.state.GetID(), acp.MessageChunkUpdate{
			SessionUpdate: acp.UpdateTypeAgentMessageChunk,
			Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: text},
		})
	}
	if text != "" {
		a.state.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: text, Model: a.state.EffectiveModelID(a.cfg), CreatedAt: time.Now().UTC().Format(time.RFC3339)})
	}
	return true, string(acp.StopReasonEndTurn), nil
}
