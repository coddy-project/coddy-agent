package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func (m *Manager) publishExtensionSessionEvent(eventType, sessionID string) {
	if m == nil {
		return
	}
	cfg := m.Cfg()
	if cfg != nil {
		extensions.EventBusForHome(cfg.Paths.Home).Publish(eventType, map[string]any{"session_id": sessionID})
	}
}

func (m *Manager) AppendSessionMessage(ctx context.Context, sessionID, role, content string) error {
	if role != string(llm.RoleUser) && role != string(llm.RoleAssistant) {
		return errors.New("message role must be user or assistant")
	}
	if strings.TrimSpace(content) == "" || len(content) > 1<<20 {
		return errors.New("message content must be nonempty and at most 1 MiB")
	}
	state, err := m.LoadHTTPSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if state == nil {
		return errors.New("session does not exist")
	}
	state.AddMessage(llm.Message{Role: llm.Role(role), Content: content, Model: state.EffectiveModelID(m.Cfg()), CreatedAt: time.Now().UTC().Format(time.RFC3339)})
	if m.server != nil {
		updateType := acp.UpdateTypeAgentMessageChunk
		if role == string(llm.RoleUser) {
			updateType = acp.UpdateTypeUserMessageChunk
		}
		_ = m.server.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
			SessionUpdate: updateType,
			Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: content},
			MessageID:     acp.MessageID(len(state.GetMessages()) - 1),
		})
	}
	if cfg := m.Cfg(); cfg != nil {
		extensions.EventBusForHome(cfg.Paths.Home).Publish("message.appended", map[string]any{"session_id": sessionID, "role": role, "bytes": len(content)})
	}
	return nil
}

var interactiveAnswerers struct {
	sync.RWMutex
	question   func(string, string, *acp.QuestionResult) bool
	permission func(string, string, *acp.PermissionResult) bool
}

func RegisterInteractiveQuestionAnswerer(answer func(string, string, *acp.QuestionResult) bool) {
	interactiveAnswerers.Lock()
	interactiveAnswerers.question = answer
	interactiveAnswerers.Unlock()
}

func RegisterInteractivePermissionAnswerer(answer func(string, string, *acp.PermissionResult) bool) {
	interactiveAnswerers.Lock()
	interactiveAnswerers.permission = answer
	interactiveAnswerers.Unlock()
}

func AnswerInteractiveQuestion(sessionID, requestID string, result *acp.QuestionResult) error {
	interactiveAnswerers.RLock()
	answer := interactiveAnswerers.question
	interactiveAnswerers.RUnlock()
	if answer == nil || !answer(sessionID, requestID, result) {
		return errors.New("question is not waiting")
	}
	return nil
}

func AnswerInteractivePermission(sessionID, callID string, result *acp.PermissionResult) error {
	interactiveAnswerers.RLock()
	answer := interactiveAnswerers.permission
	interactiveAnswerers.RUnlock()
	if answer == nil || !answer(sessionID, callID, result) {
		return errors.New("permission prompt is not waiting")
	}
	return nil
}
