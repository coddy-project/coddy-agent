package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPOAuthRoundTripAndSwitches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	original := `{"mcpServers":{"demo":{"url":"https://example.test/mcp","oauth":{"clientId":"${CLIENT_ID}","scope":"read ${SCOPE}","issuer":"https://auth.example.test/tenant"}}}}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	servers, err := LoadMCPJSONServers(path)
	if err != nil {
		t.Fatal(err)
	}
	entry := MCPJSONFromServer(servers[0])
	if err := UpsertMCPJSONServer(path, "demo", entry); err != nil {
		t.Fatal(err)
	}
	if err := SetMCPJSONServerDisabled(path, "demo", true); err != nil {
		t.Fatal(err)
	}
	if err := SetMCPJSONToolDisabled(path, "demo", "tool", true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Servers map[string]struct {
			OAuth map[string]string `json:"oauth"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	oauth := got.Servers["demo"].OAuth
	if oauth["clientId"] != "${CLIENT_ID}" || oauth["scope"] != "read ${SCOPE}" || oauth["issuer"] != "https://auth.example.test/tenant" {
		t.Fatalf("OAuth lost or expanded: %s", data)
	}
	if strings.Contains(string(data), "clientSecret") {
		t.Fatal("unexpected secret")
	}
}
