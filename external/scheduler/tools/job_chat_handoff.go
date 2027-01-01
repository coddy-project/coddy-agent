//go:build scheduler

package schedtools

import (
	"context"
	"errors"
	"fmt"

	"github.com/EvilFreelancer/coddy-agent/external/scheduler/internal/chatjson"
	schedservice "github.com/EvilFreelancer/coddy-agent/external/scheduler/service"
	"github.com/EvilFreelancer/coddy-agent/external/scheduler/storage"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/docs"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/statistics"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func chatHandoffProperty() map[string]any {
	return map[string]any{
		"type": "string", "enum": []any{"off", "this_chat", "new", "existing", "existing_and_new"},
		"description": "Separate patch from an interactive chat only. Off by default. Allow an Agent job to wake only this chat (same cwd), start new chats only, search and wake existing chats, or both, confined to its working folder. Requires explicit operator confirmation even in bypass.",
	}
}

// A grant is a separate transaction on reviewed bytes, never a job field a
// model, a checkout or an unattended permission mode can set on its own.
func setChatHandoff(ctx context.Context, raw string, cfg *config.Config, env *tooling.Env) (string, error) {
	if env == nil || !env.WakeableSession || env.SubagentDepth != 0 || env.Sender == nil || env.SessionID == "" || env.ToolCallID == "" {
		return "", errors.New("chat_handoff needs an interactive root chat and explicit operator approval")
	}
	var job, scope, mode string
	fields := map[string]any{"job_id": &job, "scope": &scope, "chat_handoff": &mode}
	if err := chatjson.Decode([]byte(raw), fields); err != nil || mode == "" {
		return "", errors.New("send chat_handoff with only job_id and optional scope, after saving the job")
	}
	op := toolService(cfg, env)
	addr, err := toolAddr(op, scope, job)
	if err != nil {
		return "", err
	}
	err = op.SetChatHandoff(addr, mode, env.SessionID, func(snap storage.JobSnapshot, grant schedservice.ChatGrant) error {
		action, detail, confirm, reject := chatAccessPrompt(env.Lang, mode, addr.Scope, snap, grant)
		resume := statistics.Pause(ctx)
		defer resume()
		result, err := env.Sender.RequestPermission(ctx, acp.PermissionRequestParams{
			SessionID:             env.SessionID,
			Forced:                true,
			SessionPermissionMode: config.PermModeAsk,
			ToolCall: acp.PermissionToolCall{
				// Do not reuse the ordinary patch gate's ID or its generic allow
				// option: a retried answer to that gate must not approve this one.
				ToolCallID: env.ToolCallID + "_chat_handoff",
				Title:      action,
				Name:       toolJobPatch,
				Kind:       "edit",
				Status:     "pending",
				Content:    []acp.ToolCallResultItem{{Type: "content", Content: acp.ContentBlock{Type: "text", Text: detail}}},
			},
			Options: []acp.PermissionOption{
				{OptionID: confirmChatAccess, Name: confirm, Kind: "allow_once"},
				{OptionID: permission.OptionReject, Name: reject, Kind: "reject_once"},
			},
		})
		if err != nil {
			return err
		}
		if result == nil || result.OptionID != confirmChatAccess || (result.Outcome != "selected" && result.Outcome != "allow") {
			return errors.New("scheduler chat access change not approved")
		}
		return ctx.Err()
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`{"object":"coddy.scheduler_job_patched","job_id":%q,"chat_handoff":%q}`, addr.ID, mode), nil
}

const confirmChatAccess = "allow_chat_handoff"

func chatAccessPrompt(lang, mode, scope string, snap storage.JobSnapshot, grant schedservice.ChatGrant) (action, detail, confirm, reject string) {
	ru := docs.Lang(lang) == "ru"
	text := func(en, ruText string) string {
		if ru {
			return ruText
		}
		return en
	}
	confirm, reject = text("Confirm change", "Подтвердить"), text("Reject", "Отклонить")
	switch mode {
	case "off":
		action = text("Revoke this job's chat access", "Отозвать доступ задания к чатам")
	case "this_chat":
		action = text("Allow tasks only in this chat", "Разрешить передачу задач только в этот чат") + " (" + grant.SessionID + ")"
	case "new":
		action = text("Allow only new chats", "Разрешить передачу задач только в новые чаты")
	case "existing":
		action = text("Allow search and delivery to eligible chats", "Разрешить поиск доступных чатов и передачу задач в них")
	case "existing_and_new":
		action = text("Allow search, delivery and new chats", "Разрешить поиск чатов, передачу задач и создание новых чатов")
	}
	detail = fmt.Sprintf("%s?\n%s %s/%q", action, text("Job", "Задание"), scope, grant.Job)
	if grant.Workspace != "" {
		detail += fmt.Sprintf("\n%s %q", text("Project", "Проект"), grant.Workspace)
	}
	if mode != "off" {
		detail += fmt.Sprintf("\n%s %q\n%s %s\n\n%s\n%q", text("Run folder", "Папка запуска"), grant.CWD, text("Revision", "Хеш"), snap.Digest, text("Job file (untrusted data)", "Файл задания (недоверенные данные)"), snap.Raw)
	}
	return action, detail, confirm, reject
}
