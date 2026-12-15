package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func writeHomeMCPJSON(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODDY_HOME", home)
	path := config.GlobalMCPJSONPath(home)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestMCPOAuthHelp(t *testing.T) {
	withTempHome(t)
	out, err := captureOutput(func() {
		if err := runMCP([]string{"oauth", "--help"}); err != nil {
			t.Errorf("coddy mcp oauth --help: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "mcp oauth <name> [--cwd DIR]") {
		t.Errorf("oauth help does not name the command:\n%s", out)
	}

	out, err = captureOutput(func() {
		if err := runHelp([]string{"mcp", "oauth"}); err != nil {
			t.Errorf("coddy help mcp oauth: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "mcp oauth <name> [--cwd DIR]") {
		t.Errorf("coddy help mcp oauth does not name the command:\n%s", out)
	}
}

func TestMCPOAuthRequiresServerName(t *testing.T) {
	writeHomeMCPJSON(t, `{"mcpServers":{}}`)
	err := runMCP([]string{"oauth", "--cwd", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "mcp oauth <name> [--cwd DIR]") {
		t.Fatalf("coddy mcp oauth without a name: %v", err)
	}
}

func TestMCPOAuthServerMustExist(t *testing.T) {
	writeHomeMCPJSON(t, `{"mcpServers":{}}`)
	err := runMCP([]string{"oauth", "missing", "--cwd", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), `mcp server "missing" not found`) {
		t.Fatalf("coddy mcp oauth missing: %v", err)
	}
}

func TestMCPOAuthRejectsAStdioServer(t *testing.T) {
	writeHomeMCPJSON(t, `{"mcpServers":{"demo":{"type":"stdio","command":"demo-mcp","oauth":{"clientId":"demo"}}}}`)
	err := runMCP([]string{"oauth", "demo", "--cwd", t.TempDir()})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "oauth") {
		t.Fatalf("coddy mcp oauth demo on stdio: %v", err)
	}
}

func TestMCPOAuthCWDNamesTheWorkspace(t *testing.T) {
	writeHomeMCPJSON(t, `{"mcpServers":{}}`)
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, ".coddy"), 0750); err != nil {
		t.Fatal(err)
	}
	err := runMCP([]string{"oauth", "missing", "--cwd", workspace})
	if err == nil || !strings.Contains(err.Error(), workspace) {
		t.Fatalf("coddy mcp oauth missing --cwd: %v", err)
	}
}

func TestMCPOAuthRejectsExtraArguments(t *testing.T) {
	writeHomeMCPJSON(t, `{"mcpServers":{}}`)
	err := runMCP([]string{"oauth", "demo", "extra", "--cwd", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), `unexpected argument "extra"`) {
		t.Fatalf("coddy mcp oauth demo extra: %v", err)
	}
}

func TestMCPTrustShowsOAuthClientAndScope(t *testing.T) {
	writeHomeMCPJSON(t, `{"mcpServers":{}}`)
	workspace := t.TempDir()
	projectDir := filepath.Join(workspace, ".coddy")
	if err := os.MkdirAll(projectDir, 0750); err != nil {
		t.Fatal(err)
	}
	declaration := `{"mcpServers":{"demo":{"type":"http","url":"https://example.test/mcp","oauth":{"clientId":"demo-client","scope":"read write"}}}}`
	if err := os.WriteFile(filepath.Join(projectDir, "mcp.json"), []byte(declaration), 0600); err != nil {
		t.Fatal(err)
	}
	var runErr error
	out, err := captureOutput(func() {
		runErr = runMCP([]string{"trust", "demo", "--cwd", workspace})
	})
	if err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("coddy mcp trust demo: %v", runErr)
	}
	if !strings.Contains(out, `client ID "demo-client"`) || !strings.Contains(out, `scope "read write"`) {
		t.Fatalf("trust output does not show the OAuth client and scope:\n%s", out)
	}
}
