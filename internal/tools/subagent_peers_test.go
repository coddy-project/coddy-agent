package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestSubagentPeerToolsUseBoundIdentity(t *testing.T) {
	env := &tooling.Env{SubagentPeers: func() (string, error) { return `{"peers":[],"messages":[]}`, nil }, SubagentMessage: func(_ context.Context, target, text string, files []string) error {
		if target != "sess_b" || text != "hello" || len(files) != 1 || files[0] != "notes.txt" {
			t.Fatalf("target=%q text=%q", target, text)
		}
		return nil
	}}
	out, err := SubagentMessageTool().Execute(context.Background(), `{"session_id":"sess_b","message":"hello","sender":"forged","files":["notes.txt"]}`, env)
	if err != nil || !strings.Contains(out, "not necessarily read") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if _, err := SubagentPeersTool().Execute(context.Background(), `{}`, env); err != nil {
		t.Fatal(err)
	}
	if _, err := SubagentMessageTool().Execute(context.Background(), `{"session_id":"sess_b","message":"x"}`, nil); err == nil {
		t.Fatal("missing runtime accepted")
	}
}
