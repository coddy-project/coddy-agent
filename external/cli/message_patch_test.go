//go:build cli

package cli

import (
	"bytes"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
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

func assistantBlocks(chat *tui.Container) []*assistantMessage {
	var out []*assistantMessage
	for _, child := range chat.Children() {
		if msg, ok := child.(*assistantMessage); ok {
			out = append(out, msg)
		}
	}
	return out
}

func TestMessagePatchStartsANewBlockPerMessage(t *testing.T) {
	theme := newTheme("dark")
	a := &App{theme: theme, mdTheme: markdownTheme(theme, false), chat: &tui.Container{}}
	// Two patch streams with no tool between them: the second one's replace is
	// computed against its own base and must not land in the first one's text.
	a.applyMessagePatch(acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 1,
		Patches: []acp.MessagePatch{{Op: "append", Text: "one"}}})
	a.applyMessagePatch(acp.MessagePatchUpdate{MessageID: "msg_2", Revision: 1,
		Patches: []acp.MessagePatch{{Op: "append", Text: "hello world"}}})
	start, end := 6, 11
	a.applyMessagePatch(acp.MessagePatchUpdate{MessageID: "msg_2", Revision: 2,
		Patches: []acp.MessagePatch{{Op: "replace", Start: &start, End: &end, Text: "there"}}})
	blocks := assistantBlocks(a.chat)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(blocks))
	}
	if blocks[0].answerText != "one" || blocks[1].answerText != "hello there" {
		t.Fatalf("texts = %q, %q", blocks[0].answerText, blocks[1].answerText)
	}
	if a.messagePatchAssistants["msg_1"] == a.messagePatchAssistants["msg_2"] {
		t.Fatal("two message ids share one block")
	}
}

func TestMessagePatchCoalescesOneMessageIntoOneBlock(t *testing.T) {
	theme := newTheme("dark")
	a := &App{theme: theme, mdTheme: markdownTheme(theme, false), chat: &tui.Container{}}
	a.applyMessagePatch(acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 1,
		Patches: []acp.MessagePatch{{Op: "append", Text: "hello "}}})
	a.applyMessagePatch(acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 2,
		Patches: []acp.MessagePatch{{Op: "append", Text: "world"}}})
	start, end := 6, 11
	a.applyMessagePatch(acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 3,
		Patches: []acp.MessagePatch{{Op: "replace", Start: &start, End: &end, Text: "there"}}})
	blocks := assistantBlocks(a.chat)
	if len(blocks) != 1 {
		t.Fatalf("blocks = %d, want 1", len(blocks))
	}
	if blocks[0].answerText != "hello there" {
		t.Fatalf("text = %q", blocks[0].answerText)
	}
}

func TestMessagePatchClaimsAnUnstampedBlock(t *testing.T) {
	theme := newTheme("dark")
	a := &App{theme: theme, mdTheme: markdownTheme(theme, false), chat: &tui.Container{}}
	a.applyMessageChunk(acp.MessageChunkUpdate{SessionUpdate: acp.UpdateTypeAgentMessageChunk,
		Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "chunk "}})
	a.applyMessagePatch(acp.MessagePatchUpdate{MessageID: "msg_1", Revision: 1,
		Patches: []acp.MessagePatch{{Op: "append", Text: "text"}}})
	blocks := assistantBlocks(a.chat)
	if len(blocks) != 1 {
		t.Fatalf("blocks = %d, want 1", len(blocks))
	}
	if blocks[0].answerText != "chunk text" {
		t.Fatalf("text = %q", blocks[0].answerText)
	}
}
