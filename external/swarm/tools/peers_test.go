//go:build swarm

package swarmtools

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestPeerToolsRequireConfiguredJoin(t *testing.T) {
	cfg := &config.Config{}
	cfg.Swarm.Enabled = true
	tools := map[string]*tooling.Tool{}
	register := func(tool *tooling.Tool) { tools[tool.Definition.Name] = tool }
	RegisterTools(register, cfg)
	for _, name := range []string{"swarm_peers", "swarm_message", "swarm_inbox"} {
		if tools[name] != nil {
			t.Fatalf("%s is exposed without a join", name)
		}
	}
	clear(tools)
	cfg.Swarm.Enabled = false
	cfg.Swarm.Join = []config.SwarmJoin{{URL: "http://parent.invalid", PairingToken: "not-a-client-token"}}
	RegisterTools(register, cfg)
	if len(tools) != 4 || tools["swarm_message"] == nil || tools["swarm_peers"] == nil || tools["swarm_inbox"] == nil || tools["swarm_dispatch"] == nil {
		t.Fatalf("expected peer tools and restricted dispatch for a join-only agent, got %v", tools)
	}
	if !tools["swarm_peers"].ReadOnly {
		t.Error("listing siblings should be read-only")
	}
	for name, args := range map[string]string{"swarm_message": `{"to":"bob","message":"hello"}`, "swarm_inbox": `{}`} {
		if !tools[name].RequiresPermission || tools[name].ReadOnly {
			t.Errorf("%s must require permission to mutate a node inbox", name)
		}
		for _, env := range []tooling.Env{{SubagentDepth: 1}, {Confined: true}} {
			_, err := tools[name].Execute(t.Context(), args, &env)
			if err == nil || !strings.Contains(err.Error(), "child or confined") {
				t.Errorf("%s accepted child or confined context: %v", name, err)
			}
		}
	}
	out, err := tools["swarm_peers"].Execute(t.Context(), `{}`, &tooling.Env{})
	if err != nil || out != `{"joins":[]}` {
		t.Fatalf("unexpected result with no active join: %q, %v", out, err)
	}
}
