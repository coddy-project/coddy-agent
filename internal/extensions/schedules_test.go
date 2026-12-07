package extensions

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestScheduleManifestValidation(t *testing.T) {
	wasm, err := os.ReadFile(filepath.Join("testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name        string
		permissions string
		interval    int
		timeout     int
		payload     string
		valid       bool
	}{
		{name: "valid defaults", permissions: `,"schedules.run"`, interval: 1, payload: `{"source":"test"}`, valid: true},
		{name: "permission required", interval: 1},
		{name: "subsecond refused", permissions: `,"schedules.run"`, interval: 0},
		{name: "excessive interval", permissions: `,"schedules.run"`, interval: 86401},
		{name: "invalid payload", permissions: `,"schedules.run"`, interval: 1, payload: `{"broken"`},
		{name: "invalid timeout", permissions: `,"schedules.run"`, interval: 1, timeout: -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			manifest := fmt.Sprintf(`{"api":2,"id":"ticker","name":"Ticker","version":"1","permissions":["kv"%s],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"schedules":[{"id":"tick","interval_seconds":%d,"timeout_seconds":%d,"payload":%s}]}}`, test.permissions, test.interval, test.timeout, test.payload)
			if test.payload == "" {
				manifest = fmt.Sprintf(`{"api":2,"id":"ticker","name":"Ticker","version":"1","permissions":["kv"%s],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"schedules":[{"id":"tick","interval_seconds":%d,"timeout_seconds":%d}]}}`, test.permissions, test.interval, test.timeout)
			}
			entry, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
			if test.valid && err != nil {
				t.Fatal(err)
			}
			if !test.valid && err == nil {
				t.Fatal("invalid schedule was accepted")
			}
			if test.valid && entry.Contributes.Schedules[0].TimeoutSeconds != 30 {
				t.Fatalf("timeout default: %+v", entry.Contributes.Schedules[0])
			}
		})
	}
}
