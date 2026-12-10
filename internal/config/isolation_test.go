package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func TestTestsIgnoreInheritedConfig(t *testing.T) {
	parent := t.TempDir()
	// Loading this file by mistake would migrate the legacy key and leave backups.
	const body = "# parent config sentinel\nagent:\n  max_turns: 17\nmcp_servers: []\n"
	path := writeConfig(t, parent, body)
	bin, err := platform.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Exercise startup isolation with existing tests that use Home resolution,
	// including a read-only check and a load that can write to the chosen path.
	cmd := exec.CommandContext(t.Context(), bin, "-test.run=^(TestCheckMissingFileIsAnError|TestAWorkspaceConfigIsNotRead)$")
	cmd.Env = append(cmd.Environ(), EnvCODDYConfig+"="+path, EnvCODDYHome+"="+t.TempDir(),
		"OPENAI_API_KEY=", "ANTHROPIC_API_KEY=")
	platform.AdaptCommand(cmd)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("tests with inherited %s: %v\n%s", EnvCODDYConfig, err, output)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Errorf("parent config was changed:\n%s", got)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != filepath.Base(path) {
			t.Errorf("unexpected file beside parent config: %s", entry.Name())
		}
	}
}

func TestConfigPathPrecedence(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	fixture := func(dir string, turns int) string {
		return writeConfig(t, dir, fmt.Sprintf("agent:\n  max_turns: %d\n", turns))
	}
	homeConfig := fixture(home, 11)
	envConfig := fixture(t.TempDir(), 22)
	flagConfig := fixture(t.TempDir(), 33)
	t.Setenv(EnvCODDYHome, home)
	t.Setenv(EnvCODDYCWD, cwd)
	for _, tc := range []struct {
		name, explicit, env, wantPath string
		wantTurns                     int
	}{
		{name: "explicit over environment", explicit: flagConfig, env: envConfig, wantPath: flagConfig, wantTurns: 33},
		{name: "environment over home", env: envConfig, wantPath: envConfig, wantTurns: 22},
		{name: "home fallback", wantPath: homeConfig, wantTurns: 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvCODDYConfig, tc.env)
			cfg, err := LoadFromCLI(CLIPaths{Config: tc.explicit})
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Paths.ConfigPath != tc.wantPath || cfg.Agent.MaxTurns != tc.wantTurns {
				t.Fatalf("loaded %s with max_turns %d, want %s with max_turns %d", cfg.Paths.ConfigPath, cfg.Agent.MaxTurns, tc.wantPath, tc.wantTurns)
			}
		})
	}
}
