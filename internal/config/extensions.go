package config

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ExtensionsConfig declares operator-approved extension packages. A path is
// approved as bytes at load time; an existing different digest is never
// replaced automatically.
type ExtensionsConfig struct {
	Packages []ExtensionPackageConfig          `yaml:"packages,omitempty" json:"packages,omitempty"`
	Channels map[string]ExtensionChannelPolicy `yaml:"channels,omitempty" json:"channels,omitempty"`
}

// SchedulerNoticeRoute is chosen by the operator. An empty workspace names
// a user job, never a project with the same job ID.
type SchedulerNoticeRoute struct {
	Job       string `yaml:"job" json:"job"`
	Workspace string `yaml:"workspace,omitempty" json:"workspace,omitempty"`
	UserID    string `yaml:"user_id" json:"user_id"`
	ChatID    string `yaml:"chat_id,omitempty" json:"chat_id,omitempty"`
	TargetID  string `yaml:"target_id,omitempty" json:"target_id,omitempty"`
}

type ExtensionChannelPolicy struct {
	SchedulerNotices  []SchedulerNoticeRoute                `yaml:"scheduler_notices,omitempty" json:"scheduler_notices,omitempty"`
	BackgroundNotices bool                                  `yaml:"background_notices,omitempty" json:"background_notices,omitempty"`
	ResumeAll         []string                              `yaml:"resume_all,omitempty" json:"resume_all,omitempty"`
	Admins            []string                              `yaml:"admins,omitempty" json:"admins,omitempty"`
	DefaultAccess     string                                `yaml:"default_access,omitempty" json:"default_access,omitempty"`
	RequireWorkspace  bool                                  `yaml:"require_workspace,omitempty" json:"require_workspace,omitempty"`
	Chats             map[string]ExtensionChannelChatPolicy `yaml:"chats,omitempty" json:"chats,omitempty"`
}

type ExtensionChannelChatPolicy struct {
	ResumeAll    []string                      `yaml:"resume_all,omitempty" json:"resume_all,omitempty"`
	Access       string                        `yaml:"access,omitempty" json:"access,omitempty"`
	Users        []string                      `yaml:"users,omitempty" json:"users,omitempty"`
	Workspace    string                        `yaml:"workspace,omitempty" json:"workspace,omitempty"`
	Presentation *ExtensionChannelPresentation `yaml:"presentation,omitempty" json:"presentation,omitempty"`
}

// ExtensionChannelPresentation narrows what a chat receives without changing
// the technical capabilities declared by the extension. Nil keeps current behavior.
type ExtensionChannelPresentation struct {
	Steps     *bool `yaml:"steps,omitempty" json:"steps,omitempty"`
	Narrative *bool `yaml:"narrative,omitempty" json:"narrative,omitempty"`
	Cards     *bool `yaml:"cards,omitempty" json:"cards,omitempty"`
	Reasoning *bool `yaml:"reasoning,omitempty" json:"reasoning,omitempty"`
}

func (e ExtensionsConfig) Validate() error {
	for id, policy := range e.Channels {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("extensions.channels: channel id must not be empty")
		}
		if err := validateExtensionAccess(policy.DefaultAccess); err != nil {
			return fmt.Errorf("extensions.channels.%s.default_access: %w", id, err)
		}
		for _, route := range policy.SchedulerNotices {
			if strings.TrimSpace(route.Job) == "" || strings.TrimSpace(route.UserID) == "" || route.Workspace != "" && !filepath.IsAbs(route.Workspace) || route.ChatID != "" && strings.TrimSpace(route.ChatID) == "" {
				return fmt.Errorf("extensions.channels.%s.scheduler_notices: expected job, user_id and an absolute project workspace if supplied", id)
			}
		}
		seen := map[string]bool{}
		for _, admin := range policy.Admins {
			if strings.TrimSpace(admin) == "" || seen[admin] {
				return fmt.Errorf("extensions.channels.%s.admins: empty or duplicate administrator", id)
			}
			seen[admin] = true
		}
		if err := validateResumeAll(policy.ResumeAll, seen); err != nil {
			return fmt.Errorf("extensions.channels.%s.resume_all: %w", id, err)
		}
		for chatID, chat := range policy.Chats {
			if err := validateResumeAll(chat.ResumeAll, seen); err != nil {
				return fmt.Errorf("extensions.channels.%s.chats.%s.resume_all: %w", id, chatID, err)
			}
			if strings.TrimSpace(chatID) == "" {
				return fmt.Errorf("extensions.channels.%s.chats: chat id must not be empty", id)
			}
			if err := validateExtensionAccess(chat.Access); err != nil {
				return fmt.Errorf("extensions.channels.%s.chats.%s.access: %w", id, chatID, err)
			}
			seenUsers := map[string]bool{}
			for _, userID := range chat.Users {
				if strings.TrimSpace(userID) == "" || seenUsers[userID] {
					return fmt.Errorf("extensions.channels.%s.chats.%s.users: empty or duplicate user", id, chatID)
				}
				seenUsers[userID] = true
			}
			if chat.Workspace != "" && !filepath.IsAbs(chat.Workspace) {
				return fmt.Errorf("extensions.channels.%s.chats.%s.workspace: must be an absolute path", id, chatID)
			}
		}
	}
	return nil
}

func validateResumeAll(ids []string, admins map[string]bool) error {
	seen := map[string]bool{}
	for _, id := range ids {
		if !admins[id] || seen[id] {
			return fmt.Errorf("expected unique user ids from admins, got %q", id)
		}
		seen[id] = true
	}
	return nil
}

func validateExtensionAccess(access string) error {
	switch access {
	case "", "allow", "deny", "admins":
		return nil
	default:
		return fmt.Errorf("must be allow, deny or admins")
	}
}

func cloneExtensionChannels(channels map[string]ExtensionChannelPolicy) map[string]ExtensionChannelPolicy {
	if channels == nil {
		return nil
	}
	out := make(map[string]ExtensionChannelPolicy, len(channels))
	for id, policy := range channels {
		policy.SchedulerNotices = append([]SchedulerNoticeRoute(nil), policy.SchedulerNotices...)
		policy.ResumeAll = append([]string(nil), policy.ResumeAll...)
		policy.Admins = append([]string(nil), policy.Admins...)
		if policy.Chats != nil {
			chats := make(map[string]ExtensionChannelChatPolicy, len(policy.Chats))
			for chatID, chat := range policy.Chats {
				chat.ResumeAll = append([]string(nil), chat.ResumeAll...)
				chat.Users = append([]string(nil), chat.Users...)
				if chat.Presentation != nil {
					presentation := *chat.Presentation
					presentation.Steps = cloneBoolPtr(presentation.Steps)
					presentation.Narrative = cloneBoolPtr(presentation.Narrative)
					presentation.Cards = cloneBoolPtr(presentation.Cards)
					presentation.Reasoning = cloneBoolPtr(presentation.Reasoning)
					chat.Presentation = &presentation
				}
				chats[chatID] = chat
			}
			policy.Chats = chats
		}
		out[id] = policy
	}
	return out
}

type ExtensionPackageConfig struct {
	Path    string `yaml:"path" json:"path"`
	Enabled *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
}

func (p ExtensionPackageConfig) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

func cloneExtensionPackages(packages []ExtensionPackageConfig) []ExtensionPackageConfig {
	out := make([]ExtensionPackageConfig, len(packages))
	copy(out, packages)
	for index := range out {
		out[index].Enabled = cloneBoolPtr(out[index].Enabled)
	}
	return out
}
