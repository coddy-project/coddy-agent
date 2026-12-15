package mcp

import (
	"encoding/json"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestFingerprintOAuth(t *testing.T) {
	var base, first, changed config.MCPServerConfig
	for _, tc := range []struct {
		raw string
		dst *config.MCPServerConfig
	}{
		{`{"Name":"demo","URL":"https://example.test/mcp"}`, &base},
		{`{"Name":"demo","URL":"https://example.test/mcp","oauth":{"clientId":"client","scope":"read"}}`, &first},
		{`{"Name":"demo","URL":"https://example.test/mcp","oauth":{"clientId":"client","scope":"write"}}`, &changed},
	} {
		if err := json.Unmarshal([]byte(tc.raw), tc.dst); err != nil {
			t.Fatal(err)
		}
	}
	if Fingerprint(base) == Fingerprint(first) || Fingerprint(first) == Fingerprint(changed) {
		t.Fatal("OAuth must be bound to the approval")
	}
	before := Fingerprint(first)
	first.Disabled = true
	first.DisabledTools = []string{"tool"}
	if Fingerprint(first) != before {
		t.Fatal("switches changed OAuth identity")
	}
}

func TestOAuthManagementPreservesExistingAndGlobalHome(t *testing.T) {
	home := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: home}}
	cwd := t.TempDir()
	path := config.GlobalMCPJSONPath(home)
	entry := config.MCPJSONServer{URL: "https://example.test/mcp", OAuth: &config.MCPOAuthConfig{ClientID: "client", Scope: "read write"}}
	if err := config.UpsertMCPJSONServer(path, "demo", entry); err != nil {
		t.Fatal(err)
	}
	if err := SaveServer(cfg, cwd, "demo", ScopeGlobal, config.MCPJSONServer{URL: entry.URL}, ""); err != nil {
		t.Fatal(err)
	}
	entries, err := config.ReadMCPJSONFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := entries["demo"].OAuth; got == nil || *got != *entry.OAuth {
		t.Fatalf("OAuth lost on edit: %+v", got)
	}
	servers := GlobalServers(cfg, nil)
	if len(servers) != 1 || servers[0].oauthHome != home {
		t.Fatalf("global home: %+v", servers)
	}
}
