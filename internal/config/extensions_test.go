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
			Admins: []string{"u1"}, DefaultAccess: "deny",
			Chats: map[string]config.ExtensionChannelChatPolicy{"g1": {Access: "allow", Workspace: workspace, Presentation: &config.ExtensionChannelPresentation{Steps: &disabled, Reasoning: &disabled}}},
		},
	}
	if err := cfg.Extensions.Validate(); err != nil {
		t.Fatal(err)
	}
	back := config.JSONDTOToConfig(config.ConfigToJSONDTO(cfg), config.Paths{})
	policy := back.Extensions.Channels["max/prod"]
	if len(policy.Admins) != 1 || policy.Admins[0] != "u1" || policy.Chats["g1"].Workspace != workspace {
		t.Fatalf("policy after round trip %+v", policy)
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
	if err := cfg.Extensions.Validate(); err == nil || !strings.Contains(err.Error(), "allow or deny") {
		t.Fatalf("invalid access error = %v", err)
	}
	cfg.Extensions.Channels["max/prod"] = config.ExtensionChannelPolicy{Chats: map[string]config.ExtensionChannelChatPolicy{
		"g1": {Workspace: "relative"},
	}}
	if err := cfg.Extensions.Validate(); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative workspace error = %v", err)
	}
}

func TestJSONDTOToConfigNil(t *testing.T) {
	cfg := config.JSONDTOToConfig(nil, config.Paths{Home: "home"})
	if cfg == nil || cfg.Paths.Home != "home" {
		t.Fatalf("nil DTO config = %+v", cfg)
	}
}
