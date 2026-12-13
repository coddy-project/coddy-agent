package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.RunWithConfigEnv("", m.Run))
}

func TestCLIAndNestedACPIgnoreInheritedConfig(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "config.yaml")
	want := map[string]string{
		path:                    "# parent config sentinel\nagent:\n  max_turns: 17\nmcp_servers: []\n",
		config.BackupPath(path): "# existing backup sentinel\nagent:\n  max_turns: 21\n",
	}
	for file, body := range want {
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := platform.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Login saves YAML; the ACP suite starts Coddy both directly and as a nested agent.
	cmd := exec.CommandContext(t.Context(), bin, "-test.run=^(TestProvidersLoginNeuralDeepStoresKeyAndWritesConfig|TestACPProviderE2EFeature)$")
	cmd.Env = append(cmd.Environ(), config.EnvCODDYConfig+"="+path, config.EnvCODDYHome+"="+t.TempDir(),
		"OPENAI_API_KEY=", "ANTHROPIC_API_KEY=")
	platform.AdaptCommand(cmd)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("CLI and ACP tests with inherited %s: %v\n%s", config.EnvCODDYConfig, err, output)
	}
	for file, body := range want {
		got, err := os.ReadFile(file)
		if err != nil || string(got) != body {
			t.Errorf("parent file %s did not survive unchanged (read error: %v)", file, err)
		}
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if _, ok := want[filepath.Join(parent, entry.Name())]; !ok {
			t.Errorf("unexpected file beside parent config: %s", entry.Name())
		}
	}
}
