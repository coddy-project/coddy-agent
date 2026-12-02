//go:build cli

package cli

import (
	"bytes"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func TestAssistantMessageAppliesPatches(t *testing.T) {
	theme := newTheme("dark")
	message := newAssistantMessage(theme, markdownTheme(theme, false), false)
	if err := message.ApplyPatches([]acp.MessagePatch{{Op: "append", Text: "hello"}}); err != nil {
		t.Fatal(err)
	}
	start, end := 0, 5
	if err := message.ApplyPatches([]acp.MessagePatch{{Op: "replace", Start: &start, End: &end, Text: "new"}}); err != nil {
		t.Fatal(err)
	}
	if message.answerText != "new" {
		t.Fatalf("answer = %q", message.answerText)
	}
}

func TestPrintSenderFlushesPatchResult(t *testing.T) {
	var out bytes.Buffer
	sender := newPrintSender(nil, nil, &out, nil)
	if err := sender.SendSessionUpdate("sess_1", acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 1, Patches: []acp.MessagePatch{{Op: "append", Text: "changed"}}}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "" {
		t.Fatal("patch was printed before its final content was known")
	}
	if err := sender.SendSessionUpdate("sess_1", acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 1, Patches: []acp.MessagePatch{{Op: "append", Text: "stale"}}}); err != nil {
		t.Fatal(err)
	}
	if err := sender.SendSessionUpdate("sess_1", acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 2, Patches: []acp.MessagePatch{{Op: "append", Text: "!"}}}); err != nil {
		t.Fatal(err)
	}
	sender.FlushPatches()
	if out.String() != "changed!" {
		t.Fatalf("out = %q", out.String())
	}
}
