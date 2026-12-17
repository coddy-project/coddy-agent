package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCompactDecisions(t *testing.T) {
	raw, err := os.ReadFile("testdata/decisions-v2.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := compactDecisions(raw)
	if err != nil {
		t.Fatal(err)
	}
	var rows map[string]map[string]map[string]any
	if err := json.Unmarshal(got, &rows); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]map[string]any{"provider": {
		"hybrid":       {"api": "decisions"},
		"preferred":    {"api": "systemone", "only": true},
		"modal-only":   {"api": "systemone", "only": true},
		"unrecognized": {"only": true},
	}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %s, want %+v", got, want)
	}
}

func TestCheckDecisionsLeavesStaleFileUntouched(t *testing.T) {
	const fixture = "testdata/decisions-v2.json"
	out := filepath.Join(t.TempDir(), "decisions.json")
	if err := os.WriteFile(out, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stale, err := refreshDecisions(fixture, out, true); !stale || err != nil {
		t.Fatalf("check stale: %v, %v", stale, err)
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "{}\n" {
		t.Fatalf("check modified the output: %q, %v", data, err)
	}
	if stale, err := refreshDecisions(fixture, out, false); !stale || err != nil {
		t.Fatalf("refresh: %v, %v", stale, err)
	}
	if stale, err := refreshDecisions(fixture, out, true); stale || err != nil {
		t.Fatalf("check fresh: %v, %v", stale, err)
	}
}

func TestCompactDecisionsRejectsEmptySource(t *testing.T) {
	if _, err := compactDecisions([]byte(`{"provider":{"models":{"model":{"structured_output":true}}}}`)); err == nil {
		t.Fatal("an empty decision catalog must not replace the snapshot")
	}
}
