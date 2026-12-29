package config

import (
	"encoding/json"
	"slices"
	"testing"
)

// Keep the SPA fixture independent of the host running the tests.
func LinuxUISchemaJSONForTest() ([]byte, error) {
	return json.Marshal(uiSchemaForOS("linux"))
}

func TestComputerUseSchemaByServerOS(t *testing.T) {
	for os, native := range map[string]string{"linux": "", "windows": "Win32", "darwin": "CoreGraphics"} {
		t.Run(os, func(t *testing.T) {
			computer := uiSchemaForOS(os)["properties"].(map[string]any)["computer_use"].(map[string]any)
			fields := computer["properties"].(map[string]any)
			backend := fields["backend"].(map[string]any)
			order := computer["x-coddy-property-order"].([]any)
			if os == "linux" {
				if !slices.Equal(backend["enum"].([]string), []string{"auto", "wayland", "xorg"}) || order[2] != "wayland" {
					t.Fatalf("Linux desktop: %v %v", backend, order)
				}
				timeout := fields["wayland"].(map[string]any)["properties"].(map[string]any)["idle_timeout_seconds"].(map[string]any)
				if timeout["type"] != "integer" || timeout["default"] != 300.0 || timeout["minimum"] != 10.0 || timeout["maximum"] != 3600.0 {
					t.Fatalf("timeout: %v", timeout)
				}
			} else if fields["wayland"] != nil || slices.Contains(order, any("wayland")) || backend["enum"] != nil || backend["readOnly"] != true || backend["x-coddy-native-backend"] != native {
				t.Fatalf("native desktop: %v %v", backend, order)
			}
		})
	}
}
