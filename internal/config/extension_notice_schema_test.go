package config

import (
	"slices"
	"testing"
)

func TestExtensionNoticeSchemas(t *testing.T) {
	for name, root := range describedSchemas(t) {
		t.Run(name, func(t *testing.T) {
			channels := descendant(t, root, "extensions", "channels")
			policy, ok := channels["additionalProperties"].(map[string]interface{})
			if !ok {
				t.Fatal("channels has no policy schema")
			}
			if got := descendant(t, policy, "background_notices")["type"]; got != "boolean" {
				t.Errorf("background_notices type = %v, want boolean", got)
			}
			notices := descendant(t, policy, "scheduler_notices")
			if got := notices["type"]; got != "array" {
				t.Errorf("scheduler_notices type = %v, want array", got)
			}
			route, ok := notices["items"].(map[string]interface{})
			if !ok {
				t.Fatal("scheduler_notices has no item schema")
			}
			if got := route["type"]; got != "object" {
				t.Errorf("route type = %v, want object", got)
			}
			want := []string{"chat_id", "job", "target_id", "user_id", "workspace"}
			props, _ := route["properties"].(map[string]interface{})
			if len(props) != len(want) {
				t.Errorf("unexpected route fields: %v", props)
			}
			for _, field := range want {
				if got := descendant(t, route, field)["type"]; got != "string" {
					t.Errorf("route %s type = %v, want string", field, got)
				}
			}
			required, _ := route["required"].([]interface{})
			if len(required) != 2 || !slices.Contains(required, any("job")) || !slices.Contains(required, any("user_id")) {
				t.Errorf("required = %v, want [job user_id]", required)
			}
		})
	}
}
