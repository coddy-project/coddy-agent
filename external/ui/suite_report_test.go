//go:build http && ui

package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVitestSuiteReport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	t.Setenv("CODDY_TEST_VITEST_REPORT", path)
	file := func(name string) string { return filepath.ToSlash(filepath.Join(dir, name, "same.test.ts")) }
	row := func(name, status string) any {
		return map[string]any{"name": file(name), "assertionResults": []any{map[string]string{"fullName": "same title", "status": status}}}
	}
	data, err := json.Marshal(map[string]any{"success": true, "testResults": []any{row("a", "passed"), row("b", "skipped"), row("c", "failed"), row("c", "passed")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, want string }{{"a", ""}, {"b", "skipped"}, {"c", "failed"}, {"missing", "no test named"}} {
		err := runVitestScenario(file(tc.name), "same title")
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: expected %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestVitestSuiteRejectsBrokenReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte(`{"testResults":`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODDY_TEST_VITEST_REPORT", path)
	if err := runVitestScenario("src/ui/chat/backgroundWake.test.ts", "anything"); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("broken report was not diagnosed: %v", err)
	}
}
