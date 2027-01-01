package tools

import (
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/preview"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/shell"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/ssh"
)

func TestTaskLaunchDescriptionSchemas(t *testing.T) {
	for _, tc := range []struct {
		tool     *tooling.Tool
		argument string
	}{
		{shell.RunCommandTool(), "command"}, {ssh.SSHRunCommandTool(), "command"},
		{preview.PreviewServerTool(), "path"}, {SpawnAgentTool(), "prompt"},
		{runEvalsTool(false, config.DefaultComputerUseConfig().Scripts), "code"},
	} {
		t.Run(tc.tool.Definition.Name, func(t *testing.T) {
			schema := tc.tool.Definition.InputSchema.(map[string]any)
			property, _ := schema["properties"].(map[string]any)["description"].(map[string]any)
			if property["type"] != "string" {
				t.Fatalf("description property = %v", property)
			}
			switch required := schema["required"].(type) {
			case []string:
				if slices.Contains(required, "description") {
					t.Fatal("description must be optional")
				}
			case []any:
				if slices.Contains(required, "description") {
					t.Fatal("description must be optional")
				}
			case nil:
			default:
				t.Fatalf("unexpected required schema: %v", required)
			}
			text, _ := property["description"].(string)
			for _, phrase := range []string{"3-5 words", "user's language", "before " + tc.argument, "task title"} {
				if !strings.Contains(text, phrase) {
					t.Errorf("guidance %q does not mention %q", text, phrase)
				}
			}
		})
	}
}
