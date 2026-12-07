package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

type extensionToolCallStackKey struct{}

func (a *Agent) CallExtensionTool(ctx context.Context, extensionID, name string, arguments json.RawMessage) (json.RawMessage, error) {
	entry, ok := extensions.FindEnabledEntry(a.extensionHome(), extensionID)
	if !ok || !entry.AllowsTool(name) {
		return nil, fmt.Errorf("tool %q is not granted to extension %s", name, extensionID)
	}
	stack, _ := ctx.Value(extensionToolCallStackKey{}).([]string)
	for _, active := range stack {
		if active == name {
			return nil, fmt.Errorf("recursive extension tool call to %q is refused", name)
		}
	}
	if len(stack) >= 4 {
		return nil, errors.New("extension tool call depth exceeds four")
	}
	ctx = context.WithValue(ctx, extensionToolCallStackKey{}, append(append([]string(nil), stack...), name))
	sender := a.server
	if sender == nil {
		sender = extensionUnavailableSender{}
	}
	state := a.state
	sessionDir := state.GetPersistedSessionDir()
	env := &tooling.Env{
		CWD:                 state.GetCWD(),
		SessionID:           state.GetID(),
		SessionDir:          sessionDir,
		PermissionMode:      effectivePermMode(state, a.cfg),
		Sender:              sender,
		WorkspaceIgnoreDirs: extensions.WorkspaceIgnoreDirs(a.extensionHome()),
		AttachResultDisplay: a.attachToolDisplay,
		PublishFileEdit:     a.publishFileEdit,
		AttachImage:         a.attachToolImage,
		ImageRefusal:        a.toolImageRefusal,
	}
	if a.cfg != nil {
		env.CommandAllowlist = append([]string(nil), a.cfg.Tools.CommandAllowlist...)
		env.SSHConnectTimeout = a.cfg.Tools.SSHConnectTimeout
		env.ConfigPath = a.cfg.Paths.ConfigPath
		env.ConfigHome = a.cfg.Paths.Home
		env.ConfigCWD = a.cfg.Paths.CWD
		env.OutputLineLimits = a.cfg.Tools.OutputLimits.AsMap()
		env.Background = a.backgroundPool(sessionDir)
		env.BackgroundEnabled = a.cfg.Tools.Background.ResolvedEnabled()
		env.WebSearch = webSearchSettings(a.cfg)
		env.PreviewServer = previewServerSettings(a.cfg)
		env.PreviewPublish = previewPublishSettings(a.cfg)
		env.CanvasProjectTrust = a.cfg.Tools.Canvas.ResolvedProjectTrust()
		httpRequestEnv(env, a.cfg)
	}
	result, err := a.executeToolCall(ctx, llm.ToolCall{ID: "call_ext_" + session.NewSessionID(), Name: name, InputJSON: string(arguments)}, env, state.EffectiveMode(), state.GetID(), false)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"content": result, "is_error": false})
}

func (a *Agent) stopExtensionSession(sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = a.state.GetID()
	}
	runner, ok := a.subagentRuntime.(interface{ HandleSessionCancel(acp.SessionCancelParams) })
	if !ok {
		return errors.New("session cancellation is unavailable")
	}
	runner.HandleSessionCancel(acp.SessionCancelParams{SessionID: sessionID})
	return nil
}

func (a *Agent) appendExtensionSessionMessage(sessionID, role, content string) error {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = a.state.GetID()
	}
	runner, ok := a.subagentRuntime.(interface {
		AppendSessionMessage(context.Context, string, string, string) error
	})
	if !ok {
		return errors.New("session appends are unavailable")
	}
	return runner.AppendSessionMessage(context.Background(), sessionID, role, content)
}

func (a *Agent) answerExtensionPermission(sessionID, callID string, data json.RawMessage) error {
	var body struct {
		Outcome  string `json:"outcome"`
		OptionID string `json:"option_id"`
		Reason   string `json:"reason,omitempty"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return err
	}
	return session.AnswerInteractivePermission(sessionID, callID, &acp.PermissionResult{Outcome: body.Outcome, OptionID: body.OptionID, Reason: body.Reason})
}

func (a *Agent) answerExtensionQuestion(owner, sessionID, requestID string, data json.RawMessage) error {
	var result acp.QuestionResult
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	if err := session.AnswerInteractiveQuestion(sessionID, requestID, &result); err == nil {
		return nil
	}
	return extensions.QuestionBrokerForHome(a.extensionHome()).Answer(owner, sessionID, requestID, data)
}

type extensionUnavailableSender struct{}

func (extensionUnavailableSender) SendSessionUpdate(string, interface{}) error { return nil }
func (extensionUnavailableSender) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return nil, errors.New("no interactive permission surface is available")
}
func (extensionUnavailableSender) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return nil, errors.New("no interactive question surface is available")
}
