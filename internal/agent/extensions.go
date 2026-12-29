package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func (a *Agent) registerExtensionTools() {
	if a == nil || a.cfg == nil || a.cfg.Paths.Home == "" {
		return
	}
	host := extensions.HostFunc(a.callExtensionHost)
	if _, err := extensions.RegisterTools(a.registry, a.cfg.Paths.Home, host); err != nil && a.log != nil {
		a.log.Warn("extension tools were not registered", "error", err)
	}
}

func (a *Agent) publishExtensionEvent(eventType string, data any) {
	if a.extensionHome() == "" {
		return
	}
	if fields, ok := data.(map[string]any); ok {
		if id, ok := fields["session_id"].(string); ok {
			extensionviews.Publish(a.extensionHome(), id, eventType, fields)
		}
	}
	extensions.EventBusForHome(a.extensionHome()).Publish(eventType, data)
}

func (a *Agent) publishFileEdit(event, path, before, after string) {
	if event == "file.edit_applied" {
		extensionviews.Edit(a.extensionHome(), a.state.GetID(), a.state.GetCWD(), path, before, after)
	}
	a.publishExtensionEvent(event, extensions.FileEditEventData(a.state.GetID(), "", path, int64(len([]byte(before))), int64(len([]byte(after)))))
}

func (a *Agent) callExtensionHost(ctx context.Context, request extensions.HostRequest) (json.RawMessage, error) {
	if a == nil || a.cfg == nil || a.state == nil {
		return nil, errors.New("extension host is unavailable")
	}
	if request.Operation == "llm.models" {
		return json.Marshal(map[string]any{"models": a.cfg.ChatModels()})
	}
	host := &extensions.LocalHost{
		Home:            a.cfg.Paths.Home,
		CWD:             a.state.GetCWD(),
		SwitchWorkspace: a.workspaceSwitcher,
		ReadSession: func() any {
			return map[string]any{"id": a.state.GetID(), "cwd": a.state.GetCWD(), "mode": a.state.GetMode(), "messages": a.state.GetMessages()}
		},
		PromptSession:    a.promptExtensionSession,
		CallTool:         a.CallExtensionTool,
		StopSession:      a.stopExtensionSession,
		AppendMessage:    a.appendExtensionSessionMessage,
		AnswerPermission: a.answerExtensionPermission,
		AnswerQuestion:   a.answerExtensionQuestion,
		TitleSession: func(title string) error {
			state := sessionStatePtr(a.state)
			if state == nil {
				return errors.New("the session has no title store")
			}
			state.SetTitlePinnedIfUnset(title)
			return nil
		},
		WriteAsset: a.writeExtensionAsset,
		ReadConfig: func(path string) (any, error) {
			if path == "" {
				path = "/"
			}
			value, err := config.ReadConfigPath(a.cfg.Paths, path)
			if err != nil || value == nil {
				return nil, err
			}
			return value.Value, nil
		},
		Complete: a.completeExtensionLLM,
		Events:   extensions.EventBusForHome(a.cfg.Paths.Home),
	}
	return host.Call(ctx, request)
}

func (a *Agent) promptExtensionSession(ctx context.Context, sessionID, text string) (any, error) {
	runner, ok := a.subagentRuntime.(interface {
		HandleSessionPromptWithSender(context.Context, acp.SessionPromptParams, acp.UpdateSender, *session.PromptRunOpts) (*acp.SessionPromptResult, error)
	})
	if !ok {
		return nil, errors.New("the session manager cannot accept extension prompts")
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID = a.state.GetID()
	}
	return runner.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{
		SessionID: sessionID, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
	}, a.server, &session.PromptRunOpts{NonUserPrompt: true})
}

func (a *Agent) writeExtensionAsset(name, mimeType string, data []byte) (string, error) {
	dir := a.state.GetPersistedSessionDir()
	if dir == "" {
		return "", errors.New("the session has no asset store")
	}
	return session.SaveToolFileAsset(dir, name, mimeType, data)
}

type extensionLLMRequest struct {
	Model       string        `json:"model,omitempty"`
	Messages    []llm.Message `json:"messages,omitempty"`
	RawPrompt   *string       `json:"raw_prompt,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	NoThinking  bool          `json:"no_thinking,omitempty"`
	Stop        []string      `json:"stop,omitempty"`
	TimeoutMS   int           `json:"timeout_ms,omitempty"`
}

func (a *Agent) completeExtensionLLM(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var request extensionLLMRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, err
	}
	if request.RawPrompt == nil && len(request.Messages) == 0 {
		return nil, errors.New("llm.complete requires messages")
	}
	model := request.Model
	if model == "" {
		model = a.state.EffectiveModelID(a.cfg)
	}
	resolved, err := a.cfg.ResolveLLM(model)
	if err != nil {
		return nil, err
	}
	input := a.turnProviderInput(resolved)
	input.SessionID = ""
	input.RetryDisabled = true
	if request.MaxTokens > 0 {
		input.MaxTokens = request.MaxTokens
	}
	if request.Temperature != nil {
		input.Temperature = *request.Temperature
		input.TemperatureSet = true
	}
	if request.NoThinking {
		input.ReasoningEffort = "off"
	}
	makeProvider := a.providerFactory
	if makeProvider == nil {
		makeProvider = llm.NewProvider
	}
	provider, err := makeProvider(input)
	if err != nil {
		return nil, err
	}
	timeout := 30 * time.Second
	if request.TimeoutMS > 0 {
		if request.TimeoutMS > 300000 {
			return nil, fmt.Errorf("timeout_ms exceeds 300000")
		}
		timeout = time.Duration(request.TimeoutMS) * time.Millisecond
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if request.RawPrompt != nil {
		completer, ok := llm.AsRawCompleter(provider)
		if !ok {
			return nil, errors.New("raw completion is not available on this provider")
		}
		response, err := completer.CompleteRaw(callCtx, *request.RawPrompt, request.Stop)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"content": response.Content, "response": response})
	}
	content := ""
	response, err := provider.Stream(callCtx, request.Messages, nil, func(chunk llm.StreamChunk) {
		content += chunk.TextDelta
	})
	if err != nil {
		return nil, err
	}
	if response != nil && response.Content != "" {
		content = response.Content
	}
	return json.Marshal(map[string]any{"content": content, "response": response})
}
