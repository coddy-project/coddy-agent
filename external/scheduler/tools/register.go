//go:build scheduler

// Package schedtools registers coddy_scheduler_* tools when scheduler is enabled.
package schedtools

import (
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// RegisterTools registers scheduler maintenance tools (requires cfg.Scheduler enabled).
func RegisterTools(reg func(*tooling.Tool), cfg *config.Config) {
	if cfg == nil || !cfg.SchedulerEffectiveEnabled() {
		return
	}
	reg(jobsListTool(cfg))
	reg(jobGetTool(cfg))
	reg(jobPauseTool(cfg))
	reg(jobResumeTool(cfg))
	create, patch := jobCreateTool(cfg), jobPatchTool(cfg)
	create.Definition.Description += " Chat handoffs are off by default. To have an Agent job wake this chat, set cwd to this chat's folder. After saving, request chat_handoff via coddy_scheduler_job_patch (this_chat, new chats or eligible chats in the job folder). The operator must confirm."
	patch.Definition.Description += " To change chat access, send only job_id, optional scope and chat_handoff after saving. Editing the job invalidates the grant."
	properties := patch.Definition.InputSchema.(map[string]any)["properties"].(map[string]any)
	properties["chat_handoff"] = chatHandoffProperty()
	reg(create)
	reg(jobReplaceTool(cfg))
	reg(patch)
	reg(jobDeleteTool(cfg))
	reg(jobRunTool(cfg))
	reg(jobCancelTool(cfg))
	reg(jobRunsTool(cfg))
}

// UseUnattendedEditors keeps ordinary CRUD available to children without
// advertising a control that needs a person in a top-level chat.
func UseUnattendedEditors(r *tooling.Registry, cfg *config.Config) {
	if _, ok := r.Get(toolJobCreate); ok {
		r.Register(jobCreateTool(cfg))
	}
	if _, ok := r.Get(toolJobPatch); ok {
		r.Register(jobPatchTool(cfg))
	}
}
