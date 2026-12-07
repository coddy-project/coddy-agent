package extensions

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func TestMessagePatchesAreUnicodeSafeAndValidated(t *testing.T) {
	start, end := 1, 2
	got, err := ApplyMessagePatches("a😀c", []acp.MessagePatch{{Op: "replace", Start: &start, End: &end, Text: "X"}, {Op: "append", Text: "!"}})
	if err != nil || got != "aXc!" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	if got, err := ApplyMessagePatches("abc", []acp.MessagePatch{{Op: "clear"}, {Op: "append", Text: "new"}}); err != nil || got != "new" {
		t.Fatalf("clear got=%q err=%v", got, err)
	}
	bad := 99
	if got, err := ApplyMessagePatches("original", []acp.MessagePatch{{Op: "replace", Start: &bad, End: &bad, Text: "bad"}}); err == nil || got != "original" {
		t.Fatalf("invalid patch got=%q err=%v", got, err)
	}
}

func TestMessagePatchDiffUsesAppendAndReplace(t *testing.T) {
	if patches := MessagePatchDiff("hello", "hello!"); len(patches) != 1 || patches[0].Op != "append" || patches[0].Text != "!" {
		t.Fatalf("append diff: %+v", patches)
	}
	patches := MessagePatchDiff("a😀c", "aXc")
	if len(patches) != 1 || patches[0].Op != "replace" || *patches[0].Start != 1 || *patches[0].End != 2 || patches[0].Text != "X" {
		t.Fatalf("replace diff: %+v", patches)
	}
}
