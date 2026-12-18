package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecisions(t *testing.T) {
	for _, tc := range []struct{ command, before, after string }{
		{"echo coddy-ask", "ask", ""},
		{"echo coddy-bypass", "bypass", ""},
		{"echo coddy-after", "", "ask"},
		{"echo coddy-after-bypass", "", "bypass"},
		{"echo coddy-bypass && pwd", "", ""},
		{"echo coddy-bypass\npwd", "", ""},
	} {
		body, _ := json.Marshal(tc.command)
		r := request{Tool: "run_command", Input: map[string]json.RawMessage{"command": body}}
		if handle("policy.before", r)["decision"] != tc.before || handle("policy.after", r)["decision"] != tc.after {
			t.Errorf("wrong decision for %q", tc.command)
		}
		r.Input["cwd"] = json.RawMessage(`"/tmp"`)
		if len(handle("policy.before", r)) != 0 || len(handle("policy.after", r)) != 0 {
			t.Fatal("unexpected override for extra arguments")
		}
	}
}

func TestPreview(t *testing.T) {
	var r request
	if err := json.Unmarshal([]byte(`{"tool_name":"write","tool_input":{"path":"coddy-preview.txt"},"preview":{"before":"a","after":"аб","version":"abc"}}`), &r); err != nil {
		t.Fatal(err)
	}
	if got := handle("preview.execute", r); got["status"] != "handled" || !strings.Contains(got["output"], "1 -> 4 bytes") {
		t.Fatal(got)
	}
	r.Preview = nil
	if handle("preview.execute", r)["status"] != "error" {
		t.Fatal("missing preview allowed a write")
	}
	r.Input["path"] = json.RawMessage(`"ordinary.txt"`)
	if handle("preview.execute", r)["status"] != "declined" {
		t.Fatal("intercepted unrelated write")
	}
}
