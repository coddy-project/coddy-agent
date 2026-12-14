package session

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
)

func TestWorkspaceGroupMCPReloadHonoursSelection(t *testing.T) {
	cfg := reloadTestConfig(t)
	cfg.MCP.ProjectTrust = config.ProjectTrustAllow
	cwd := t.TempDir()
	marker := filepath.Join(cwd, "unlisted-started")
	srv := gatedMCPServer("unlisted", marker, "")
	if err := config.UpsertMCPJSONServer(config.MCPJSONPath(cwd), srv.Name, config.MCPJSONFromServer(srv)); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, mcpTestSender{}, nil, slog.Default(), cwd, nil)
	child := &State{ID: "sess_group", CWD: cwd}
	defer child.CloseAll()
	child.SetSubagentMeta(SubagentMeta{ProjectMCPTools: []string{"selected__probe"}})
	if !mgr.applyConfiguredMCPReload(t.Context(), child) {
		t.Fatal("reload failed")
	}
	mgr.reconcileConfiguredMCPServer(t.Context(), child, mcp.NewTrustGate(cfg), mcp.ListManagedServersTolerant(cfg, cwd, nil), srv.Name, true)
	if spawns(marker) != 0 || len(child.GetMCPClients()) != 0 {
		t.Fatal("unlisted project server started during reload")
	}
}
