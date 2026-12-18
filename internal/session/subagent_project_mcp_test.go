package session

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
)

func TestSubagentProjectMCPTrustAndSelection(t *testing.T) {
	root := t.TempDir()
	cfg := reloadTestConfig(t)
	cfg.MCP.ProjectTrust = config.ProjectTrustAsk
	approved := gatedMCPServer("approved", filepath.Join(root, "approved-started"), "")
	held := gatedMCPServer("held", filepath.Join(root, "held-started"), "")
	unlisted := gatedMCPServer("unlisted", filepath.Join(root, "unlisted-started"), "")
	for _, srv := range []config.MCPServerConfig{approved, held, unlisted} {
		if err := config.UpsertMCPJSONServer(config.MCPJSONPath(root), srv.Name, config.MCPJSONFromServer(srv)); err != nil {
			t.Fatal(err)
		}
	}
	if err := mcp.NewTrustStore(cfg.Paths.Home).Approve(root, config.MCPJSONPath(root), approved); err != nil {
		t.Fatal(err)
	}
	if err := mcp.NewTrustStore(cfg.Paths.Home).Approve(root, config.MCPJSONPath(root), unlisted); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, mcpTestSender{}, nil, slog.Default(), t.TempDir(), nil)
	st := &State{ID: "sess_test_project", CWD: root}
	defer st.CloseAll()
	mgr.connectProjectSubagentMCP(context.Background(), st, []string{"approved__probe", "held__probe"})
	if got := clientNames(st); len(got) != 1 || got[0] != "approved" {
		t.Fatalf("clients = %v, want approved only", got)
	}
	if spawns(filepath.Join(root, "held-started")) != 0 || spawns(filepath.Join(root, "unlisted-started")) != 0 {
		t.Fatal("held or unlisted server started")
	}
}
