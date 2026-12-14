//go:build http

package httpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkspaceGroupHistoryOpenAPI(t *testing.T) {
	doc := openAPISpec()
	paths := doc["paths"].(map[string]interface{})
	for _, path := range []string{"/coddy/sessions", "/coddy/workspace/groups"} {
		raw, err := json.Marshal(paths[path])
		if err != nil {
			t.Fatal(err)
		}
		fields := []string{"workspaceGroupName", "workspaceGroupId"}
		if path == "/coddy/workspace/groups" {
			fields = []string{"groups", "id", "name"}
		}
		for _, field := range fields {
			if !strings.Contains(string(raw), `"`+field+`"`) {
				t.Errorf("%s missing %s", path, field)
			}
		}
	}
}
