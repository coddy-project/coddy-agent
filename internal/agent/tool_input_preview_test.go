package agent

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestToolInputPreviewEverySplit(t *testing.T) {
	for _, tt := range []struct{ name, input, want string }{
		{"run_command", `{"auth":{"command":"secret"},"command":["secret"],"co\u006dmand":"printf \"🚀\uD83D\uDE80\"\n","token":"secret"}`, "printf \"🚀🚀\"\n"},
		{"websearch", `{"query":"search terms","api_key":"secret"}`, "search terms"},
		{"grep", `{"pattern":"needle","path":"src"}`, "needle"},
		{"read", `{"path":"src/demo.go"}`, "src/demo.go"},
		{"http_request", `{"command":"secret","query":"secret","body":"secret"}`, ""},
		{"mcp_example", `{"command":"secret","query":"secret"}`, ""},
		{"run_command", `["command","secret"]`, ""},
	} {
		for split := 0; split <= len(tt.input); split++ {
			p := newToolInputProgress(tt.name)
			p.add(tt.input[:split])
			p.add(tt.input[split:])
			if got := wireInputPreview(p.update("id", time.Now(), true)); got != tt.want {
				t.Fatalf("%s split %d: got %q, want %q", tt.name, split, got, tt.want)
			}
		}
	}
}

func TestToolInputPreviewBoundAndThrottle(t *testing.T) {
	p := newToolInputProgress("run_command")
	now := time.Now()
	p.add(`{"unrelated":"secret","comm`)
	if p.update("id", now, false) != nil {
		t.Fatal("no update before any displayable input")
	}
	p.add(`and":"echo `)
	first := wireInputPreview(p.update("id", now.Add(time.Millisecond), false))
	if first != "echo " {
		t.Fatalf("first preview = %q", first)
	}
	p.add(`🫖` + strings.Repeat("я", 1024) + `\u001b[0m"}`)
	if p.update("id", now.Add(2*time.Millisecond), false) != nil {
		t.Fatal("second update should be throttled")
	}
	last := wireInputPreview(p.update("id", now.Add(2*time.Millisecond), true))
	if len(last) > 1024 || !utf8.ValidString(last) || !strings.HasPrefix(last, first+"🫖я") {
		t.Fatalf("not a bounded cumulative UTF-8 preview: %q", last)
	}
}

func TestToolInputPreviewOmitsTerminalControls(t *testing.T) {
	p := newToolInputProgress("run_command")
	p.add(`{"command":"echo\u001b[0m\u009b\u202e\r\b\n\t"}`)
	if got := wireInputPreview(p.update("id", time.Now(), true)); got != "echo[0m\n\t" {
		t.Fatalf("preview = %q", got)
	}
}
