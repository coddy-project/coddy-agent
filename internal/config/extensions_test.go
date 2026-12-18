package config_test

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestExtensionChannelPolicyValidationAndRoundTrip(t *testing.T) {
	cfg := &config.Config{}
	workspace := t.TempDir()
	disabled := false
	cfg.Extensions.Channels = map[string]config.ExtensionChannelPolicy{
		"max/prod": {
			SchedulerNotices: []config.SchedulerNoticeRoute{{Job: "daily", Workspace: workspace, UserID: "u1"}}, BackgroundNotices: true,
			Admins: []string{"u1"}, ResumeAll: []string{"u1"}, DefaultAccess: "deny", RequireWorkspace: true,
			Chats: map[string]config.ExtensionChannelChatPolicy{"g1": {Access: "allow", Users: []string{"u2"}, ResumeAll: []string{"u1"}, Workspace: workspace, Presentation: &config.ExtensionChannelPresentation{Steps: &disabled, Reasoning: &disabled}}},
		},
	}
	if err := cfg.Extensions.Validate(); err != nil {
		t.Fatal(err)
	}
	back := config.JSONDTOToConfig(config.ConfigToJSONDTO(cfg), config.Paths{})
	policy := back.Extensions.Channels["max/prod"]
	cfg.Extensions.Channels["max/prod"].SchedulerNotices[0].Job = "changed"
	if len(policy.SchedulerNotices) != 1 || policy.SchedulerNotices[0].Job != "daily" || !policy.BackgroundNotices {
		t.Fatal(policy)
	}
	if len(policy.Admins) != 1 || policy.Admins[0] != "u1" || policy.Chats["g1"].Workspace != workspace || !policy.RequireWorkspace {
		t.Fatalf("policy after round trip %+v", policy)
	}
	if users := policy.Chats["g1"].Users; len(users) != 1 || users[0] != "u2" {
		t.Fatalf("users after round trip %v", users)
	}
	cfg.Extensions.Channels["max/prod"].ResumeAll[0] = "changed"
	cfg.Extensions.Channels["max/prod"].Chats["g1"].ResumeAll[0] = "changed"
	if len(policy.ResumeAll) != 1 || policy.ResumeAll[0] != "u1" || len(policy.Chats["g1"].ResumeAll) != 1 || policy.Chats["g1"].ResumeAll[0] != "u1" {
		t.Fatalf("resume_all after round trip %+v", policy)
	}
	presentation := policy.Chats["g1"].Presentation
	if presentation == nil || presentation.Steps == nil || *presentation.Steps || presentation.Reasoning == nil || *presentation.Reasoning {
		t.Fatalf("presentation after round trip %+v", presentation)
	}
}

func TestExtensionChannelPolicyRejectsBadAccessAndRelativeWorkspace(t *testing.T) {
	cfg := &config.Config{}
	cfg.Extensions.Channels = map[string]config.ExtensionChannelPolicy{
		"max/prod": {DefaultAccess: "everyone"},
	}
	if err := cfg.Extensions.Validate(); err == nil || !strings.Contains(err.Error(), "allow, deny or admins") {
		t.Fatalf("invalid access error = %v", err)
	}
	cfg.Extensions.Channels["max/prod"] = config.ExtensionChannelPolicy{Chats: map[string]config.ExtensionChannelChatPolicy{
		"g1": {Workspace: "relative"},
	}}
	if err := cfg.Extensions.Validate(); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative workspace error = %v", err)
	}
}

func TestExtensionChannelPolicyAcceptsAdminsAndValidatesUsers(t *testing.T) {
	cfg := &config.Config{Extensions: config.ExtensionsConfig{Channels: map[string]config.ExtensionChannelPolicy{
		"max/prod": {DefaultAccess: "admins", Chats: map[string]config.ExtensionChannelChatPolicy{
			"g1": {Access: "admins"},
			"g2": {Users: []string{"u2", "u2"}},
		}},
	}}}
	if err := cfg.Extensions.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate user") {
		t.Fatalf("duplicate users error = %v", err)
	}
	policy := cfg.Extensions.Channels["max/prod"]
	policy.Chats["g2"] = config.ExtensionChannelChatPolicy{Users: []string{"u2"}}
	cfg.Extensions.Channels["max/prod"] = policy
	if err := cfg.Extensions.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestJSONDTOToConfigNil(t *testing.T) {
	cfg := config.JSONDTOToConfig(nil, config.Paths{Home: "home"})
	if cfg == nil || cfg.Paths.Home != "home" {
		t.Fatalf("nil DTO config = %+v", cfg)
	}
}

func TestResumeAllRequiresUniqueChannelAdmins(t *testing.T) {
	for _, p := range []config.ExtensionChannelPolicy{
		{Admins: []string{"a"}, ResumeAll: []string{"a", "a"}},
		{Admins: []string{"a"}, Chats: map[string]config.ExtensionChannelChatPolicy{"g": {ResumeAll: []string{"b"}}}},
	} {
		cfg := config.ExtensionsConfig{Channels: map[string]config.ExtensionChannelPolicy{"max/prod": p}}
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "resume_all") {
			t.Fatalf("bad resume_all accepted: %v", err)
		}
	}
}
